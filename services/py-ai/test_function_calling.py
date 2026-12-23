"""Mocked unit tests for Slice 2A Function Calling Engine (docs/specs/part2/02a).

Covers exact authoritative math, static-first prompt ordering, the happy-path
tool-calling loop, all 7 canonical error modes, retry/backoff counts, fallback_slot
recovery, deterministic tier-3 recovery, allow_llm_orchestration=False zero-network
behavior, and FastAPI endpoint validation. All HTTP is mocked; no live LLM calls.
"""

import json
from typing import Any, Self

import httpx
import nutrition.llm_client as llm_client_module
import pytest
from fastapi.testclient import TestClient
from main import app
from nutrition.function_calling_runner import run_nutrition_function_calling
from nutrition.llm_config import (
    DualModelNutritionLLMConfiguration,
    NutritionLLMModelSlot,
)
from nutrition.tools import (
    CALCULATE_NUTRITION_TOOL_DEFINITION,
    CALCULATE_NUTRITION_TOOL_NAME,
    ToolExecutionError,
    ToolValidationError,
    execute_calculate_nutrition_tool,
)
from schemas.nutrition_schemas import (
    CalculateNutritionRequest,
    FunctionCallingErrorCode,
)

client = TestClient(app)

SECRET_API_KEY = "sk-secret-test-key-should-never-leak"
EXTERNAL_API_URL = "https://api.deepseek.com/chat/completions"


def _build_ingredient_catalog() -> list[dict[str, Any]]:
    """Synthetic stateless catalog: 100g broccoli + 100ml olive oil reference values."""
    return [
        {
            "id": "ing-0001",
            "label": "broccoli",
            "unit": "gram",
            "quantity": 100,
            "allergens": ["celery"],
            "nutrition": {"calories": 34, "carbs": 6.6, "protein": 2.8, "fats": 0.4},
            "micronutrients": {"vitamin_c_mg": 89.2, "fiber_g": 2.6},
        },
        {
            "id": "ing-0002",
            "label": "olive oil",
            "unit": "milliliter",
            "quantity": 100,
            "allergens": ["sesame"],
            "nutrition": {"calories": 884, "carbs": 0, "protein": 0, "fats": 100},
            "micronutrients": {},
        },
    ]


def _build_request_payload(**overrides: Any) -> dict[str, Any]:
    """Valid calculate-nutrition request: 200g broccoli + 15ml olive oil / 2 servings."""
    payload: dict[str, Any] = {
        "ingredients": [
            {"id": "ing-0001", "name": "broccoli", "quantity": 200, "unit": "gram"},
            {"name": "olive oil", "quantity": 15, "unit": "milliliter"},
        ],
        "servings": 2,
        "ingredient_catalog": _build_ingredient_catalog(),
        "allow_llm_orchestration": True,
    }
    payload.update(overrides)
    return payload


def _build_valid_tool_arguments(**overrides: Any) -> dict[str, Any]:
    """Tool arguments matching the canonical 200g broccoli + 15ml olive oil recipe."""
    arguments: dict[str, Any] = {
        "ingredients": [
            {"id": "ing-0001", "name": "broccoli", "quantity": 200, "unit": "gram"},
            {"name": "olive oil", "quantity": 15, "unit": "milliliter"},
        ],
        "servings": 2,
    }
    arguments.update(overrides)
    return arguments


def _build_model_slot(
    slot_name: str = "analysis",
    model: str = "deepseek-flash",
    api_url: str = EXTERNAL_API_URL,
    api_key: str = SECRET_API_KEY,
) -> NutritionLLMModelSlot:
    """Construct a ready model slot for deterministic runner tests."""
    return NutritionLLMModelSlot(
        slot_name=slot_name,
        api_url=api_url,
        api_key=api_key,
        model=model,
        temperature=0.0 if slot_name == "analysis" else 0.3,
        top_p=1.0 if slot_name == "analysis" else 0.9,
        max_tokens=512,
        timeout_seconds=5.0,
        has_explicit_local_endpoint=False,
    )


def _build_llm_config(
    analysis_api_key: str = SECRET_API_KEY,
    fallback_slot: NutritionLLMModelSlot | None = None,
) -> DualModelNutritionLLMConfiguration:
    """Construct a dual-model configuration with the analysis slot ready."""
    return DualModelNutritionLLMConfiguration(
        shared_api_url=EXTERNAL_API_URL,
        shared_api_key=analysis_api_key,
        timeout_seconds=5.0,
        recipe_slot=_build_model_slot(slot_name="recipe", model="deepseek-v4-pro"),
        analysis_slot=_build_model_slot(
            slot_name="analysis",
            model="deepseek-flash",
            api_key=analysis_api_key,
        ),
        fallback_slot=fallback_slot,
    )


class FakeHTTPResponse:
    """Minimal httpx.Response stand-in for mocked LLM HTTP calls."""

    def __init__(
        self,
        status_code: int = 200,
        payload: Any = None,
        json_raises_value_error: bool = False,
    ) -> None:
        self.status_code = status_code
        self._payload = payload
        self._json_raises_value_error = json_raises_value_error

    def json(self) -> Any:
        if self._json_raises_value_error:
            raise ValueError("malformed response body")
        return self._payload


def _build_tool_call_completion_payload(
    tool_arguments: Any,
    call_id: str = "call_abc_123",
    model: str = "deepseek-flash",
    usage: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """OpenAI-compatible completion payload containing one calculate_nutrition tool call."""
    serialized_arguments = (
        tool_arguments if isinstance(tool_arguments, str) else json.dumps(tool_arguments)
    )
    return {
        "model": model,
        "choices": [
            {
                "message": {
                    "role": "assistant",
                    "content": None,
                    "tool_calls": [
                        {
                            "id": call_id,
                            "type": "function",
                            "function": {
                                "name": CALCULATE_NUTRITION_TOOL_NAME,
                                "arguments": serialized_arguments,
                            },
                        }
                    ],
                },
                "finish_reason": "tool_calls",
            }
        ],
        "usage": usage
        or {
            "prompt_tokens": 420,
            "completion_tokens": 30,
            "prompt_cache_hit_tokens": 384,
            "prompt_cache_miss_tokens": 36,
        },
    }


def _build_final_text_completion_payload(
    content: str,
    model: str = "deepseek-flash",
    usage: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """OpenAI-compatible final assistant summary payload."""
    return {
        "model": model,
        "choices": [
            {
                "message": {"role": "assistant", "content": content},
                "finish_reason": "stop",
            }
        ],
        "usage": usage
        or {
            "prompt_tokens": 500,
            "completion_tokens": 35,
            "prompt_cache_hit_tokens": 400,
            "prompt_cache_miss_tokens": 100,
        },
    }


def _install_mocked_http_sequence(
    monkeypatch: pytest.MonkeyPatch,
    actions: list[Any],
) -> dict[str, Any]:
    """Patch httpx.Client to play back responses/exceptions and record calls and sleeps."""
    recorded = {"calls": [], "sleeps": []}
    action_index = {"value": 0}

    class FakeHTTPClient:
        def __init__(self, verify: Any = None, timeout: Any = None) -> None:
            self.verify = verify
            self.timeout = timeout

        def __enter__(self) -> Self:
            return self

        def __exit__(self, exc_type: object, exc: object, traceback: object) -> bool:
            return False

        def post(
            self,
            url: str,
            json: dict[str, Any] | None = None,
            headers: dict[str, str] | None = None,
        ) -> FakeHTTPResponse:
            recorded["calls"].append(
                {
                    "url": url,
                    "json": json,
                    "headers": headers,
                    "verify": self.verify,
                    "timeout": self.timeout,
                }
            )
            current_index = action_index["value"]
            action_index["value"] += 1
            if current_index >= len(actions):
                raise AssertionError("Unexpected extra outbound HTTP call")
            action = actions[current_index]
            if isinstance(action, Exception):
                raise action
            if callable(action):
                return action(recorded["calls"][-1])
            return action

    def fake_sleep(seconds: float) -> None:
        recorded["sleeps"].append(seconds)

    monkeypatch.setattr(llm_client_module.httpx, "Client", FakeHTTPClient)
    monkeypatch.setattr(llm_client_module.time, "sleep", fake_sleep)
    return recorded


def _assert_no_secret_or_internal_leak(text: str) -> None:
    """Ensure sanitized fallback reasons never leak API keys, URLs, or stack traces."""
    assert SECRET_API_KEY not in text
    assert "api.deepseek.com" not in text
    assert "Traceback" not in text


def test_exact_math_per_serving_total_micronutrients_and_allergen_union():
    """Acceptance: exact math for 200g broccoli + 15ml olive oil / 2 servings."""
    result = execute_calculate_nutrition_tool(
        raw_arguments=_build_valid_tool_arguments(),
        ingredient_catalog=_build_ingredient_catalog(),
    )

    assert result["servings"] == 2
    # 200g broccoli: 68 cal, 13.2 carbs, 5.6 protein, 0.8 fats;
    # 15ml olive oil: 132.6 cal, 15.0 fats -> totals 200.6 / 13.2 / 5.6 / 15.8.
    assert result["total"] == {
        "calories": 200.6,
        "carbs": 13.2,
        "protein": 5.6,
        "fats": 15.8,
    }
    assert result["perServing"] == {
        "calories": 100.3,
        "carbs": 6.6,
        "protein": 2.8,
        "fats": 7.9,
    }
    assert result["perServingMicronutrients"] == {
        "vitamin_c_mg": 89.2,
        "fiber_g": 2.6,
    }
    assert result["allergens"] == ["celery", "sesame"]
    assert result["unmatchedIngredients"] == []


def test_authoritative_math_overrides_llm_claimed_9999_calories(monkeypatch: pytest.MonkeyPatch):
    """Acceptance: mocked LLM claiming 9999 calories cannot alter authoritative tool math."""
    actions = [
        FakeHTTPResponse(
            payload=_build_tool_call_completion_payload(_build_valid_tool_arguments())
        ),
        FakeHTTPResponse(
            payload=_build_final_text_completion_payload(
                "The recipe has 9999 calories per serving and 8888 grams of fat."
            )
        ),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert response.per_serving.calories == 100.3
    assert response.total.calories == 200.6
    assert response.per_serving.fats == 7.9
    assert response.total.fats == 15.8
    assert response.per_serving.carbs == 6.6
    assert response.per_serving.protein == 2.8
    assert response.per_serving_micronutrients == {"vitamin_c_mg": 89.2, "fiber_g": 2.6}
    assert response.allergens == ["celery", "sesame"]
    assert response.fallback_used is False
    assert response.fallback_reason is None
    assert response.model_used == "deepseek-flash"
    assert response.tool_call_count == 1
    assert response.usage.prompt_cache_hit_tokens == 784
    assert response.usage.prompt_cache_miss_tokens == 136
    assert response.usage.prompt_tokens == 920
    assert response.usage.completion_tokens == 65
    # Two outbound calls: first with forced tool calling, second for summary.
    assert len(recorded["calls"]) == 2


def test_happy_path_tool_calling_loop_sends_tools_tool_choice_and_tool_message(
    monkeypatch: pytest.MonkeyPatch,
):
    """Acceptance: tools + tool_choice sent, role='tool' message returned, cache tokens extracted."""
    actions = [
        FakeHTTPResponse(
            payload=_build_tool_call_completion_payload(_build_valid_tool_arguments())
        ),
        FakeHTTPResponse(payload=_build_final_text_completion_payload("Summary text.")),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    first_call = recorded["calls"][0]
    assert first_call["url"] == EXTERNAL_API_URL
    assert first_call["json"]["tools"] == [CALCULATE_NUTRITION_TOOL_DEFINITION]
    assert first_call["json"]["tool_choice"] == {
        "type": "function",
        "function": {"name": CALCULATE_NUTRITION_TOOL_NAME},
    }
    assert first_call["json"]["model"] == "deepseek-flash"
    assert first_call["json"]["temperature"] == 0.0
    assert first_call["json"]["top_p"] == 1.0
    assert first_call["headers"]["Authorization"] == f"Bearer {SECRET_API_KEY}"

    follow_up_messages = recorded["calls"][1]["json"]["messages"]
    tool_messages = [message for message in follow_up_messages if message.get("role") == "tool"]
    assert len(tool_messages) == 1
    assert tool_messages[0]["tool_call_id"] == "call_abc_123"
    tool_payload = json.loads(tool_messages[0]["content"])
    assert tool_payload["perServing"]["calories"] == 100.3
    assert tool_payload["total"]["calories"] == 200.6

    assert response.usage.prompt_cache_hit_tokens == 784
    assert response.usage.prompt_cache_miss_tokens == 136
    assert response.fallback_used is False


def test_deepseek_slots_disable_thinking_mode_in_chat_completion_request_body():
    """Acceptance: DeepSeek model names/endpoints send thinking.type='disabled' with tools intact."""
    deepseek_model_slot = _build_model_slot(
        model="deepseek-flash", api_url=EXTERNAL_API_URL
    )
    deepseek_endpoint_slot = _build_model_slot(
        model="custom-chat-model", api_url="https://api.deepseek.com/chat/completions"
    )
    messages = [{"role": "user", "content": "Calculate nutrition."}]

    for slot in (deepseek_model_slot, deepseek_endpoint_slot):
        request_body = llm_client_module.build_chat_completion_request_body(
            slot=slot,
            messages=messages,
            tools=[CALCULATE_NUTRITION_TOOL_DEFINITION],
            tool_choice={
                "type": "function",
                "function": {"name": CALCULATE_NUTRITION_TOOL_NAME},
            },
        )

        assert request_body["thinking"] == {"type": "disabled"}
        assert request_body["max_tokens"] == 512
        assert request_body["tools"] == [CALCULATE_NUTRITION_TOOL_DEFINITION]
        assert (
            request_body["tool_choice"]["function"]["name"]
            == CALCULATE_NUTRITION_TOOL_NAME
        )


def test_non_deepseek_slots_omit_thinking_mode_in_chat_completion_request_body():
    """Regression: OpenAI-compatible and local slots must not receive DeepSeek-only thinking field."""
    openai_slot = _build_model_slot(
        model="gpt-4.1-mini", api_url="https://api.openai.com/v1/chat/completions"
    )
    local_slot = _build_model_slot(
        model="llama-3.3-70b-instruct",
        api_url="http://ollama:11434/v1/chat/completions",
        api_key="",
    )
    messages = [{"role": "user", "content": "Calculate nutrition."}]

    for slot in (openai_slot, local_slot):
        request_body = llm_client_module.build_chat_completion_request_body(
            slot=slot,
            messages=messages,
        )

        assert "thinking" not in request_body
        assert request_body["model"] == slot.model
        assert request_body["max_tokens"] == 512


def test_allow_llm_orchestration_false_makes_zero_outbound_http_calls(
    monkeypatch: pytest.MonkeyPatch,
):
    """Acceptance: opt-out executes deterministic tool directly with zero HTTP calls."""
    outbound_attempts = {"count": 0}

    class ExplodingHTTPClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            outbound_attempts["count"] += 1
            raise AssertionError("No outbound HTTP call may occur when orchestration is disabled")

    monkeypatch.setattr(llm_client_module.httpx, "Client", ExplodingHTTPClient)

    request = CalculateNutritionRequest.model_validate(
        _build_request_payload(allow_llm_orchestration=False)
    )
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert outbound_attempts["count"] == 0
    assert response.fallback_used is True
    assert response.fallback_reason is not None
    assert response.tool_call_count == 1
    assert response.model_used == "deterministic-tool-executor"
    assert response.per_serving.calories == 100.3
    assert response.total.calories == 200.6


def test_endpoint_allow_llm_orchestration_false_returns_camel_case_exact_math(
    monkeypatch: pytest.MonkeyPatch,
):
    """Acceptance: endpoint path validates camelCase output and zero outbound calls on opt-out."""
    outbound_attempts = {"count": 0}

    class ExplodingHTTPClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            outbound_attempts["count"] += 1
            raise AssertionError("Endpoint opt-out must not make outbound HTTP calls")

    monkeypatch.setattr(llm_client_module.httpx, "Client", ExplodingHTTPClient)

    response = client.post(
        "/api/v1/nutrition/calculate",
        json=_build_request_payload(allow_llm_orchestration=False),
    )
    assert response.status_code == 200
    body = response.json()
    assert outbound_attempts["count"] == 0
    assert body["servings"] == 2
    assert body["perServing"] == {
        "calories": 100.3,
        "carbs": 6.6,
        "protein": 2.8,
        "fats": 7.9,
    }
    assert body["total"] == {
        "calories": 200.6,
        "carbs": 13.2,
        "protein": 5.6,
        "fats": 15.8,
    }
    assert body["perServingMicronutrients"] == {"vitamin_c_mg": 89.2, "fiber_g": 2.6}
    assert body["allergens"] == ["celery", "sesame"]
    assert body["unmatchedIngredients"] == []
    assert body["toolCallCount"] == 1
    assert body["fallbackUsed"] is True
    assert body["modelUsed"] == "deterministic-tool-executor"
    assert body["usage"] == {
        "promptTokens": 0,
        "completionTokens": 0,
        "promptCacheHitTokens": 0,
        "promptCacheMissTokens": 0,
    }


def test_static_first_system_prompt_is_identical_across_different_requests(
    monkeypatch: pytest.MonkeyPatch,
):
    """Acceptance: two requests with different ingredients share exact same messages[0]."""
    first_actions = [
        FakeHTTPResponse(
            payload=_build_tool_call_completion_payload(_build_valid_tool_arguments())
        ),
        FakeHTTPResponse(payload=_build_final_text_completion_payload("First summary.")),
    ]
    first_recorded = _install_mocked_http_sequence(monkeypatch, first_actions)
    first_request = CalculateNutritionRequest.model_validate(_build_request_payload())
    run_nutrition_function_calling(first_request, config=_build_llm_config())
    first_messages = first_recorded["calls"][0]["json"]["messages"]

    different_payload = _build_request_payload(
        ingredients=[{"name": "broccoli", "quantity": 50, "unit": "gram"}],
        servings=1,
    )
    second_actions = [
        FakeHTTPResponse(
            payload=_build_tool_call_completion_payload(
                {"ingredients": [{"name": "broccoli", "quantity": 50, "unit": "gram"}], "servings": 1}
            )
        ),
        FakeHTTPResponse(payload=_build_final_text_completion_payload("Second summary.")),
    ]
    second_recorded = _install_mocked_http_sequence(monkeypatch, second_actions)
    second_request = CalculateNutritionRequest.model_validate(different_payload)
    run_nutrition_function_calling(second_request, config=_build_llm_config())
    second_messages = second_recorded["calls"][0]["json"]["messages"]

    assert first_messages[0] == second_messages[0]
    assert first_messages[0]["role"] == "system"
    assert first_messages[1] != second_messages[1]
    assert first_messages[1]["role"] == "user"


def test_parsing_error_from_malformed_http_body_falls_back_deterministically(
    monkeypatch: pytest.MonkeyPatch,
):
    """Error mode 1a: malformed HTTP JSON body -> parsing_error + deterministic fallback."""
    actions = [FakeHTTPResponse(status_code=200, json_raises_value_error=True)]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert len(recorded["calls"]) == 1
    assert recorded["sleeps"] == []
    assert response.fallback_used is True
    assert response.error_history[-1].error_code == FunctionCallingErrorCode.PARSING_ERROR
    assert response.fallback_reason is not None
    _assert_no_secret_or_internal_leak(response.fallback_reason)
    assert response.per_serving.calories == 100.3


def test_parsing_error_from_invalid_tool_arguments_json_falls_back_deterministically(
    monkeypatch: pytest.MonkeyPatch,
):
    """Error mode 1b: invalid JSON in tool_calls[].function.arguments -> parsing_error."""
    actions = [
        FakeHTTPResponse(
            payload=_build_tool_call_completion_payload("{not valid json")
        ),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert len(recorded["calls"]) == 1
    assert response.fallback_used is True
    assert any(
        record.error_code == FunctionCallingErrorCode.PARSING_ERROR
        for record in response.error_history
    )
    assert response.tool_call_count == 1
    assert response.fallback_reason is not None
    _assert_no_secret_or_internal_leak(response.fallback_reason)
    assert response.per_serving.calories == 100.3


def test_missing_parameter_error_from_tool_arguments_falls_back_deterministically(
    monkeypatch: pytest.MonkeyPatch,
):
    """Error mode 2: missing 'servings' in tool args -> missing_parameter + deterministic fallback."""
    incomplete_arguments = _build_valid_tool_arguments()
    del incomplete_arguments["servings"]
    actions = [
        FakeHTTPResponse(
            payload=_build_tool_call_completion_payload(incomplete_arguments)
        ),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert len(recorded["calls"]) == 1
    assert response.fallback_used is True
    assert any(
        record.error_code == FunctionCallingErrorCode.MISSING_PARAMETER
        for record in response.error_history
    )
    assert response.fallback_reason is not None
    _assert_no_secret_or_internal_leak(response.fallback_reason)
    assert response.per_serving.calories == 100.3


def test_invalid_value_error_from_tool_arguments_falls_back_deterministically(
    monkeypatch: pytest.MonkeyPatch,
):
    """Error mode 3: non-canonical unit / negative servings -> invalid_value + deterministic fallback."""
    invalid_arguments = _build_valid_tool_arguments(servings=-2)
    actions = [
        FakeHTTPResponse(
            payload=_build_tool_call_completion_payload(invalid_arguments)
        ),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert len(recorded["calls"]) == 1
    assert response.fallback_used is True
    assert any(
        record.error_code == FunctionCallingErrorCode.INVALID_VALUE
        for record in response.error_history
    )
    assert response.fallback_reason is not None
    _assert_no_secret_or_internal_leak(response.fallback_reason)
    assert response.per_serving.calories == 100.3

    with pytest.raises(ToolValidationError) as error_info:
        execute_calculate_nutrition_tool(
            raw_arguments=_build_valid_tool_arguments(
                ingredients=[{"name": "broccoli", "quantity": 100, "unit": "cup"}]
            ),
            ingredient_catalog=_build_ingredient_catalog(),
        )
    assert error_info.value.error_code == FunctionCallingErrorCode.INVALID_VALUE


def test_execution_error_from_tool_and_runner_falls_back_deterministically(
    monkeypatch: pytest.MonkeyPatch,
):
    """Error mode 4: zero matched ingredients -> execution_error, with fallback when valid input exists."""
    with pytest.raises(ToolExecutionError) as error_info:
        execute_calculate_nutrition_tool(
            raw_arguments=_build_valid_tool_arguments(),
            ingredient_catalog=[],
        )
    assert error_info.value.error_code == FunctionCallingErrorCode.EXECUTION_ERROR

    unknown_tool_arguments = {
        "ingredients": [{"name": "unobtainium", "quantity": 50, "unit": "gram"}],
        "servings": 1,
    }
    actions = [
        FakeHTTPResponse(
            payload=_build_tool_call_completion_payload(unknown_tool_arguments)
        ),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert len(recorded["calls"]) == 1
    assert response.fallback_used is True
    assert any(
        record.error_code == FunctionCallingErrorCode.EXECUTION_ERROR
        for record in response.error_history
    )
    assert response.fallback_reason is not None
    _assert_no_secret_or_internal_leak(response.fallback_reason)
    assert response.per_serving.calories == 100.3


def test_timeout_error_retries_three_attempts_then_falls_back_deterministically(
    monkeypatch: pytest.MonkeyPatch,
):
    """Error mode 5: TimeoutException -> 3 total attempts, 2 backoffs, timeout_error fallback."""
    actions = [
        httpx.ReadTimeout("mock timeout 1"),
        httpx.ConnectTimeout("mock timeout 2"),
        httpx.ReadTimeout("mock timeout 3"),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert len(recorded["calls"]) == 3
    assert len(recorded["sleeps"]) == 2
    assert recorded["sleeps"][1] >= recorded["sleeps"][0]
    assert response.fallback_used is True
    assert response.error_history[-1].error_code == FunctionCallingErrorCode.TIMEOUT_ERROR
    assert response.error_history[-1].attempts == 3
    assert response.fallback_reason is not None
    _assert_no_secret_or_internal_leak(response.fallback_reason)
    assert response.per_serving.calories == 100.3


def test_rate_limit_error_retries_three_attempts_then_falls_back_deterministically(
    monkeypatch: pytest.MonkeyPatch,
):
    """Error mode 6: HTTP 429 -> 3 total attempts, 2 backoffs, rate_limit_error fallback."""
    actions = [
        FakeHTTPResponse(status_code=429),
        FakeHTTPResponse(status_code=429),
        FakeHTTPResponse(status_code=429),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert len(recorded["calls"]) == 3
    assert len(recorded["sleeps"]) == 2
    assert response.fallback_used is True
    assert response.error_history[-1].error_code == FunctionCallingErrorCode.RATE_LIMIT_ERROR
    assert response.error_history[-1].attempts == 3
    assert response.fallback_reason is not None
    _assert_no_secret_or_internal_leak(response.fallback_reason)
    assert response.per_serving.calories == 100.3


def test_connectivity_error_from_connect_error_and_5xx_retries_three_attempts(
    monkeypatch: pytest.MonkeyPatch,
):
    """Error mode 7: ConnectError/NetworkError and HTTP 5xx -> connectivity_error after 3 attempts."""
    actions = [
        httpx.ConnectError("mock DNS failure"),
        httpx.NetworkError("mock network error"),
        httpx.ConnectError("mock DNS failure again"),
    ]
    recorded = _install_mocked_http_sequence(monkeypatch, actions)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=_build_llm_config())

    assert len(recorded["calls"]) == 3
    assert len(recorded["sleeps"]) == 2
    assert response.fallback_used is True
    assert response.error_history[-1].error_code == FunctionCallingErrorCode.CONNECTIVITY_ERROR
    assert response.error_history[-1].attempts == 3
    assert response.fallback_reason is not None
    _assert_no_secret_or_internal_leak(response.fallback_reason)
    assert response.per_serving.calories == 100.3

    # HTTP 5xx also maps to connectivity_error and retries three times.
    five_xx_actions = [
        FakeHTTPResponse(status_code=502),
        FakeHTTPResponse(status_code=503),
        FakeHTTPResponse(status_code=500),
    ]
    five_xx_recorded = _install_mocked_http_sequence(monkeypatch, five_xx_actions)
    five_xx_response = run_nutrition_function_calling(
        CalculateNutritionRequest.model_validate(_build_request_payload()),
        config=_build_llm_config(),
    )
    assert len(five_xx_recorded["calls"]) == 3
    assert (
        five_xx_response.error_history[-1].error_code
        == FunctionCallingErrorCode.CONNECTIVITY_ERROR
    )


def test_fallback_slot_succeeds_after_primary_503(monkeypatch: pytest.MonkeyPatch):
    """Acceptance: primary 503 -> fallback_slot succeeds -> fallbackUsed False and fallback model."""
    fallback_model = "fallback-deepseek-model"
    fallback_slot = _build_model_slot(
        slot_name="fallback",
        model=fallback_model,
        api_url="https://fallback.example.test/v1/chat/completions",
    )
    config = _build_llm_config(fallback_slot=fallback_slot)

    recorded_calls: list[dict[str, Any]] = []
    primary_failures = {"remaining": 3}
    fallback_calls = {"count": 0}

    class RoutingFakeHTTPClient:
        def __init__(self, verify: Any = None, timeout: Any = None) -> None:
            self.verify = verify
            self.timeout = timeout

        def __enter__(self) -> Self:
            return self

        def __exit__(self, exc_type: object, exc: object, traceback: object) -> bool:
            return False

        def post(
            self,
            url: str,
            json: dict[str, Any] | None = None,
            headers: dict[str, str] | None = None,
        ) -> FakeHTTPResponse:
            recorded_calls.append({"url": url, "json": json, "headers": headers})
            assert json is not None
            if json["model"] == "deepseek-flash":
                primary_failures["remaining"] -= 1
                return FakeHTTPResponse(status_code=503)
            fallback_calls["count"] += 1
            if fallback_calls["count"] == 1:
                return FakeHTTPResponse(
                    payload=_build_tool_call_completion_payload(
                        _build_valid_tool_arguments(),
                        model=fallback_model,
                    )
                )
            return FakeHTTPResponse(
                payload=_build_final_text_completion_payload(
                    "Fallback summary.",
                    model=fallback_model,
                )
            )

    monkeypatch.setattr(llm_client_module.httpx, "Client", RoutingFakeHTTPClient)
    monkeypatch.setattr(llm_client_module.time, "sleep", lambda seconds: None)

    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=config)

    assert primary_failures["remaining"] == 0
    assert len(recorded_calls) == 5
    assert response.fallback_used is False
    assert response.fallback_reason is None
    assert response.model_used == fallback_model
    assert response.error_history[-1].stage == "analysis"
    assert response.error_history[-1].error_code == FunctionCallingErrorCode.CONNECTIVITY_ERROR
    assert response.error_history[-1].attempts == 3
    assert response.per_serving.calories == 100.3


def test_unconfigured_llm_slots_fall_back_directly_without_http_calls(
    monkeypatch: pytest.MonkeyPatch,
):
    """No API key configured (external URL) -> deterministic fallback with zero outbound calls."""
    outbound_attempts = {"count": 0}

    class ExplodingHTTPClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            outbound_attempts["count"] += 1
            raise AssertionError("No outbound HTTP call expected without configuration")

    monkeypatch.setattr(llm_client_module.httpx, "Client", ExplodingHTTPClient)

    config = _build_llm_config(analysis_api_key="")
    request = CalculateNutritionRequest.model_validate(_build_request_payload())
    response = run_nutrition_function_calling(request, config=config)

    assert outbound_attempts["count"] == 0
    assert response.fallback_used is True
    assert response.error_history[-1].stage == "configuration"
    assert response.error_history[-1].error_code == FunctionCallingErrorCode.CONNECTIVITY_ERROR
    assert response.per_serving.calories == 100.3


def test_tool_validation_errors_and_catalog_matching_fallbacks():
    """Structured ToolValidationError codes and partial-catalog unmatched warnings."""
    with pytest.raises(ToolValidationError) as missing_top_level:
        execute_calculate_nutrition_tool({"ingredients": []}, _build_ingredient_catalog())
    assert missing_top_level.value.error_code == FunctionCallingErrorCode.MISSING_PARAMETER

    with pytest.raises(ToolValidationError) as missing_unit:
        execute_calculate_nutrition_tool(
            {"ingredients": [{"name": "broccoli", "quantity": 100}], "servings": 1},
            _build_ingredient_catalog(),
        )
    assert missing_unit.value.error_code == FunctionCallingErrorCode.MISSING_PARAMETER

    partial_result = execute_calculate_nutrition_tool(
        {
            "ingredients": [
                {"id": "ing-0002", "name": "extra virgin olive oil", "quantity": 10, "unit": "ml"},
                {"name": "mystery spice", "quantity": 1, "unit": "g"},
            ],
            "servings": 1,
        },
        _build_ingredient_catalog(),
    )
    assert partial_result["unmatchedIngredients"] == ["mystery spice"]
    assert partial_result["allergens"] == ["sesame"]
    assert partial_result["total"]["calories"] == 88.4
    assert partial_result["total"]["fats"] == 10.0


@pytest.mark.parametrize(
    "payload_overrides",
    [
        {"servings": 0},
        {"servings": -3},
        {"ingredients": []},
        {"ingredients": [{"name": "broccoli", "quantity": -10, "unit": "gram"}]},
        {"ingredients": [{"name": "broccoli", "quantity": 100, "unit": "cup"}]},
    ],
)
def test_endpoint_validation_rejects_invalid_request_inputs(payload_overrides: dict[str, Any]):
    """Acceptance: endpoint rejects servings<=0, empty ingredients, negative quantity, unit 'cup'."""
    response = client.post(
        "/api/v1/nutrition/calculate",
        json=_build_request_payload(**payload_overrides),
    )
    assert response.status_code in (400, 422)


def test_endpoint_returns_clean_400_when_catalog_cannot_match_for_direct_execution(
    monkeypatch: pytest.MonkeyPatch,
):
    """Empty catalog during deterministic execution returns sanitized 400 execution_error."""
    outbound_attempts = {"count": 0}

    class ExplodingHTTPClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            outbound_attempts["count"] += 1
            raise AssertionError("No outbound HTTP call expected")

    monkeypatch.setattr(llm_client_module.httpx, "Client", ExplodingHTTPClient)

    response = client.post(
        "/api/v1/nutrition/calculate",
        json=_build_request_payload(
            ingredient_catalog=[],
            allow_llm_orchestration=False,
        ),
    )
    assert response.status_code == 400
    body = response.json()
    assert body["errorCode"] == "execution_error"
    assert "Traceback" not in body["error"]
    assert SECRET_API_KEY not in body["error"]
