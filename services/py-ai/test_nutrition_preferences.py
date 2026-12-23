"""Unit and FastAPI integration tests for Slice 1A Nutrition Preferences & LLM config.

Covers canonical taxonomies, Mifflin-St Jeor calorie/macro math, timezone-aware ISO 8601
meal times, certifi TLS bundle resolution under Docker SSL_CERT_FILE, dual-model ADR-0005
slot loading, allergen guardrails, zero-network offline tests, and FastAPI camelCase contracts.
"""

from datetime import datetime
from typing import Any, Self

import certifi
import httpx
import pytest
from fastapi.testclient import TestClient
from main import app
from nutrition.llm_config import (
    DEFAULT_NUTRITION_LLM_API_URL,
    load_dual_model_nutrition_llm_configuration_from_environment,
    resolve_httpx_tls_verification_bundle,
)
from nutrition.preferences_suggester import (
    calculate_daily_calorie_target_kcal,
    calculate_daily_macronutrient_targets_grams,
    calculate_mifflin_st_jeor_basal_metabolic_rate,
    suggest_nutrition_preference_defaults,
)
from schemas.nutrition_schemas import (
    CANONICAL_ALLERGIES_AND_INTOLERANCES,
    CANONICAL_DIETARY_PREFERENCES,
    AnonymizedNutritionDefaultsRequest,
)

client = TestClient(app)


def _clear_nutrition_llm_environment(monkeypatch: pytest.MonkeyPatch) -> None:
    """Ensure all Part 2 LLM environment variables are cleared for deterministic test isolation."""
    for variable_name in (
        "LLM_NUTRITION_API_URL",
        "LLM_NUTRITION_API_KEY",
        "LLM_NUTRITION_TIMEOUT_SECONDS",
        "DEEPSEEK_API_KEY",
        "LLM_RECIPE_MODEL",
        "LLM_RECIPE_API_URL",
        "LLM_RECIPE_API_KEY",
        "LLM_RECIPE_TEMPERATURE",
        "LLM_RECIPE_TOP_P",
        "LLM_RECIPE_MAX_TOKENS",
        "LLM_ANALYSIS_MODEL",
        "LLM_ANALYSIS_API_URL",
        "LLM_ANALYSIS_API_KEY",
        "LLM_ANALYSIS_TEMPERATURE",
        "LLM_ANALYSIS_TOP_P",
        "LLM_ANALYSIS_MAX_TOKENS",
        "LLM_FALLBACK_MODEL",
        "LLM_FALLBACK_API_URL",
        "LLM_FALLBACK_API_KEY",
        "SSL_CERT_FILE",
    ):
        monkeypatch.delenv(variable_name, raising=False)


def _build_valid_defaults_payload(**overrides: Any) -> dict[str, Any]:
    """Create a valid anonymized Slice 1A suggest-defaults request dictionary."""
    base_payload: dict[str, Any] = {
        "anonymous_id": "sha256-anon-user-9f8e7d",
        "age": 30,
        "gender": "male",
        "height_cm": 178.0,
        "current_weight_kg": 76.0,
        "target_weight_kg": 72.0,
        "activity_level": "moderately_active",
        "primary_goal": "lose_weight",
        "dietary_preferences": ["vegetarian"],
        "allergies": ["peanuts"],
        "timezone": "Europe/Helsinki",
        "allow_llm_rationale": True,
    }
    base_payload.update(overrides)
    return base_payload


def test_canonical_taxonomies_match_slice_1a_specification_counts_and_slugs():
    assert len(CANONICAL_DIETARY_PREFERENCES) == 16
    assert len(CANONICAL_ALLERGIES_AND_INTOLERANCES) == 12

    request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(
            dietary_preferences=list(CANONICAL_DIETARY_PREFERENCES),
            allergies=list(CANONICAL_ALLERGIES_AND_INTOLERANCES),
        )
    )
    assert tuple(request.dietary_preferences) == CANONICAL_DIETARY_PREFERENCES
    assert tuple(request.allergies) == CANONICAL_ALLERGIES_AND_INTOLERANCES


def test_mifflin_st_jeor_basal_metabolic_rate_handles_male_female_and_neutral_sex_offsets():
    male_bmr = calculate_mifflin_st_jeor_basal_metabolic_rate(
        weight_kg=76.0,
        height_cm=178.0,
        age=30,
        gender="male",
    )
    female_bmr = calculate_mifflin_st_jeor_basal_metabolic_rate(
        weight_kg=76.0,
        height_cm=178.0,
        age=30,
        gender="female",
    )
    neutral_bmr = calculate_mifflin_st_jeor_basal_metabolic_rate(
        weight_kg=76.0,
        height_cm=178.0,
        age=30,
        gender="prefer_not_to_say",
    )

    # 10*76 + 6.25*178 - 5*30 = 760 + 1112.5 - 150 = 1722.5
    assert male_bmr == pytest.approx(1727.5)
    assert female_bmr == pytest.approx(1561.5)
    assert neutral_bmr == pytest.approx(1644.5)


def test_calorie_targets_order_correctly_across_lose_maintain_and_gain_weight_goals():
    lose_request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(primary_goal="lose_weight", target_weight_kg=70.0)
    )
    maintain_request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(primary_goal="maintain_weight", target_weight_kg=76.0)
    )
    gain_request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(primary_goal="gain_weight", target_weight_kg=82.0)
    )

    lose_calories = calculate_daily_calorie_target_kcal(lose_request)
    maintain_calories = calculate_daily_calorie_target_kcal(maintain_request)
    gain_calories = calculate_daily_calorie_target_kcal(gain_request)

    assert 1200 <= lose_calories < maintain_calories < gain_calories <= 5000
    # 1727.5 * 1.55 = 2677.625 -> lose (-450) = 2228, maintain (0) = 2678, gain (+300) = 2978
    assert lose_calories == 2228
    assert maintain_calories == 2678
    assert gain_calories == 2978


def test_calorie_target_clamps_to_safe_physiological_floor_and_ceiling():
    minimum_request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(
            age=75,
            gender="female",
            height_cm=145.0,
            current_weight_kg=42.0,
            target_weight_kg=40.0,
            activity_level="sedentary",
            primary_goal="lose_weight",
        )
    )
    maximum_request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(
            age=22,
            gender="male",
            height_cm=210.0,
            current_weight_kg=165.0,
            target_weight_kg=170.0,
            activity_level="extra_active",
            primary_goal="gain_weight",
        )
    )

    assert calculate_daily_calorie_target_kcal(minimum_request) == 1200
    assert calculate_daily_calorie_target_kcal(maximum_request) == 5000


def test_macronutrient_targets_adapt_to_keto_high_protein_and_low_fat_preferences():
    omnivore_macros = calculate_daily_macronutrient_targets_grams(
        calorie_target=2200,
        dietary_preferences=["omnivore"],
        primary_goal="maintain_weight",
    )
    keto_macros = calculate_daily_macronutrient_targets_grams(
        calorie_target=2200,
        dietary_preferences=["keto"],
        primary_goal="maintain_weight",
    )
    high_protein_macros = calculate_daily_macronutrient_targets_grams(
        calorie_target=2200,
        dietary_preferences=["high-protein"],
        primary_goal="maintain_weight",
    )
    low_fat_macros = calculate_daily_macronutrient_targets_grams(
        calorie_target=2200,
        dietary_preferences=["low-fat"],
        primary_goal="maintain_weight",
    )

    assert keto_macros.carbs < 40
    assert keto_macros.fats > omnivore_macros.fats
    assert high_protein_macros.protein > omnivore_macros.protein
    assert low_fat_macros.fats < omnivore_macros.fats

    for macros in (omnivore_macros, keto_macros, high_protein_macros, low_fat_macros):
        assert 20 <= macros.protein <= 400
        assert 0 <= macros.carbs <= 800
        assert 15 <= macros.fats <= 300


def test_preferred_meal_times_serialize_valid_timezone_aware_iso8601_timestamps(monkeypatch):
    _clear_nutrition_llm_environment(monkeypatch)

    helsinki_request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(timezone="Europe/Helsinki", allow_llm_rationale=False)
    )
    helsinki_response = suggest_nutrition_preference_defaults(helsinki_request)

    assert helsinki_response.preferred_meal_times["breakfast"] == "2026-01-01T08:00:00+02:00"
    assert set(helsinki_response.preferred_meal_times.keys()) == set(helsinki_response.meal_structure)
    for timestamp_text in helsinki_response.preferred_meal_times.values():
        parsed_dt = datetime.fromisoformat(timestamp_text)
        assert parsed_dt.tzinfo is not None

    utc_request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(timezone="UTC", allow_llm_rationale=False)
    )
    utc_response = suggest_nutrition_preference_defaults(utc_request)
    assert utc_response.preferred_meal_times["breakfast"] == "2026-01-01T08:00:00Z"


def test_resolve_httpx_tls_verification_bundle_uses_certifi_for_external_https_despite_ssl_cert_file(
    monkeypatch,
):
    monkeypatch.setenv("SSL_CERT_FILE", "/certs/ca.crt")

    assert (
        resolve_httpx_tls_verification_bundle("https://router.huggingface.co/v1/chat/completions")
        == certifi.where()
    )
    assert (
        resolve_httpx_tls_verification_bundle("https://api.runpod.ai/v2/endpoint/openai/v1/chat/completions")
        == certifi.where()
    )
    assert resolve_httpx_tls_verification_bundle("https://go-api:8443/internal") == "/certs/ca.crt"
    assert resolve_httpx_tls_verification_bundle("https://localhost:11434/v1/chat/completions") == "/certs/ca.crt"
    assert resolve_httpx_tls_verification_bundle("https://llm.service.internal/v1/chat/completions") == "/certs/ca.crt"
    assert resolve_httpx_tls_verification_bundle("http://ollama:11434/v1/chat/completions") is True


def test_load_dual_model_nutrition_llm_configuration_supports_adr_0005_slots_and_overrides(
    monkeypatch,
):
    _clear_nutrition_llm_environment(monkeypatch)
    default_config = load_dual_model_nutrition_llm_configuration_from_environment()

    assert default_config.shared_api_url == DEFAULT_NUTRITION_LLM_API_URL
    assert default_config.timeout_seconds == 90.0
    assert default_config.recipe_slot.model == "deepseek-v4-pro"
    assert default_config.analysis_slot.model == "deepseek-flash"
    assert default_config.recipe_slot.temperature == 1.0
    assert default_config.recipe_slot.top_p == 0.95
    assert default_config.recipe_slot.max_tokens == 4096
    assert default_config.analysis_slot.temperature == 0.0
    assert default_config.analysis_slot.top_p == 1.0
    assert default_config.analysis_slot.max_tokens == 4096
    assert default_config.fallback_slot is None
    assert default_config.recipe_slot.is_ready_for_outbound_inference() is False

    monkeypatch.setenv("DEEPSEEK_API_KEY", "sk_deepseek_test_shared_token")
    monkeypatch.setenv("LLM_RECIPE_MODEL", "deepseek-v4-pro")
    monkeypatch.setenv("LLM_ANALYSIS_MODEL", "deepseek-flash")
    monkeypatch.setenv("LLM_ANALYSIS_API_URL", "https://api.groq.com/openai/v1/chat/completions")
    monkeypatch.setenv("LLM_ANALYSIS_API_KEY", "gsk_override_key")
    monkeypatch.setenv("LLM_FALLBACK_MODEL", "deepseek-flash")

    configured = load_dual_model_nutrition_llm_configuration_from_environment()
    assert configured.recipe_slot.api_key == "sk_deepseek_test_shared_token"
    assert configured.recipe_slot.model == "deepseek-v4-pro"
    assert configured.recipe_slot.is_ready_for_outbound_inference() is True
    assert configured.analysis_slot.api_url == "https://api.groq.com/openai/v1/chat/completions"
    assert configured.analysis_slot.api_key == "gsk_override_key"
    assert configured.fallback_slot is not None
    assert configured.fallback_slot.model == "deepseek-flash"


def test_allow_llm_rationale_false_makes_zero_outbound_http_calls_even_with_api_key(monkeypatch):
    _clear_nutrition_llm_environment(monkeypatch)
    monkeypatch.setenv("LLM_NUTRITION_API_KEY", "hf_fake_key_should_not_be_used")

    http_calls_attempted: list[str] = []

    class ForbiddenHttpClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            http_calls_attempted.append("client_initialized")
            raise AssertionError("httpx.Client must not be called when allow_llm_rationale=False")

    monkeypatch.setattr("nutrition.preferences_suggester.httpx.Client", ForbiddenHttpClient)

    request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(allow_llm_rationale=False)
    )
    response = suggest_nutrition_preference_defaults(request)

    assert http_calls_attempted == []
    assert response.fallback_used is True
    assert "Mifflin-St Jeor" in response.rationale


def test_external_https_llm_client_passes_certifi_verify_and_returns_rationale_on_mocked_success(
    monkeypatch,
):
    _clear_nutrition_llm_environment(monkeypatch)
    monkeypatch.setenv("SSL_CERT_FILE", "/certs/ca.crt")
    monkeypatch.setenv("LLM_NUTRITION_API_URL", "https://router.huggingface.co/v1/chat/completions")
    monkeypatch.setenv("LLM_NUTRITION_API_KEY", "hf_mock_token")

    captured_client_kwargs: list[dict[str, Any]] = []
    captured_post_calls: list[dict[str, Any]] = []

    class MockSuccessHttpClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            captured_client_kwargs.append(kwargs)

        def __enter__(self) -> Self:
            return self

        def __exit__(self, exc_type: object, exc_val: object, exc_tb: object) -> bool:
            return False

        def post(self, url: str, json: dict[str, Any], headers: dict[str, str]) -> httpx.Response:
            captured_post_calls.append({"url": url, "json": json, "headers": headers})
            return httpx.Response(
                status_code=200,
                json={
                    "choices": [
                        {
                            "message": {
                                "role": "assistant",
                                "content": (
                                    "Your 2228 kcal target applies a steady 450 kcal Mifflin-St Jeor "
                                    "deficit with elevated plant-friendly protein to preserve lean mass."
                                ),
                            }
                        }
                    ]
                },
            )

    monkeypatch.setattr("nutrition.preferences_suggester.httpx.Client", MockSuccessHttpClient)

    request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(allow_llm_rationale=True)
    )
    response = suggest_nutrition_preference_defaults(request)

    assert len(captured_client_kwargs) == 1
    assert captured_client_kwargs[0]["verify"] == certifi.where()
    assert len(captured_post_calls) == 1
    serialized_messages = str(captured_post_calls[0]["json"]["messages"])
    assert "sha256-anon-user-9f8e7d" not in serialized_messages
    assert response.fallback_used is False
    assert "2228 kcal" in response.rationale


def test_llm_rationale_violating_allergen_guardrail_is_rejected_for_deterministic_fallback(
    monkeypatch,
):
    _clear_nutrition_llm_environment(monkeypatch)
    monkeypatch.setenv("LLM_NUTRITION_API_KEY", "hf_mock_token")

    class MockUnsafeAllergenHttpClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            pass

        def __enter__(self) -> Self:
            return self

        def __exit__(self, exc_type: object, exc_val: object, exc_tb: object) -> bool:
            return False

        def post(self, url: str, json: dict[str, Any], headers: dict[str, str]) -> httpx.Response:
            return httpx.Response(
                status_code=200,
                json={
                    "choices": [
                        {
                            "message": {
                                "content": (
                                    "Reach your daily fat and protein goals with peanut butter snacks "
                                    "between meals."
                                )
                            }
                        }
                    ]
                },
            )

    monkeypatch.setattr("nutrition.preferences_suggester.httpx.Client", MockUnsafeAllergenHttpClient)

    request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(allergies=["peanuts"], allow_llm_rationale=True)
    )
    response = suggest_nutrition_preference_defaults(request)

    assert response.fallback_used is True
    assert "peanut" not in response.rationale.lower()


@pytest.mark.parametrize("failure_mode", ["timeout", "rate_limit_429", "network_error"])
def test_llm_client_falls_back_cleanly_on_timeout_rate_limit_and_network_errors(
    monkeypatch,
    failure_mode: str,
):
    _clear_nutrition_llm_environment(monkeypatch)
    monkeypatch.setenv("LLM_NUTRITION_API_KEY", "hf_mock_token")

    class MockFailingHttpClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            pass

        def __enter__(self) -> Self:
            return self

        def __exit__(self, exc_type: object, exc_val: object, exc_tb: object) -> bool:
            return False

        def post(self, url: str, json: dict[str, Any], headers: dict[str, str]) -> httpx.Response:
            if failure_mode == "timeout":
                raise httpx.ReadTimeout("Simulated Hugging Face cold-start timeout")
            if failure_mode == "network_error":
                raise httpx.ConnectError("Simulated DNS/network failure")
            return httpx.Response(status_code=429, json={"error": "Rate limit exceeded"})

    monkeypatch.setattr("nutrition.preferences_suggester.httpx.Client", MockFailingHttpClient)

    request = AnonymizedNutritionDefaultsRequest.model_validate(
        _build_valid_defaults_payload(allow_llm_rationale=True)
    )
    response = suggest_nutrition_preference_defaults(request)

    assert response.fallback_used is True
    assert response.calorie_target == 2228
    assert "Mifflin-St Jeor" in response.rationale


def test_suggest_defaults_fastapi_endpoint_returns_exact_camel_case_contract(monkeypatch):
    _clear_nutrition_llm_environment(monkeypatch)

    http_response = client.post(
        "/api/v1/nutrition/preferences/suggest-defaults",
        json=_build_valid_defaults_payload(allow_llm_rationale=False),
    )

    assert http_response.status_code == 200
    body = http_response.json()

    expected_keys = {
        "calorieTarget",
        "macronutrientTargets",
        "mealsPerDay",
        "snacksPerDay",
        "mealStructure",
        "preferredMealTimes",
        "cuisinePreferences",
        "rationale",
        "fallbackUsed",
    }
    assert set(body.keys()) == expected_keys
    assert set(body["macronutrientTargets"].keys()) == {"protein", "carbs", "fats"}
    assert body["calorieTarget"] == 2228
    assert body["mealsPerDay"] == 3
    assert body["snacksPerDay"] == 1
    assert body["mealStructure"] == ["breakfast", "lunch", "snack", "dinner"]
    assert body["preferredMealTimes"]["breakfast"] == "2026-01-01T08:00:00+02:00"
    assert body["fallbackUsed"] is True


@pytest.mark.parametrize(
    "invalid_overrides",
    [
        {"timezone": "Mars/Olympus_Mons"},
        {"timezone": "/etc/passwd"},
        {"age": 9},
        {"height_cm": 45.0},
        {"current_weight_kg": 450.0},
        {"anonymous_id": "leaked.user@example.com"},
        {"dietary_preferences": ["bad@email.com"]},
        {"dietary_preferences": ["x" * 65]},
        {"dietary_preferences": ["-leading"]},
        {"dietary_preferences": ["bad_slug"]},
        {"dietary_preferences": ["café"]},
        {"allergies": ["bad@email.com"]},
        {"allergies": ["x" * 65]},
        {"allergies": ["-leading"]},
        {"allergies": ["bad_slug"]},
        {"allergies": ["café"]},
    ],
)
def test_suggest_defaults_fastapi_endpoint_rejects_invalid_timezone_biometrics_or_taxonomy_with_422(
    invalid_overrides: dict[str, Any],
):
    http_response = client.post(
        "/api/v1/nutrition/preferences/suggest-defaults",
        json=_build_valid_defaults_payload(**invalid_overrides),
    )
    assert http_response.status_code == 422


def test_suggest_defaults_fastapi_endpoint_accepts_custom_allergy_and_preference_terms(
    monkeypatch,
):
    _clear_nutrition_llm_environment(monkeypatch)

    http_response = client.post(
        "/api/v1/nutrition/preferences/suggest-defaults",
        json=_build_valid_defaults_payload(
            dietary_preferences=["low-fodmap", " Low-Fodmap "],
            allergies=["tomato", " Tomato "],
            allow_llm_rationale=False,
        ),
    )

    assert http_response.status_code == 200
    body = http_response.json()
    assert body["calorieTarget"] == 2228
    assert body["fallbackUsed"] is True
