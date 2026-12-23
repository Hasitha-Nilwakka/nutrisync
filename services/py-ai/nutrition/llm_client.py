"""Shared OpenAI-compatible LLM client for NutriSync Part 2 function calling (ADR-0005/ADR-0008).

Wraps `NutritionLLMModelSlot` with:
- certifi-aware TLS verification via `resolve_httpx_tls_verification_bundle`,
- optional standard OpenAI `tools` / `tool_choice` payload fields,
- exponential backoff with jitter retries for transient failures
  (HTTP 429, HTTP 5xx, `httpx.TimeoutException`, `httpx.ConnectError`/`NetworkError`),
- `usage` extraction including DeepSeek `prompt_cache_hit_tokens` / `prompt_cache_miss_tokens`,
- classification of every failure into the 7 canonical `FunctionCallingErrorCode` values.

This module never logs prompts, responses, API keys, or upstream URLs.
"""

import json
import random
import time
from typing import Any

import httpx
from pydantic import BaseModel, Field
from schemas.nutrition_schemas import FunctionCallingErrorCode, LLMCallUsage

from nutrition.llm_config import (
    NutritionLLMModelSlot,
    resolve_httpx_tls_verification_bundle,
)

DEFAULT_LLM_MAX_RETRIES: int = 2
DEFAULT_RETRY_BASE_BACKOFF_SECONDS: float = 0.2
DEFAULT_RETRY_MAX_JITTER_SECONDS: float = 0.1


class LLMClientError(Exception):
    """Sanitized, classified failure from the shared OpenAI-compatible LLM client."""

    def __init__(
        self,
        error_code: FunctionCallingErrorCode,
        user_facing_message: str,
        attempts: int,
        retryable: bool = False,
    ) -> None:
        super().__init__(user_facing_message)
        self.error_code = error_code
        self.user_facing_message = user_facing_message
        self.attempts = attempts
        self.retryable = retryable


class LLMToolCall(BaseModel):
    """One normalized OpenAI-compatible tool call returned by the model."""

    id: str = ""
    name: str
    arguments: str


class LLMChatCompletionResult(BaseModel):
    """Normalized chat-completion result returned to callers."""

    content: str | None = None
    tool_calls: list[LLMToolCall] = Field(default_factory=list)
    model: str = ""
    usage: LLMCallUsage = Field(default_factory=LLMCallUsage)
    finish_reason: str | None = None


def parse_non_negative_integer_usage_field(
    usage_payload: dict[str, Any],
    field_name: str,
) -> int:
    """Safely read a non-negative integer usage counter, defaulting to 0."""
    raw_value = usage_payload.get(field_name, 0)
    if isinstance(raw_value, bool) or not isinstance(raw_value, (int, float)):
        return 0
    integer_value = int(raw_value)
    if integer_value < 0:
        return 0
    return integer_value


def extract_llm_call_usage_from_response_payload(
    response_payload: dict[str, Any],
) -> LLMCallUsage:
    """Extract token usage including DeepSeek prefix-cache hit/miss counters when present."""
    usage_payload = response_payload.get("usage")
    if not isinstance(usage_payload, dict):
        return LLMCallUsage()

    prompt_tokens = parse_non_negative_integer_usage_field(usage_payload, "prompt_tokens")
    completion_tokens = parse_non_negative_integer_usage_field(
        usage_payload, "completion_tokens"
    )
    prompt_cache_hit_tokens = parse_non_negative_integer_usage_field(
        usage_payload, "prompt_cache_hit_tokens"
    )
    prompt_cache_miss_tokens = parse_non_negative_integer_usage_field(
        usage_payload, "prompt_cache_miss_tokens"
    )

    return LLMCallUsage(
        prompt_tokens=prompt_tokens,
        completion_tokens=completion_tokens,
        prompt_cache_hit_tokens=prompt_cache_hit_tokens,
        prompt_cache_miss_tokens=prompt_cache_miss_tokens,
    )


def extract_tool_calls_from_assistant_message(
    assistant_message: dict[str, Any],
) -> list[LLMToolCall]:
    """Normalize `tool_calls` from an assistant message; raise parsing errors on malformed shape."""
    raw_tool_calls = assistant_message.get("tool_calls")
    if raw_tool_calls is None:
        return []
    if not isinstance(raw_tool_calls, list):
        raise LLMClientError(
            error_code=FunctionCallingErrorCode.PARSING_ERROR,
            user_facing_message="The AI service returned a malformed tool-call payload.",
            attempts=1,
        )

    normalized_tool_calls: list[LLMToolCall] = []
    for raw_tool_call in raw_tool_calls:
        if not isinstance(raw_tool_call, dict):
            raise LLMClientError(
                error_code=FunctionCallingErrorCode.PARSING_ERROR,
                user_facing_message="The AI service returned a malformed tool-call payload.",
                attempts=1,
            )
        function_payload = raw_tool_call.get("function")
        if not isinstance(function_payload, dict):
            raise LLMClientError(
                error_code=FunctionCallingErrorCode.PARSING_ERROR,
                user_facing_message="The AI service returned a malformed tool-call payload.",
                attempts=1,
            )
        function_name = function_payload.get("name")
        if not isinstance(function_name, str) or not function_name.strip():
            raise LLMClientError(
                error_code=FunctionCallingErrorCode.PARSING_ERROR,
                user_facing_message="The AI service returned a malformed tool-call payload.",
                attempts=1,
            )
        raw_arguments = function_payload.get("arguments", "")
        if isinstance(raw_arguments, str):
            serialized_arguments = raw_arguments
        elif isinstance(raw_arguments, dict):
            serialized_arguments = json.dumps(raw_arguments)
        else:
            serialized_arguments = str(raw_arguments)
        raw_tool_call_id = raw_tool_call.get("id", "")
        tool_call_id = raw_tool_call_id if isinstance(raw_tool_call_id, str) else ""
        normalized_tool_calls.append(
            LLMToolCall(
                id=tool_call_id,
                name=function_name.strip(),
                arguments=serialized_arguments,
            )
        )
    return normalized_tool_calls


def parse_chat_completion_http_response_payload(
    response_payload: Any,
) -> LLMChatCompletionResult:
    """Validate and normalize an OpenAI-compatible chat-completion JSON payload."""
    if not isinstance(response_payload, dict):
        raise LLMClientError(
            error_code=FunctionCallingErrorCode.PARSING_ERROR,
            user_facing_message="The AI service returned a malformed response body.",
            attempts=1,
        )

    choices = response_payload.get("choices")
    if not isinstance(choices, list) or not choices or not isinstance(choices[0], dict):
        raise LLMClientError(
            error_code=FunctionCallingErrorCode.PARSING_ERROR,
            user_facing_message="The AI service returned no usable completion choices.",
            attempts=1,
        )

    first_choice = choices[0]
    assistant_message = first_choice.get("message")
    if not isinstance(assistant_message, dict):
        raise LLMClientError(
            error_code=FunctionCallingErrorCode.PARSING_ERROR,
            user_facing_message="The AI service returned a malformed assistant message.",
            attempts=1,
        )

    try:
        tool_calls = extract_tool_calls_from_assistant_message(assistant_message)
    except LLMClientError as exc:
        exc.attempts = 1
        raise

    raw_content = assistant_message.get("content")
    content = raw_content.strip() if isinstance(raw_content, str) else None
    raw_model = response_payload.get("model")
    model_name = raw_model if isinstance(raw_model, str) else ""
    raw_finish_reason = first_choice.get("finish_reason")
    finish_reason = raw_finish_reason if isinstance(raw_finish_reason, str) else None

    return LLMChatCompletionResult(
        content=content,
        tool_calls=tool_calls,
        model=model_name,
        usage=extract_llm_call_usage_from_response_payload(response_payload),
        finish_reason=finish_reason,
    )


def compute_retry_backoff_delay_seconds(
    attempt_index: int,
    base_backoff_seconds: float,
    max_jitter_seconds: float,
) -> float:
    """Compute exponential backoff with non-negative random jitter for retry attempt."""
    exponential_delay = base_backoff_seconds * (2 ** max(0, attempt_index))
    jitter_delay = random.uniform(0.0, max(0.0, max_jitter_seconds))
    return exponential_delay + jitter_delay


def is_deepseek_model_slot(slot: NutritionLLMModelSlot) -> bool:
    """Return True when the slot targets a DeepSeek model name or DeepSeek-hosted endpoint."""
    model_name = (slot.model or "").lower()
    endpoint_url = (slot.api_url or "").lower()
    return "deepseek" in model_name or "deepseek.com" in endpoint_url


def build_chat_completion_request_body(
    slot: NutritionLLMModelSlot,
    messages: list[dict[str, Any]],
    tools: list[dict[str, Any]] | None = None,
    tool_choice: str | dict[str, Any] | None = None,
    response_format: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """Build the OpenAI-compatible chat-completions JSON body for a model slot."""
    request_body: dict[str, Any] = {
        "model": slot.model,
        "messages": messages,
        "temperature": slot.temperature,
        "top_p": slot.top_p,
        "max_tokens": slot.max_tokens,
    }
    if is_deepseek_model_slot(slot):
        # DeepSeek hybrid-reasoning models bill hidden reasoning tokens against `max_tokens`,
        # which can leave `content` empty with finish_reason="length". Disable thinking so the
        # full budget is available for the answer (and for tool-call payloads).
        request_body["thinking"] = {"type": "disabled"}
    if tools is not None:
        request_body["tools"] = tools
    if tool_choice is not None:
        request_body["tool_choice"] = tool_choice
    if response_format is not None:
        request_body["response_format"] = response_format
    return request_body


def call_openai_compatible_chat_completion(
    slot: NutritionLLMModelSlot,
    messages: list[dict[str, Any]],
    tools: list[dict[str, Any]] | None = None,
    tool_choice: str | dict[str, Any] | None = None,
    response_format: dict[str, Any] | None = None,
    max_retries: int = DEFAULT_LLM_MAX_RETRIES,
    base_backoff_seconds: float = DEFAULT_RETRY_BASE_BACKOFF_SECONDS,
    max_jitter_seconds: float = DEFAULT_RETRY_MAX_JITTER_SECONDS,
) -> LLMChatCompletionResult:
    """Call a slot's /chat/completions endpoint with retry/backoff and 7-code error classification.

    Transient failures (HTTP 429, HTTP 5xx, timeout, connectivity) are retried with
    exponential backoff + jitter. Non-transient failures surface immediately as a
    sanitized `LLMClientError` carrying the canonical error code and attempt count.
    """
    if not slot.is_ready_for_outbound_inference():
        raise LLMClientError(
            error_code=FunctionCallingErrorCode.CONNECTIVITY_ERROR,
            user_facing_message="The AI service is not configured for outbound requests.",
            attempts=0,
            retryable=False,
        )

    tls_verify_bundle = resolve_httpx_tls_verification_bundle(slot.api_url)
    headers: dict[str, str] = {"Content-Type": "application/json"}
    if slot.api_key:
        headers["Authorization"] = f"Bearer {slot.api_key}"

    request_body = build_chat_completion_request_body(
        slot=slot,
        messages=messages,
        tools=tools,
        tool_choice=tool_choice,
        response_format=response_format,
    )

    total_attempts = max(1, max_retries + 1)
    last_error_code = FunctionCallingErrorCode.CONNECTIVITY_ERROR
    last_user_message = "The AI service is currently unavailable."

    for attempt_index in range(total_attempts):
        attempts_used = attempt_index + 1
        try:
            with httpx.Client(verify=tls_verify_bundle, timeout=slot.timeout_seconds) as client:
                response = client.post(slot.api_url, json=request_body, headers=headers)
        except httpx.TimeoutException:
            last_error_code = FunctionCallingErrorCode.TIMEOUT_ERROR
            last_user_message = "The AI service timed out while calculating nutrition."
            if attempts_used < total_attempts:
                time.sleep(
                    compute_retry_backoff_delay_seconds(
                        attempt_index=attempt_index,
                        base_backoff_seconds=base_backoff_seconds,
                        max_jitter_seconds=max_jitter_seconds,
                    )
                )
                continue
            raise LLMClientError(
                error_code=last_error_code,
                user_facing_message=last_user_message,
                attempts=attempts_used,
                retryable=True,
            )
        except (httpx.ConnectError, httpx.NetworkError, httpx.TransportError):
            last_error_code = FunctionCallingErrorCode.CONNECTIVITY_ERROR
            last_user_message = "Could not reach the AI service to calculate nutrition."
            if attempts_used < total_attempts:
                time.sleep(
                    compute_retry_backoff_delay_seconds(
                        attempt_index=attempt_index,
                        base_backoff_seconds=base_backoff_seconds,
                        max_jitter_seconds=max_jitter_seconds,
                    )
                )
                continue
            raise LLMClientError(
                error_code=last_error_code,
                user_facing_message=last_user_message,
                attempts=attempts_used,
                retryable=True,
            )

        if response.status_code == 429:
            last_error_code = FunctionCallingErrorCode.RATE_LIMIT_ERROR
            last_user_message = "The AI service is rate-limited; please try again shortly."
            if attempts_used < total_attempts:
                time.sleep(
                    compute_retry_backoff_delay_seconds(
                        attempt_index=attempt_index,
                        base_backoff_seconds=base_backoff_seconds,
                        max_jitter_seconds=max_jitter_seconds,
                    )
                )
                continue
            raise LLMClientError(
                error_code=last_error_code,
                user_facing_message=last_user_message,
                attempts=attempts_used,
                retryable=True,
            )

        if response.status_code >= 500:
            last_error_code = FunctionCallingErrorCode.CONNECTIVITY_ERROR
            last_user_message = "The AI service is temporarily unavailable."
            if attempts_used < total_attempts:
                time.sleep(
                    compute_retry_backoff_delay_seconds(
                        attempt_index=attempt_index,
                        base_backoff_seconds=base_backoff_seconds,
                        max_jitter_seconds=max_jitter_seconds,
                    )
                )
                continue
            raise LLMClientError(
                error_code=last_error_code,
                user_facing_message=last_user_message,
                attempts=attempts_used,
                retryable=True,
            )

        if response.status_code != 200:
            raise LLMClientError(
                error_code=FunctionCallingErrorCode.CONNECTIVITY_ERROR,
                user_facing_message="The AI service rejected the nutrition analysis request.",
                attempts=attempts_used,
                retryable=False,
            )

        try:
            parsed_payload = response.json()
        except ValueError:
            raise LLMClientError(
                error_code=FunctionCallingErrorCode.PARSING_ERROR,
                user_facing_message="The AI service returned a malformed response body.",
                attempts=attempts_used,
                retryable=False,
            )

        try:
            return parse_chat_completion_http_response_payload(parsed_payload)
        except LLMClientError as exc:
            exc.attempts = attempts_used
            raise

    raise LLMClientError(
        error_code=last_error_code,
        user_facing_message=last_user_message,
        attempts=total_attempts,
        retryable=True,
    )
