"""Function-calling runner for `calculate_nutrition` with 3-tier recovery (Slice 2A).

Uses static-first prompt ordering (ADR-0008): the constant system prompt, schema
instructions, and few-shot tool-call example come first; dynamic ingredients and
servings live only in the final user message. The LLM's `calculate_nutrition` tool
output is always authoritative; the LLM's final text is never allowed to alter math.

3-tier recovery (ADR-0005):
1. Retry transient failures inside `llm_client` (429, 5xx, timeout, connectivity).
2. Try `config.fallback_slot` when the primary analysis slot fails.
3. Execute `calculate_nutrition` directly on the request payload when unavailable.
"""

import json
from typing import Any

from schemas.nutrition_schemas import (
    CalculateNutritionRequest,
    CalculateNutritionResponse,
    FunctionCallingErrorCode,
    FunctionCallingErrorRecord,
    LLMCallUsage,
    NutritionValues,
)

from nutrition.llm_client import (
    LLMChatCompletionResult,
    LLMClientError,
    LLMToolCall,
    call_openai_compatible_chat_completion,
)
from nutrition.llm_config import (
    DualModelNutritionLLMConfiguration,
    NutritionLLMModelSlot,
)
from nutrition.tools import (
    CALCULATE_NUTRITION_TOOL_DEFINITION,
    CALCULATE_NUTRITION_TOOL_NAME,
    NutritionToolError,
    build_tool_arguments_from_request_payload,
    execute_calculate_nutrition_tool,
)

DETERMINISTIC_TOOL_EXECUTOR_MODEL_NAME: str = "deterministic-tool-executor"

STATIC_NUTRITION_FUNCTION_CALLING_SYSTEM_PROMPT: str = (
    "You are NutriSync's nutrition calculation assistant. "
    "You must always execute the `calculate_nutrition` tool for the provided ingredients "
    "and servings instead of estimating nutrition values yourself. "
    "The JSON result returned by `calculate_nutrition` is authoritative; never modify "
    "its calories, carbs, protein, fats, micronutrients, allergens, or unmatched ingredients. "
    "Tool schema: "
    '{"name": "calculate_nutrition", "parameters": {"type": "object", '
    '"properties": {"ingredients": {"type": "array", "items": {"type": "object", '
    '"properties": {"id": {"type": "string"}, "name": {"type": "string"}, '
    '"quantity": {"type": "number"}, "unit": {"type": "string", '
    '"enum": ["gram", "milliliter"]}}, "required": ["name", "quantity", "unit"]}}, '
    '"servings": {"type": "number"}}, "required": ["ingredients", "servings"]}}. '
    "Few-shot tool-call example: "
    '{"user": {"ingredients": [{"name": "broccoli", "quantity": 100, "unit": "gram"}], '
    '"servings": 1}, "assistant_tool_call": {"name": "calculate_nutrition", '
    '"arguments": {"ingredients": [{"name": "broccoli", "quantity": 100, '
    '"unit": "gram"}], "servings": 1}}}. '
    "After the tool result is returned, provide a concise summary that restates the "
    "authoritative tool numbers exactly."
)

TWO_DECIMAL_FLOAT_FORMAT_INSTRUCTION: str = (
    "Call the `calculate_nutrition` tool with these ingredients and servings, then "
    "summarize the authoritative tool output exactly."
)


def construct_static_first_function_calling_messages(
    request: CalculateNutritionRequest,
) -> list[dict[str, Any]]:
    """Build messages with constant static system prompt first and dynamic payload last."""
    serialized_ingredients = [
        ingredient.model_dump(exclude_none=True) for ingredient in request.ingredients
    ]
    dynamic_user_payload = {
        "ingredients": serialized_ingredients,
        "servings": request.servings,
    }
    user_message = (
        f"{TWO_DECIMAL_FLOAT_FORMAT_INSTRUCTION}\n"
        f"{json.dumps(dynamic_user_payload, sort_keys=True, separators=(',', ':'))}"
    )
    return [
        {"role": "system", "content": STATIC_NUTRITION_FUNCTION_CALLING_SYSTEM_PROMPT},
        {"role": "user", "content": user_message},
    ]


def combine_llm_call_usage_totals(first_usage: LLMCallUsage, second_usage: LLMCallUsage) -> LLMCallUsage:
    """Sum token usage counters across sequential LLM calls in one runner invocation."""
    return LLMCallUsage(
        prompt_tokens=first_usage.prompt_tokens + second_usage.prompt_tokens,
        completion_tokens=first_usage.completion_tokens + second_usage.completion_tokens,
        prompt_cache_hit_tokens=first_usage.prompt_cache_hit_tokens
        + second_usage.prompt_cache_hit_tokens,
        prompt_cache_miss_tokens=first_usage.prompt_cache_miss_tokens
        + second_usage.prompt_cache_miss_tokens,
    )


def build_calculate_nutrition_response_from_tool_result(
    tool_result: dict[str, Any],
    tool_call_count: int,
    fallback_used: bool,
    fallback_reason: str | None,
    model_used: str,
    usage: LLMCallUsage,
    error_history: list[FunctionCallingErrorRecord],
) -> CalculateNutritionResponse:
    """Assemble the camelCase response strictly from authoritative deterministic tool output."""
    return CalculateNutritionResponse(
        servings=tool_result["servings"],
        per_serving=NutritionValues.model_validate(tool_result["perServing"]),
        total=NutritionValues.model_validate(tool_result["total"]),
        per_serving_micronutrients=tool_result.get("perServingMicronutrients", {}),
        allergens=tool_result.get("allergens", []),
        unmatched_ingredients=tool_result.get("unmatchedIngredients", []),
        tool_call_count=tool_call_count,
        fallback_used=fallback_used,
        fallback_reason=fallback_reason,
        model_used=model_used,
        usage=usage,
        error_history=error_history,
    )


def build_tool_call_message_pair(
    tool_call: LLMToolCall,
    resolved_tool_call_id: str,
    tool_result: dict[str, Any],
) -> tuple[dict[str, Any], dict[str, Any]]:
    """Build the assistant tool_calls message and the role='tool' result message."""
    assistant_message: dict[str, Any] = {
        "role": "assistant",
        "content": "",
        "tool_calls": [
            {
                "id": resolved_tool_call_id,
                "type": "function",
                "function": {
                    "name": tool_call.name,
                    "arguments": tool_call.arguments,
                },
            }
        ],
    }
    tool_message: dict[str, Any] = {
        "role": "tool",
        "tool_call_id": resolved_tool_call_id,
        "name": tool_call.name,
        "content": json.dumps(tool_result, sort_keys=True),
    }
    return assistant_message, tool_message


def execute_tool_calls_returned_by_assistant_message(
    completion_result: LLMChatCompletionResult,
    ingredient_catalog: list[Any],
    starting_tool_call_count: int,
) -> tuple[dict[str, Any], list[dict[str, Any]], int]:
    """Execute each returned tool call deterministically and build follow-up chat messages.

    Returns `(authoritative_tool_output, appended_messages, updated_tool_call_count)`.
    """
    if not completion_result.tool_calls:
        raise LLMClientError(
            error_code=FunctionCallingErrorCode.PARSING_ERROR,
            user_facing_message="The AI service did not invoke the required nutrition tool.",
            attempts=1,
        )

    appended_messages: list[dict[str, Any]] = []
    authoritative_tool_output: dict[str, Any] | None = None
    tool_call_count = starting_tool_call_count

    for tool_call_index, tool_call in enumerate(completion_result.tool_calls):
        if tool_call.name != CALCULATE_NUTRITION_TOOL_NAME:
            raise LLMClientError(
                error_code=FunctionCallingErrorCode.PARSING_ERROR,
                user_facing_message="The AI service requested an unsupported tool.",
                attempts=1,
            )
        resolved_tool_call_id = tool_call.id or f"call_{tool_call_index}"
        tool_call_count += 1
        tool_result = execute_calculate_nutrition_tool(
            raw_arguments=tool_call.arguments,
            ingredient_catalog=ingredient_catalog,
        )
        assistant_message, tool_message = build_tool_call_message_pair(
            tool_call=tool_call,
            resolved_tool_call_id=resolved_tool_call_id,
            tool_result=tool_result,
        )
        appended_messages.append(assistant_message)
        appended_messages.append(tool_message)
        authoritative_tool_output = tool_result

    if authoritative_tool_output is None:
        raise LLMClientError(
            error_code=FunctionCallingErrorCode.PARSING_ERROR,
            user_facing_message="The AI service returned no usable tool results.",
            attempts=1,
        )
    return authoritative_tool_output, appended_messages, tool_call_count


def execute_deterministic_direct_tool_fallback(
    request: CalculateNutritionRequest,
    error_history: list[FunctionCallingErrorRecord],
    fallback_reason: str,
) -> CalculateNutritionResponse:
    """Tier 3 recovery: execute calculate_nutrition directly from the request payload."""
    direct_tool_arguments = build_tool_arguments_from_request_payload(
        ingredients_input=list(request.ingredients),
        servings=request.servings,
    )
    tool_result = execute_calculate_nutrition_tool(
        raw_arguments=direct_tool_arguments,
        ingredient_catalog=list(request.ingredient_catalog),
    )
    return build_calculate_nutrition_response_from_tool_result(
        tool_result=tool_result,
        tool_call_count=1,
        fallback_used=True,
        fallback_reason=fallback_reason,
        model_used=DETERMINISTIC_TOOL_EXECUTOR_MODEL_NAME,
        usage=LLMCallUsage(),
        error_history=error_history,
    )


def attempt_function_calling_with_model_slot(
    slot: NutritionLLMModelSlot,
    request: CalculateNutritionRequest,
) -> tuple[dict[str, Any], int, LLMCallUsage]:
    """Run the two-step tool-call loop against a single ready model slot.

    Raises `LLMClientError` or `NutritionToolError` on any failure so callers can
    fall through to the next recovery tier.
    """
    initial_messages = construct_static_first_function_calling_messages(request)
    forced_tool_choice: dict[str, Any] = {
        "type": "function",
        "function": {"name": CALCULATE_NUTRITION_TOOL_NAME},
    }

    first_completion = call_openai_compatible_chat_completion(
        slot=slot,
        messages=initial_messages,
        tools=[CALCULATE_NUTRITION_TOOL_DEFINITION],
        tool_choice=forced_tool_choice,
    )

    authoritative_tool_output, appended_messages, tool_call_count = (
        execute_tool_calls_returned_by_assistant_message(
            completion_result=first_completion,
            ingredient_catalog=list(request.ingredient_catalog),
            starting_tool_call_count=0,
        )
    )

    follow_up_messages = initial_messages + appended_messages
    usage = first_completion.usage
    try:
        second_completion = call_openai_compatible_chat_completion(
            slot=slot,
            messages=follow_up_messages,
        )
        usage = combine_llm_call_usage_totals(usage, second_completion.usage)
    except LLMClientError:
        # Authoritative tool math already exists; keep it without discarding results.
        pass

    return authoritative_tool_output, tool_call_count, usage


def run_nutrition_function_calling(
    request: CalculateNutritionRequest,
    config: DualModelNutritionLLMConfiguration | None = None,
) -> CalculateNutritionResponse:
    """Execute Slice 2A nutrition calculation with static-first prompting and 3-tier recovery."""
    error_history: list[FunctionCallingErrorRecord] = []

    if not request.allow_llm_orchestration:
        return execute_deterministic_direct_tool_fallback(
            request=request,
            error_history=error_history,
            fallback_reason="LLM orchestration was disabled for this request; used deterministic nutrition calculator.",
        )

    llm_configuration = (
        config
        if config is not None
        else DualModelNutritionLLMConfiguration.from_environment()
    )

    candidate_slots: list[NutritionLLMModelSlot] = []
    if llm_configuration.analysis_slot.is_ready_for_outbound_inference():
        candidate_slots.append(llm_configuration.analysis_slot)
    if (
        llm_configuration.fallback_slot is not None
        and llm_configuration.fallback_slot.is_ready_for_outbound_inference()
    ):
        candidate_slots.append(llm_configuration.fallback_slot)

    if not candidate_slots:
        error_history.append(
            FunctionCallingErrorRecord(
                stage="configuration",
                error_code=FunctionCallingErrorCode.CONNECTIVITY_ERROR,
                message="No LLM provider is configured for outbound requests.",
                attempts=0,
            )
        )
        return execute_deterministic_direct_tool_fallback(
            request=request,
            error_history=error_history,
            fallback_reason="The AI service is not configured; used deterministic nutrition calculator.",
        )

    last_error_message = "The AI service was unavailable."

    for slot in candidate_slots:
        try:
            authoritative_tool_output, tool_call_count, usage = (
                attempt_function_calling_with_model_slot(slot, request)
            )
        except LLMClientError as llm_error:
            last_error_message = llm_error.user_facing_message
            error_history.append(
                FunctionCallingErrorRecord(
                    stage=slot.slot_name,
                    error_code=llm_error.error_code,
                    message=llm_error.user_facing_message,
                    attempts=llm_error.attempts,
                )
            )
            continue
        except NutritionToolError as tool_error:
            last_error_message = tool_error.message
            error_history.append(
                FunctionCallingErrorRecord(
                    stage=f"{slot.slot_name}_tool",
                    error_code=tool_error.error_code,
                    message=tool_error.message,
                    attempts=1,
                )
            )
            continue

        return build_calculate_nutrition_response_from_tool_result(
            tool_result=authoritative_tool_output,
            tool_call_count=tool_call_count,
            fallback_used=False,
            fallback_reason=None,
            model_used=slot.model,
            usage=usage,
            error_history=error_history,
        )

    return execute_deterministic_direct_tool_fallback(
        request=request,
        error_history=error_history,
        fallback_reason=(
            f"{last_error_message} Used deterministic nutrition calculator instead."
        ),
    )
