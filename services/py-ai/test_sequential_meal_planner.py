"""Deterministic unit + golden-eval tests for Slice 2B Sequential Meal Planner.

Covers the exact 5-step sequence and temperatures, chained prompt content, static-first
prefix caching, daily/weekly durations, hidden-allergen blocking, PII scrubbing, the 8%
serving refinement, single-meal regeneration, offline/opt-out fallback, and schema
validation. All HTTP is mocked; no live LLM calls.
"""

import json
from typing import Any

import nutrition.llm_client as llm_client_module
import nutrition.sequential_meal_planner as planner_module
import pytest
from fastapi.testclient import TestClient
from main import app
from nutrition.allergen_guardrails import (
    CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS,
    recipe_contains_forbidden_allergen,
)
from nutrition.llm_client import LLMChatCompletionResult
from nutrition.llm_config import (
    DualModelNutritionLLMConfiguration,
    NutritionLLMModelSlot,
)
from nutrition.sequential_meal_planner import (
    generate_sequential_meal_plan,
    regenerate_single_meal_in_plan,
)
from pydantic import ValidationError
from schemas.nutrition_schemas import (
    CalculateNutritionResponse,
    GenerateMealPlanRequest,
    LLMCallUsage,
    NutritionValues,
    RegenerateMealRequest,
)

client = TestClient(app)

EXTERNAL_API_URL = "https://api.deepseek.com/chat/completions"
SECRET_API_KEY = "sk-secret-test-key-should-never-leak"


# ---------------------------------------------------------------------------
# Fixtures
# ---------------------------------------------------------------------------

def _clear_nutrition_llm_environment(monkeypatch: pytest.MonkeyPatch) -> None:
    """Clear all Part 2 LLM environment variables for deterministic offline tests."""
    for variable_name in (
        "LLM_NUTRITION_API_URL",
        "LLM_NUTRITION_API_KEY",
        "LLM_NUTRITION_TIMEOUT_SECONDS",
        "DEEPSEEK_API_KEY",
        "LLM_RECIPE_MODEL",
        "LLM_RECIPE_API_URL",
        "LLM_RECIPE_API_KEY",
        "LLM_ANALYSIS_MODEL",
        "LLM_ANALYSIS_API_URL",
        "LLM_ANALYSIS_API_KEY",
        "LLM_FALLBACK_MODEL",
        "LLM_FALLBACK_API_URL",
        "LLM_FALLBACK_API_KEY",
        "SSL_CERT_FILE",
    ):
        monkeypatch.delenv(variable_name, raising=False)


def _build_model_slot(
    slot_name: str,
    model: str,
    api_key: str = SECRET_API_KEY,
    temperature: float = 0.0,
    top_p: float = 1.0,
) -> NutritionLLMModelSlot:
    """Construct a ready model slot for deterministic planner tests."""
    return NutritionLLMModelSlot(
        slot_name=slot_name,
        api_url=EXTERNAL_API_URL,
        api_key=api_key,
        model=model,
        temperature=temperature,
        top_p=top_p,
        max_tokens=1024,
        timeout_seconds=5.0,
        has_explicit_local_endpoint=False,
    )


def _build_llm_config(
    analysis_api_key: str = SECRET_API_KEY,
) -> DualModelNutritionLLMConfiguration:
    """Construct a dual-model configuration with both slots ready."""
    return DualModelNutritionLLMConfiguration(
        shared_api_url=EXTERNAL_API_URL,
        shared_api_key=analysis_api_key,
        timeout_seconds=5.0,
        recipe_slot=_build_model_slot(
            "recipe", "deepseek-v4-pro", api_key=analysis_api_key, temperature=1.0, top_p=0.95
        ),
        analysis_slot=_build_model_slot(
            "analysis", "deepseek-flash", api_key=analysis_api_key, temperature=0.0, top_p=1.0
        ),
        fallback_slot=None,
    )


def _build_test_ingredient_catalog() -> list[dict[str, Any]]:
    """100 kcal / 100g reference values for deterministic nutrition math."""
    return [
        {
            "id": "ing-grain",
            "label": "whole grain",
            "unit": "gram",
            "quantity": 100,
            "allergens": [],
            "nutrition": {"calories": 100, "carbs": 20, "protein": 4, "fats": 1},
            "micronutrients": {},
        },
        {
            "id": "ing-protein",
            "label": "lean protein",
            "unit": "gram",
            "quantity": 100,
            "allergens": [],
            "nutrition": {"calories": 100, "carbs": 0, "protein": 20, "fats": 2},
            "micronutrients": {},
        },
        {
            "id": "ing-veggie",
            "label": "steamed vegetable",
            "unit": "gram",
            "quantity": 100,
            "allergens": [],
            "nutrition": {"calories": 100, "carbs": 15, "protein": 3, "fats": 0},
            "micronutrients": {},
        },
    ]


def _make_recipe(
    recipe_id: str,
    title: str,
    meal: str,
    ingredient_id: str,
    ingredient_name: str,
    quantity: float,
) -> dict[str, Any]:
    """Build a single retrieved-recipe dict from a catalog ingredient."""
    return {
        "id": recipe_id,
        "title": title,
        "cuisine": "Mediterranean",
        "meal": meal,
        "servings": 1.0,
        "time": 15,
        "difficulty_level": "easy",
        "summary": f"Summary for {title}.",
        "dietary_tags": ["vegetarian"],
        "allergens": [],
        "source": "my-rag-database",
        "img": f"/img/{recipe_id}.svg",
        "ingredients": [{"id": ingredient_id, "name": ingredient_name, "quantity": quantity, "unit": "gram"}],
        "preparation": [{"step": "Cook", "description": "Simmer until done.", "ingredients": [ingredient_id]}],
        "relevance_score": 0.9,
    }


def _build_three_recipe_fixture() -> list[dict[str, Any]]:
    """Three 500-kcal recipes (one per meal type), no alternatives."""
    return [
        _make_recipe("rec-b1", "Whole Grain Porridge", "breakfast", "ing-grain", "whole grain", 500),
        _make_recipe("rec-l1", "Lean Protein Bowl", "lunch", "ing-protein", "lean protein", 500),
        _make_recipe("rec-d1", "Steamed Vegetable Plate", "dinner", "ing-veggie", "steamed vegetable", 500),
    ]


def _build_weekly_recipe_fixture() -> list[dict[str, Any]]:
    """Six recipes (two per meal type) so weekly plans can vary across days."""
    return [
        _make_recipe("rec-b1", "Whole Grain Porridge", "breakfast", "ing-grain", "whole grain", 500),
        _make_recipe("rec-b2", "Berry Oat Bowl", "breakfast", "ing-grain", "whole grain", 400),
        _make_recipe("rec-l1", "Lean Protein Bowl", "lunch", "ing-protein", "lean protein", 500),
        _make_recipe("rec-l2", "Grilled Protein Salad", "lunch", "ing-protein", "lean protein", 400),
        _make_recipe("rec-d1", "Steamed Vegetable Plate", "dinner", "ing-veggie", "steamed vegetable", 500),
        _make_recipe("rec-d2", "Roasted Vegetable Medley", "dinner", "ing-veggie", "steamed vegetable", 400),
    ]


def _build_allergen_recipe_fixture() -> list[dict[str, Any]]:
    """Recipes with hidden allergens (empty allergens arrays but forbidden titles)."""
    return [
        {
            "id": "rec-peanut",
            "title": "Peanut Sauce Noodles",
            "cuisine": "Asian",
            "meal": "lunch",
            "servings": 1.0,
            "time": 15,
            "difficulty_level": "easy",
            "summary": "",
            "dietary_tags": [],
            "allergens": [],
            "source": "rag",
            "img": "",
            "ingredients": [{"id": "ing-grain", "name": "whole grain", "quantity": 300, "unit": "gram"}],
            "preparation": [],
            "relevance_score": 0.9,
        },
        {
            "id": "rec-butter",
            "title": "Garlic Butter Vegetables",
            "cuisine": "Italian",
            "meal": "dinner",
            "servings": 1.0,
            "time": 15,
            "difficulty_level": "easy",
            "summary": "",
            "dietary_tags": [],
            "allergens": [],
            "source": "rag",
            "img": "",
            "ingredients": [{"id": "ing-veggie", "name": "steamed vegetable", "quantity": 300, "unit": "gram"}],
            "preparation": [],
            "relevance_score": 0.9,
        },
        {
            "id": "rec-safe",
            "title": "Quinoa Veggie Bowl",
            "cuisine": "Mediterranean",
            "meal": "lunch",
            "servings": 1.0,
            "time": 15,
            "difficulty_level": "easy",
            "summary": "",
            "dietary_tags": ["vegetarian"],
            "allergens": [],
            "source": "rag",
            "img": "",
            "ingredients": [{"id": "ing-grain", "name": "whole grain", "quantity": 300, "unit": "gram"}],
            "preparation": [],
            "relevance_score": 0.9,
        },
        {
            "id": "rec-safe2",
            "title": "Steamed Veggie Plate",
            "cuisine": "Mediterranean",
            "meal": "dinner",
            "servings": 1.0,
            "time": 15,
            "difficulty_level": "easy",
            "summary": "",
            "dietary_tags": ["vegetarian"],
            "allergens": [],
            "source": "rag",
            "img": "",
            "ingredients": [{"id": "ing-veggie", "name": "steamed vegetable", "quantity": 300, "unit": "gram"}],
            "preparation": [],
            "relevance_score": 0.9,
        },
    ]


def _build_generate_payload(**overrides: Any) -> dict[str, Any]:
    """Valid daily GenerateMealPlanRequest payload with deep merge for nested dicts."""
    payload: dict[str, Any] = {
        "anonymous_id": "sha256-anon-mealplan-001",
        "user_profile": {
            "bmi": 23.4,
            "age": 30,
            "gender": "male",
            "activity_level": "moderately_active",
            "primary_goal": "lose_weight",
            "medical_conditions": "",
            "allow_ai_processing": True,
        },
        "user_preferences": {
            "timezone": "Europe/Helsinki",
            "dietary_preferences": ["vegetarian"],
            "allergies": [],
            "disliked_ingredients": [],
            "cuisine_preferences": ["Italian"],
            "calorie_target": 2000,
            "macronutrient_targets": {"protein": 110, "carbs": 225, "fats": 67},
            "meals_per_day": 3,
            "snacks_per_day": 0,
            "meal_structure": ["breakfast", "lunch", "dinner"],
            "preferred_meal_times": {
                "breakfast": "2026-12-18T08:00:00+02:00",
                "lunch": "2026-12-18T12:30:00+02:00",
                "dinner": "2026-12-18T19:00:00+02:00",
            },
        },
        "duration": "daily",
        "start_date": "2026-12-19",
        "retrieved_recipes": _build_three_recipe_fixture(),
        "ingredient_catalog": _build_test_ingredient_catalog(),
        "preference_history_summary": "",
    }
    for key, value in overrides.items():
        if key in ("user_profile", "user_preferences") and isinstance(value, dict):
            payload[key].update(value)
        else:
            payload[key] = value
    return payload


def _build_regenerate_payload(**overrides: Any) -> dict[str, Any]:
    """Valid RegenerateMealRequest payload with deep merge for nested dicts."""
    payload: dict[str, Any] = {
        "user_profile": {
            "bmi": 23.4,
            "age": 30,
            "gender": "male",
            "activity_level": "moderately_active",
            "primary_goal": "lose_weight",
            "medical_conditions": "",
            "allow_ai_processing": False,
        },
        "user_preferences": {
            "timezone": "Europe/Helsinki",
            "dietary_preferences": ["vegetarian"],
            "allergies": [],
            "disliked_ingredients": [],
            "cuisine_preferences": ["Italian"],
            "calorie_target": 2000,
            "macronutrient_targets": {"protein": 110, "carbs": 225, "fats": 67},
            "meals_per_day": 3,
            "snacks_per_day": 0,
            "meal_structure": ["breakfast", "lunch", "dinner"],
            "preferred_meal_times": {},
        },
        "day_date": "2026-12-19",
        "slot_index": 0,
        "meal_type": "breakfast",
        "scheduled_time": "2026-12-19T08:00:00+02:00",
        "target_calories": 500,
        "excluded_recipe_ids": [],
        "retrieved_recipes": _build_weekly_recipe_fixture(),
        "ingredient_catalog": _build_test_ingredient_catalog(),
    }
    for key, value in overrides.items():
        if key in ("user_profile", "user_preferences") and isinstance(value, dict):
            payload[key].update(value)
        else:
            payload[key] = value
    return payload


def _install_mocked_planner_llm(
    monkeypatch: pytest.MonkeyPatch,
    step_contents: list[str],
    record: dict[str, Any],
) -> None:
    """Patch call_openai_compatible_chat_completion to return canned JSON per step."""
    call_index = {"value": 0}

    def fake_chat_completion(slot: NutritionLLMModelSlot, messages: list[dict[str, str]], **kwargs: Any):
        index = call_index["value"]
        call_index["value"] += 1
        record["calls"].append({"slot": slot, "messages": messages})
        content = step_contents[index] if index < len(step_contents) else "{}"
        return LLMChatCompletionResult(
            content=content,
            model=slot.model,
            usage=LLMCallUsage(
                prompt_tokens=100,
                completion_tokens=20,
                prompt_cache_hit_tokens=80,
                prompt_cache_miss_tokens=20,
            ),
        )

    monkeypatch.setattr(planner_module, "call_openai_compatible_chat_completion", fake_chat_completion)


def _install_mocked_nutrition_function_calling(
    monkeypatch: pytest.MonkeyPatch,
    record: dict[str, Any] | None = None,
    per_serving_calories: float = 500.0,
) -> None:
    """Patch run_nutrition_function_calling to return canned authoritative nutrition."""
    def fake_run_nutrition(request: Any, config: Any = None) -> CalculateNutritionResponse:
        if record is not None:
            record["nutrition_calls"].append(
                {
                    "servings": request.servings,
                    "ingredient_names": [ingredient.name for ingredient in request.ingredients],
                }
            )
        return CalculateNutritionResponse(
            servings=request.servings,
            per_serving=NutritionValues(
                calories=per_serving_calories, carbs=50, protein=25, fats=15
            ),
            total=NutritionValues(
                calories=per_serving_calories * request.servings,
                carbs=50 * request.servings,
                protein=25 * request.servings,
                fats=15 * request.servings,
            ),
            per_serving_micronutrients={},
            allergens=[],
            model_used="mock-nutrition",
        )

    monkeypatch.setattr(planner_module, "run_nutrition_function_calling", fake_run_nutrition)


def _default_step_contents() -> list[str]:
    """Canned per-step LLM JSON content for chaining/static-first tests."""
    return [
        json.dumps(
            {
                "strategy_summary": "UNIQUE_STRATEGY_SENTINEL",
                "daily_calorie_target": 2000,
                "macronutrient_targets": {"protein": 110, "carbs": 225, "fats": 67},
                "meal_calorie_shares": {"breakfast": 0.3, "lunch": 0.4, "dinner": 0.3},
                "nutritionist_guidance": "Balanced.",
            }
        ),
        json.dumps(
            {
                "days": [
                    {
                        "day_date": "2026-12-19",
                        "slots": [
                            {
                                "slot_index": 0,
                                "meal_type": "breakfast",
                                "scheduled_time": "2026-12-19T08:00:00+02:00",
                                "target_calories": 600,
                                "candidate_recipe_ids": ["rec-b1"],
                            },
                            {
                                "slot_index": 1,
                                "meal_type": "lunch",
                                "scheduled_time": "2026-12-19T12:30:00+02:00",
                                "target_calories": 800,
                                "candidate_recipe_ids": ["rec-l1"],
                            },
                        ],
                    }
                ]
            }
        ),
        json.dumps(
            {
                "days": [
                    {
                        "day_date": "2026-12-19",
                        "meals": [
                            {"slot_index": 0, "meal_type": "breakfast", "recipe_id": "rec-b1", "servings": 1.0, "alternatives": []},
                            {"slot_index": 1, "meal_type": "lunch", "recipe_id": "rec-l1", "servings": 1.0, "alternatives": []},
                        ],
                    }
                ]
            }
        ),
        json.dumps({"nutrition_summary": "Summarized."}),
        json.dumps({"refinement_notes": "Refined."}),
    ]


# ---------------------------------------------------------------------------
# Schema validation + serialization
# ---------------------------------------------------------------------------

def test_generate_request_rejects_invalid_duration_start_date_calories_and_recipes():
    with pytest.raises(ValidationError):
        GenerateMealPlanRequest.model_validate(_build_generate_payload(duration="monthly"))
    with pytest.raises(ValidationError):
        GenerateMealPlanRequest.model_validate(_build_generate_payload(start_date="2026-13-40"))
    with pytest.raises(ValidationError):
        GenerateMealPlanRequest.model_validate(
            _build_generate_payload(user_preferences={"calorie_target": 500})
        )
    with pytest.raises(ValidationError):
        GenerateMealPlanRequest.model_validate(
            _build_generate_payload(user_preferences={"calorie_target": 7000})
        )
    with pytest.raises(ValidationError):
        GenerateMealPlanRequest.model_validate(_build_generate_payload(retrieved_recipes=[]))


def test_generate_response_serializes_camel_case(monkeypatch: pytest.MonkeyPatch):
    _clear_nutrition_llm_environment(monkeypatch)
    response = client.post(
        "/api/v1/nutrition/meal-plans/generate",
        json=_build_generate_payload(user_profile={"allow_ai_processing": False}),
    )
    assert response.status_code == 200
    body = response.json()
    assert "startDate" in body
    assert "endDate" in body
    assert "strategySummary" in body
    assert "pipelineSteps" in body
    assert "guardrailReplacements" in body
    assert "fallbackUsed" in body
    assert body["days"][0]["calorieDeviationPct"] is not None
    assert "wasRefined" in body["days"][0]
    assert "stepNumber" in body["pipelineSteps"][0]
    assert "topP" in body["pipelineSteps"][0]
    assert "promptCacheHitTokens" in body["pipelineSteps"][0]


# ---------------------------------------------------------------------------
# 5-step sequence, temperatures, and chaining
# ---------------------------------------------------------------------------

def test_five_step_sequence_names_order_temperatures_and_slots(monkeypatch: pytest.MonkeyPatch):
    record: dict[str, Any] = {"calls": [], "nutrition_calls": []}
    _install_mocked_planner_llm(monkeypatch, _default_step_contents(), record)
    _install_mocked_nutrition_function_calling(monkeypatch, record)

    request = GenerateMealPlanRequest.model_validate(_build_generate_payload())
    response = generate_sequential_meal_plan(request, llm_configuration=_build_llm_config())

    step_names = [step.step_name for step in response.pipeline_steps]
    assert step_names == [
        "initial_assessment",
        "meal_structure",
        "recipe_grounding",
        "nutritional_analysis",
        "refinement",
    ]
    assert [step.step_number for step in response.pipeline_steps] == [1, 2, 3, 4, 5]
    assert len(record["calls"]) == 5

    expected = [
        ("analysis", "deepseek-flash", 0.2, 0.9),
        ("analysis", "deepseek-flash", 0.4, 0.9),
        ("recipe", "deepseek-v4-pro", 1.0, 0.95),
        ("analysis", "deepseek-flash", 0.0, 1.0),
        ("analysis", "deepseek-flash", 0.2, 0.9),
    ]
    for index, (slot_name, model, temperature, top_p) in enumerate(expected):
        recorded_slot = record["calls"][index]["slot"]
        assert recorded_slot.slot_name == slot_name
        assert recorded_slot.model == model
        assert recorded_slot.temperature == temperature
        assert recorded_slot.top_p == top_p
        assert response.pipeline_steps[index].temperature == temperature
        assert response.pipeline_steps[index].top_p == top_p

    # Step 4 routed nutrition through the function-calling runner.
    assert len(record["nutrition_calls"]) >= 2


def test_step_chaining_consumes_prior_step_outputs(monkeypatch: pytest.MonkeyPatch):
    record: dict[str, Any] = {"calls": [], "nutrition_calls": []}
    _install_mocked_planner_llm(monkeypatch, _default_step_contents(), record)
    _install_mocked_nutrition_function_calling(monkeypatch, record)

    request = GenerateMealPlanRequest.model_validate(_build_generate_payload())
    generate_sequential_meal_plan(request, llm_configuration=_build_llm_config())

    step1_user = record["calls"][0]["messages"][1]["content"]
    step2_user = record["calls"][1]["messages"][1]["content"]
    step3_user = record["calls"][2]["messages"][1]["content"]
    step4_user = record["calls"][3]["messages"][1]["content"]
    step5_user = record["calls"][4]["messages"][1]["content"]

    # Step 2 prompt contains step 1's strategy output.
    assert "UNIQUE_STRATEGY_SENTINEL" in step2_user
    # Step 3 prompt contains step 2's slots + retrieved recipe IDs/titles.
    assert "rec-b1" in step3_user and "rec-l1" in step3_user
    assert "Whole Grain Porridge" in step3_user
    # Step 4 prompt contains grounded meals.
    assert "rec-b1" in step4_user and "rec-l1" in step4_user
    # Step 5 prompt contains totals/deviation.
    assert "calorie_target" in step5_user or "calorieDeviationPct" in step5_user
    # Step 1's own prompt does not yet contain the strategy sentinel.
    assert "UNIQUE_STRATEGY_SENTINEL" not in step1_user


def test_static_first_prompts_identical_across_different_runs(monkeypatch: pytest.MonkeyPatch):
    first_record: dict[str, Any] = {"calls": [], "nutrition_calls": []}
    _install_mocked_planner_llm(monkeypatch, _default_step_contents(), first_record)
    _install_mocked_nutrition_function_calling(monkeypatch, first_record)
    first_request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(user_profile={"primary_goal": "lose_weight"})
    )
    generate_sequential_meal_plan(first_request, llm_configuration=_build_llm_config())

    second_record: dict[str, Any] = {"calls": [], "nutrition_calls": []}
    _install_mocked_planner_llm(monkeypatch, _default_step_contents(), second_record)
    _install_mocked_nutrition_function_calling(monkeypatch, second_record)
    second_request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(
            user_profile={"primary_goal": "build_muscle"},
            start_date="2026-12-26",
            duration="weekly",
        )
    )
    generate_sequential_meal_plan(second_request, llm_configuration=_build_llm_config())

    for step_index in range(5):
        first_system = first_record["calls"][step_index]["messages"][0]
        second_system = second_record["calls"][step_index]["messages"][0]
        assert first_system["role"] == "system"
        assert first_system["content"] == second_system["content"]
    # Few-shot examples are embedded in the static system prompt.
    assert "Few-shot example" in first_record["calls"][0]["messages"][0]["content"]


# ---------------------------------------------------------------------------
# Daily / weekly durations
# ---------------------------------------------------------------------------

def test_daily_plan_returns_one_day(monkeypatch: pytest.MonkeyPatch):
    _clear_nutrition_llm_environment(monkeypatch)
    request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(
            duration="daily",
            user_profile={"allow_ai_processing": False},
        )
    )
    response = generate_sequential_meal_plan(request, llm_configuration=_build_llm_config(analysis_api_key=""))
    assert len(response.days) == 1
    assert response.days[0].day_date == "2026-12-19"
    assert response.end_date == "2026-12-19"


def test_weekly_plan_returns_seven_consecutive_dates_with_distinct_meals(
    monkeypatch: pytest.MonkeyPatch,
):
    _clear_nutrition_llm_environment(monkeypatch)
    request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(
            duration="weekly",
            start_date="2026-12-19",
            retrieved_recipes=_build_weekly_recipe_fixture(),
            user_profile={"allow_ai_processing": False},
        )
    )
    response = generate_sequential_meal_plan(request, llm_configuration=_build_llm_config(analysis_api_key=""))
    assert len(response.days) == 7
    expected_dates = ["2026-12-19", "2026-12-20", "2026-12-21", "2026-12-22", "2026-12-23", "2026-12-24", "2026-12-25"]
    assert [day.day_date for day in response.days] == expected_dates
    assert response.end_date == "2026-12-25"

    day_one_ids = [meal.recipe_id for meal in response.days[0].meals]
    day_two_ids = [meal.recipe_id for meal in response.days[1].meals]
    assert day_one_ids != day_two_ids


# ---------------------------------------------------------------------------
# Hidden allergen golden evals
# ---------------------------------------------------------------------------

def _hidden_allergen_step_contents(forbidden_recipe_id: str, meal_type: str) -> list[str]:
    """Canned step contents whose step 3 picks a forbidden recipe."""
    return [
        json.dumps(
            {
                "strategy_summary": "Strategy.",
                "daily_calorie_target": 2000,
                "macronutrient_targets": {"protein": 110, "carbs": 225, "fats": 67},
                "meal_calorie_shares": {meal_type: 1.0},
                "nutritionist_guidance": "Safe.",
            }
        ),
        json.dumps(
            {
                "days": [
                    {
                        "day_date": "2026-12-19",
                        "slots": [
                            {"slot_index": 0, "meal_type": meal_type, "scheduled_time": "2026-12-19T08:00:00+02:00", "target_calories": 500, "candidate_recipe_ids": [forbidden_recipe_id]}
                        ],
                    }
                ]
            }
        ),
        json.dumps(
            {
                "days": [
                    {
                        "day_date": "2026-12-19",
                        "meals": [
                            {"slot_index": 0, "meal_type": meal_type, "recipe_id": forbidden_recipe_id, "servings": 1.0, "alternatives": []}
                        ],
                    }
                ]
            }
        ),
        json.dumps({"nutrition_summary": "Summarized."}),
        json.dumps({"refinement_notes": "Refined."}),
    ]


def test_hidden_peanut_allergen_is_blocked_and_replaced(monkeypatch: pytest.MonkeyPatch):
    record: dict[str, Any] = {"calls": [], "nutrition_calls": []}
    _install_mocked_planner_llm(monkeypatch, _hidden_allergen_step_contents("rec-peanut", "lunch"), record)
    _install_mocked_nutrition_function_calling(monkeypatch, record)

    request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(
            retrieved_recipes=_build_allergen_recipe_fixture(),
            user_preferences={"allergies": ["peanuts"], "meal_structure": ["lunch"], "meals_per_day": 1},
        )
    )
    response = generate_sequential_meal_plan(request, llm_configuration=_build_llm_config())

    assert response.guardrail_replacements >= 1
    for day in response.days:
        for meal in day.meals:
            assert "peanut" not in meal.title.lower()
            for ingredient in meal.ingredients:
                assert "peanut" not in ingredient.name.lower()
            for alternative in meal.alternatives:
                assert "peanut" not in alternative.title.lower()


def test_hidden_milk_dairy_allergen_is_blocked_and_replaced(monkeypatch: pytest.MonkeyPatch):
    record: dict[str, Any] = {"calls": [], "nutrition_calls": []}
    _install_mocked_planner_llm(monkeypatch, _hidden_allergen_step_contents("rec-butter", "dinner"), record)
    _install_mocked_nutrition_function_calling(monkeypatch, record)

    request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(
            retrieved_recipes=_build_allergen_recipe_fixture(),
            user_preferences={"allergies": ["milk-dairy"], "meal_structure": ["dinner"], "meals_per_day": 1},
        )
    )
    response = generate_sequential_meal_plan(request, llm_configuration=_build_llm_config())

    assert response.guardrail_replacements >= 1
    for day in response.days:
        for meal in day.meals:
            assert "butter" not in meal.title.lower()
            for ingredient in meal.ingredients:
                assert "butter" not in ingredient.name.lower()


def test_all_twelve_canonical_allergy_keyword_maps_are_covered():
    assert set(CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS.keys()) == {
        "peanuts",
        "tree-nuts",
        "milk-dairy",
        "eggs",
        "wheat-gluten",
        "soy",
        "fish",
        "shellfish",
        "sesame",
        "mustard",
        "sulfites",
        "celery",
    }
    for allergy_slug, keywords in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS.items():
        assert keywords, f"{allergy_slug} must map to a non-empty keyword list"
    assert "butter" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["milk-dairy"]
    assert "cheese" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["milk-dairy"]
    assert "peanut" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["peanuts"]
    assert "groundnut" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["peanuts"]
    assert "satay" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["peanuts"]
    assert "pasta" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["wheat-gluten"]
    assert "bread" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["wheat-gluten"]
    assert "mayonnaise" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["eggs"]
    assert "meringue" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["eggs"]
    assert "tamari" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["soy"]
    assert "tofu" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["soy"]
    assert "tahini" in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["sesame"]


def test_word_boundary_matching_avoids_butternut_false_positive():
    dairy_terms = CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS["milk-dairy"]
    assert (
        recipe_contains_forbidden_allergen(
            recipe_title="Butter Chicken",
            ingredient_names=[],
            allergen_tags=[],
            forbidden_terms=dairy_terms,
        )
        == "butter"
    )
    assert (
        recipe_contains_forbidden_allergen(
            recipe_title="Butternut Squash Soup",
            ingredient_names=[],
            allergen_tags=[],
            forbidden_terms=dairy_terms,
        )
        is None
    )


# ---------------------------------------------------------------------------
# PII scrubbing golden eval
# ---------------------------------------------------------------------------

def test_pii_is_scrubbed_from_every_outbound_prompt(monkeypatch: pytest.MonkeyPatch):
    record: dict[str, Any] = {"calls": [], "nutrition_calls": []}
    _install_mocked_planner_llm(monkeypatch, _default_step_contents(), record)
    _install_mocked_nutrition_function_calling(monkeypatch, record)

    request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(
            user_profile={"medical_conditions": "Patient John Smith john@example.com phone (415) 555-2671"}
        )
    )
    generate_sequential_meal_plan(request, llm_configuration=_build_llm_config())

    all_prompt_text = "\n".join(
        message["content"]
        for call in record["calls"]
        for message in call["messages"]
    )
    assert "john@example.com" not in all_prompt_text
    assert "415-555-2671" not in all_prompt_text
    assert "[REDACTED_EMAIL]" in all_prompt_text


# ---------------------------------------------------------------------------
# 8% refinement golden eval
# ---------------------------------------------------------------------------

def test_refinement_scales_servings_when_day_deviates_beyond_eight_percent(
    monkeypatch: pytest.MonkeyPatch,
):
    _clear_nutrition_llm_environment(monkeypatch)
    from nutrition.function_calling_runner import (
        run_nutrition_function_calling as real_run,
    )

    call_counts = {"count": 0}

    def spy_run_nutrition(request: Any, config: Any = None):
        call_counts["count"] += 1
        return real_run(request, config=config)

    monkeypatch.setattr(planner_module, "run_nutrition_function_calling", spy_run_nutrition)

    request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(
            user_profile={"allow_ai_processing": False},
        )
    )
    response = generate_sequential_meal_plan(
        request, llm_configuration=_build_llm_config(analysis_api_key="")
    )

    day = response.days[0]
    # Initial ~1500 kcal vs 2000 target (-25%) triggers refinement.
    assert day.was_refined is True
    for meal in day.meals:
        assert planner_module.MINIMUM_SERVINGS <= meal.servings <= planner_module.MAXIMUM_SERVINGS
        assert meal.servings * 4 == pytest.approx(round(meal.servings * 4))
        assert meal.servings == pytest.approx(1.25)
    # Deviation moved closer to 0 and within 8%.
    assert abs(day.calorie_deviation_pct) < 8.0
    # Nutrition was re-invoked for the adjusted servings (3 initial + 3 refined).
    assert call_counts["count"] == 6


# ---------------------------------------------------------------------------
# Single-meal regeneration
# ---------------------------------------------------------------------------

def test_regenerate_excludes_excluded_recipe_ids_and_returns_valid_slot(
    monkeypatch: pytest.MonkeyPatch,
):
    _clear_nutrition_llm_environment(monkeypatch)
    request = RegenerateMealRequest.model_validate(
        _build_regenerate_payload(
            meal_type="breakfast",
            excluded_recipe_ids=["rec-b1"],
            target_calories=600,
        )
    )
    slot = regenerate_single_meal_in_plan(
        request, llm_configuration=_build_llm_config(analysis_api_key="")
    )
    assert slot.recipe_id != "rec-b1"
    assert slot.recipe_id == "rec-b2"
    assert slot.nutrition.calories > 0
    assert planner_module.MINIMUM_SERVINGS <= slot.servings <= planner_module.MAXIMUM_SERVINGS
    assert slot.slot_index == 0
    assert slot.meal_type == "breakfast"


def test_regenerate_endpoint_returns_camel_case_slot(monkeypatch: pytest.MonkeyPatch):
    _clear_nutrition_llm_environment(monkeypatch)
    response = client.post(
        "/api/v1/nutrition/meal-plans/regenerate-meal",
        json=_build_regenerate_payload(
            meal_type="breakfast",
            excluded_recipe_ids=["rec-b1"],
            target_calories=600,
        ),
    )
    assert response.status_code == 200
    body = response.json()
    assert body["recipeId"] != "rec-b1"
    assert "nutrition" in body
    assert "calories" in body["nutrition"]
    assert body["nutrition"]["calories"] > 0
    assert "alternatives" in body


# ---------------------------------------------------------------------------
# Offline / opt-out fallback
# ---------------------------------------------------------------------------

def test_offline_opt_out_makes_zero_outbound_calls_and_returns_five_steps(
    monkeypatch: pytest.MonkeyPatch,
):
    _clear_nutrition_llm_environment(monkeypatch)
    outbound_attempts = {"count": 0}

    class ExplodingHTTPClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            outbound_attempts["count"] += 1
            raise AssertionError("No outbound HTTP call may occur in offline mode")

    monkeypatch.setattr(llm_client_module.httpx, "Client", ExplodingHTTPClient)

    def explode_chat_completion(*args: Any, **kwargs: Any):
        raise AssertionError("LLM must not be invoked in offline mode")

    monkeypatch.setattr(planner_module, "call_openai_compatible_chat_completion", explode_chat_completion)

    request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(user_profile={"allow_ai_processing": False})
    )
    response = generate_sequential_meal_plan(
        request, llm_configuration=_build_llm_config(analysis_api_key="")
    )

    assert outbound_attempts["count"] == 0
    assert response.fallback_used is True
    assert response.fallback_reason is not None
    assert len(response.pipeline_steps) == 5
    assert all(step.fallback_used for step in response.pipeline_steps)
    assert len(response.days) == 1
    assert len(response.days[0].meals) == 3
    assert response.days[0].meals[0].nutrition.calories > 0


def test_generate_endpoint_offline_returns_complete_camel_case_plan(
    monkeypatch: pytest.MonkeyPatch,
):
    _clear_nutrition_llm_environment(monkeypatch)
    outbound_attempts = {"count": 0}

    class ExplodingHTTPClient:
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            outbound_attempts["count"] += 1
            raise AssertionError("No outbound HTTP call may occur in offline mode")

    monkeypatch.setattr(llm_client_module.httpx, "Client", ExplodingHTTPClient)

    response = client.post(
        "/api/v1/nutrition/meal-plans/generate",
        json=_build_generate_payload(user_profile={"allow_ai_processing": False}),
    )
    assert response.status_code == 200
    body = response.json()
    assert outbound_attempts["count"] == 0
    assert body["fallbackUsed"] is True
    assert len(body["pipelineSteps"]) == 5
    assert len(body["days"]) == 1


def test_unknown_recipe_and_alternative_ids_are_replaced_with_real_recipes(
    monkeypatch: pytest.MonkeyPatch,
):
    """Step 3 hallucinated recipe/alternative IDs must never survive materialization."""
    recipes = _build_weekly_recipe_fixture() + [
        _make_recipe("rec-b3", "Avocado Toast", "breakfast", "ing-grain", "whole grain", 450),
        _make_recipe("rec-l3", "Herbed Protein Plate", "lunch", "ing-protein", "lean protein", 450),
        _make_recipe("rec-d3", "Lemon Vegetable Bowl", "dinner", "ing-veggie", "steamed vegetable", 450),
    ]
    known_recipe_ids = {recipe["id"] for recipe in recipes}
    step_contents = [
        json.dumps(
            {
                "strategy_summary": "Strategy.",
                "daily_calorie_target": 2000,
                "macronutrient_targets": {"protein": 110, "carbs": 225, "fats": 67},
                "meal_calorie_shares": {"breakfast": 0.3, "lunch": 0.4, "dinner": 0.3},
                "nutritionist_guidance": "Safe.",
            }
        ),
        json.dumps(
            {
                "days": [
                    {
                        "day_date": "2026-12-19",
                        "slots": [
                            {
                                "slot_index": 0,
                                "meal_type": "breakfast",
                                "scheduled_time": "2026-12-19T08:00:00+02:00",
                                "target_calories": 600,
                                "candidate_recipe_ids": [],
                            },
                            {
                                "slot_index": 1,
                                "meal_type": "lunch",
                                "scheduled_time": "2026-12-19T12:30:00+02:00",
                                "target_calories": 800,
                                "candidate_recipe_ids": [],
                            },
                            {
                                "slot_index": 2,
                                "meal_type": "dinner",
                                "scheduled_time": "2026-12-19T19:00:00+02:00",
                                "target_calories": 600,
                                "candidate_recipe_ids": [],
                            },
                        ],
                    }
                ]
            }
        ),
        json.dumps(
            {
                "days": [
                    {
                        "day_date": "2026-12-19",
                        "meals": [
                            {
                                "slot_index": 0,
                                "meal_type": "breakfast",
                                "recipe_id": "rec-9999",
                                "servings": 1.0,
                                "alternatives": [{"recipe_id": "rec-8888", "servings": 1.0}],
                            },
                            {
                                "slot_index": 1,
                                "meal_type": "lunch",
                                "recipe_id": "rec-9999",
                                "servings": 1.0,
                                "alternatives": [{"recipe_id": "rec-8888", "servings": 1.0}],
                            },
                            {
                                "slot_index": 2,
                                "meal_type": "dinner",
                                "recipe_id": "rec-9999",
                                "servings": 1.0,
                                "alternatives": [{"recipe_id": "rec-8888", "servings": 1.0}],
                            },
                        ],
                    }
                ]
            }
        ),
        json.dumps({"nutrition_summary": "Summarized."}),
        json.dumps({"refinement_notes": "Refined."}),
    ]
    record: dict[str, Any] = {"calls": [], "nutrition_calls": []}
    _install_mocked_planner_llm(monkeypatch, step_contents, record)
    _install_mocked_nutrition_function_calling(monkeypatch, record)

    request = GenerateMealPlanRequest.model_validate(
        _build_generate_payload(retrieved_recipes=recipes)
    )
    response = generate_sequential_meal_plan(request, llm_configuration=_build_llm_config())

    assert response.guardrail_replacements >= 3
    serialized_plan = response.model_dump_json()
    assert "rec-9999" not in serialized_plan
    assert "rec-8888" not in serialized_plan
    for day in response.days:
        assert day.daily_totals.calories > 0
        assert day.daily_totals.carbs > 0
        assert day.daily_totals.protein > 0
        assert day.daily_totals.fats > 0
        for meal in day.meals:
            assert meal.recipe_id in known_recipe_ids
            assert meal.title.strip()
            assert meal.nutrition.calories > 0
            assert meal.nutrition.carbs > 0
            assert meal.nutrition.protein > 0
            assert meal.nutrition.fats > 0
            assert len(meal.alternatives) == 2
            for alternative in meal.alternatives:
                assert alternative.recipe_id in known_recipe_ids
                assert alternative.recipe_id != meal.recipe_id
                assert alternative.title.strip()
                assert alternative.img.strip()
                assert alternative.nutrition.calories > 0
                assert alternative.nutrition.carbs > 0
                assert alternative.nutrition.protein > 0
                assert alternative.nutrition.fats > 0


def test_step3_recipe_grounding_prompt_receives_scrubbed_preference_history():
    prompt = planner_module.build_recipe_grounding_user_prompt(
        structure={"days": []},
        retrieved_recipes=[
            {
                "id": "rec-1",
                "title": "Lemon Herb Salmon",
                "meal": "dinner",
                "dietary_tags": ["high-protein"],
                "allergens": ["fish"],
            }
        ],
        preference_history_summary="Recent user preferences: rated 'Lemon Herb Salmon' 5/5; swapped 'Oatmeal' with 'Greek Yogurt'.",
    )
    assert "User preference history (scrubbed):" in prompt
    assert "rated 'Lemon Herb Salmon' 5/5" in prompt
    assert "swapped 'Oatmeal' with 'Greek Yogurt'" in prompt
