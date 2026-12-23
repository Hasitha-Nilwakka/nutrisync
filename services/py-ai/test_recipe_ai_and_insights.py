"""Deterministic mocked tests for Slice 2C Recipe AI + Nutritional Analysis Insights.

Covers every acceptance criterion in docs/specs/part2/02c-recipe-ai-and-insights.md:
recipe generation (canonical fields, variations, static-first RAG prompt, authoritative
tool math, hidden allergen guardrail/replacement, fail-closed ValueError, theme PII
scrubbing, zero-HTTP offline fallback), ingredient substitution (pantry preference,
allergen filtering, exact delta via run_nutrition_function_calling, unknown/blank target
400, offline fallback), and nutrition insights (exact Pandas/NumPy math, color thresholds,
streaks & >500 kcal concern, Q3 micronutrient coverage, AI narrative with all 5
categories + allergen filtering, zero-HTTP offline fallback). All HTTP is mocked.
"""

import json
import threading
from typing import Any

import nutrition.function_calling_runner as function_calling_runner_module
import nutrition.nutrition_analyzer as analyzer_module
import nutrition.recipe_ai as recipe_ai_module
import pytest
from fastapi.testclient import TestClient
from main import app
from nutrition.allergen_guardrails import collect_allergen_forbidden_terms
from nutrition.llm_client import LLMChatCompletionResult, LLMClientError
from nutrition.llm_config import (
    DualModelNutritionLLMConfiguration,
    NutritionLLMModelSlot,
)
from nutrition.nutrition_analyzer import (
    analyze_nutritional_intake_and_generate_insights,
)
from nutrition.recipe_ai import (
    generate_custom_recipe_with_rag,
    substitute_recipe_ingredient_with_ai,
)
from nutrition.tools import NutritionToolError
from pipeline.layer3_llama_validator import find_matching_forbidden_term
from schemas.nutrition_schemas import (
    AnalyzeNutritionInsightsRequest,
    FunctionCallingErrorCode,
    GenerateRecipeRequest,
    LLMCallUsage,
    SubstituteIngredientRequest,
)

client = TestClient(app)

EXTERNAL_API_URL = "https://api.deepseek.com/chat/completions"
SECRET_API_KEY = "sk-test-slice2c-key-never-logged"


def _clear_nutrition_llm_environment(monkeypatch: pytest.MonkeyPatch) -> None:
    """Clear all Part 2 LLM env vars so tests are deterministic offline."""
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


def _build_slot(
    slot_name: str,
    model: str,
    api_key: str = SECRET_API_KEY,
    temperature: float = 0.0,
    top_p: float = 1.0,
) -> NutritionLLMModelSlot:
    """Construct a model slot for tests."""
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


def _build_config(
    recipe_ready: bool = True,
    analysis_ready: bool = False,
) -> DualModelNutritionLLMConfiguration:
    """Dual-model config with configurable ready slots; recipes keep analysis deterministic."""
    return DualModelNutritionLLMConfiguration(
        shared_api_url=EXTERNAL_API_URL,
        shared_api_key=SECRET_API_KEY,
        timeout_seconds=5.0,
        recipe_slot=_build_slot(
            "recipe",
            "deepseek-v4-pro",
            api_key=SECRET_API_KEY if recipe_ready else "",
            temperature=1.0,
            top_p=0.95,
        ),
        analysis_slot=_build_slot(
            "analysis",
            "deepseek-flash",
            api_key=SECRET_API_KEY if analysis_ready else "",
            temperature=0.3,
            top_p=0.9,
        ),
        fallback_slot=None,
    )


def _catalog() -> list[dict[str, Any]]:
    """Deterministic per-100 reference ingredient catalog."""
    return [
        {
            "id": "ing-chicken",
            "label": "chicken breast",
            "unit": "gram",
            "quantity": 100,
            "allergens": [],
            "nutrition": {"calories": 165, "carbs": 0, "protein": 31, "fats": 3.6},
            "micronutrients": {},
        },
        {
            "id": "ing-rice",
            "label": "brown rice",
            "unit": "gram",
            "quantity": 100,
            "allergens": [],
            "nutrition": {"calories": 110, "carbs": 23, "protein": 2.6, "fats": 0.9},
            "micronutrients": {},
        },
        {
            "id": "ing-tofu",
            "label": "firm tofu",
            "unit": "gram",
            "quantity": 100,
            "allergens": ["soy"],
            "nutrition": {"calories": 144, "carbs": 3, "protein": 15, "fats": 8},
            "micronutrients": {},
        },
        {
            "id": "ing-peanut",
            "label": "peanut butter",
            "unit": "gram",
            "quantity": 100,
            "allergens": ["peanuts"],
            "nutrition": {"calories": 588, "carbs": 20, "protein": 25, "fats": 50},
            "micronutrients": {},
        },
        {
            "id": "ing-almond",
            "label": "almond milk",
            "unit": "milliliter",
            "quantity": 100,
            "allergens": ["tree-nuts"],
            "nutrition": {"calories": 24, "carbs": 3, "protein": 1, "fats": 1},
            "micronutrients": {},
        },
    ]


def _retrieved_recipe(
    recipe_id: str,
    title: str,
    meal: str = "lunch",
    ingredient_id: str = "ing-chicken",
    ingredient_name: str = "chicken breast",
) -> dict[str, Any]:
    """Build a retrieved recipe dict."""
    return {
        "id": recipe_id,
        "title": title,
        "cuisine": "Mediterranean",
        "meal": meal,
        "servings": 1.0,
        "time": 20,
        "difficulty_level": "easy",
        "summary": f"Summary for {title}.",
        "dietary_tags": ["high-protein"],
        "allergens": [],
        "source": "my-rag-database",
        "img": "/img/safe.svg",
        "ingredients": [
            {"id": ingredient_id, "name": ingredient_name, "quantity": 200, "unit": "gram"}
        ],
        "preparation": [
            {"step": "1", "description": "Cook gently.", "ingredients": [ingredient_name]}
        ],
        "relevance_score": 0.9,
    }


def _build_recipe_request(
    allow_ai_processing: bool = True,
    allergies: list[str] | None = None,
    retrieved_recipes: list[dict[str, Any]] | None = None,
    variation_count: int = 2,
    theme_prompt: str = "Cozy high-protein lunch for jane.doe@example.com call 555-123-4567",
) -> GenerateRecipeRequest:
    """Build a valid GenerateRecipeRequest for tests."""
    return GenerateRecipeRequest.model_validate(
        {
            "anonymous_id": "anon-recipe-1",
            "user_profile": {
                "bmi": 23.5,
                "age": 30,
                "gender": "female",
                "activity_level": "moderately_active",
                "primary_goal": "lose_weight",
                "medical_conditions": "",
                "allow_ai_processing": allow_ai_processing,
            },
            "user_preferences": {
                "timezone": "UTC",
                "dietary_preferences": ["omnivore"],
                "allergies": allergies or [],
                "disliked_ingredients": [],
                "cuisine_preferences": ["Mediterranean"],
                "calorie_target": 2000,
                "macronutrient_targets": {"protein": 120, "carbs": 220, "fats": 65},
                "meals_per_day": 3,
                "snacks_per_day": 1,
                "meal_structure": ["breakfast", "lunch", "dinner"],
                "preferred_meal_times": {},
            },
            "meal": "lunch",
            "cuisine": "Mediterranean",
            "max_time_minutes": 30,
            "theme_prompt": theme_prompt,
            "variation_count": variation_count,
            "retrieved_recipes": retrieved_recipes or [_retrieved_recipe("rec-safe", "Safe Chicken Bowl")],
            "ingredient_catalog": _catalog(),
            "allow_ai_processing": True,
        }
    )


def _llm_recipe_payload(title_prefix: str = "AI Herb Bowl") -> dict[str, Any]:
    """Build a primary + 2 variation LLM recipe JSON payload."""
    def _recipe(title: str, summary: str) -> dict[str, Any]:
        return {
            "title": title,
            "cuisine": "Mediterranean",
            "meal": "lunch",
            "servings": 2,
            "ingredients": [
                {"id": "ing-chicken", "name": "chicken breast", "quantity": 200, "unit": "gram"}
            ],
            "summary": summary,
            "time": 25,
            "difficulty_level": "easy",
            "dietary_tags": ["high-protein"],
            "allergens": [],
            "source": "ai-generated",
            "img": "",
            "preparation": [
                {"step": "1", "description": "Grill and serve.", "ingredients": ["chicken breast"]}
            ],
        }

    return {
        "recipe": _recipe(title_prefix, "Primary custom recipe."),
        "variations": [
            _recipe(f"{title_prefix} Variation A", "Variation A."),
            _recipe(f"{title_prefix} Variation B", "Variation B."),
        ],
    }


def _completion(content_payload: dict[str, Any], model: str = "deepseek-v4-pro") -> LLMChatCompletionResult:
    """Wrap JSON payload in an LLM completion result."""
    return LLMChatCompletionResult(
        content=json.dumps(content_payload),
        model=model,
        usage=LLMCallUsage(
            prompt_tokens=100,
            completion_tokens=50,
            prompt_cache_hit_tokens=80,
            prompt_cache_miss_tokens=20,
        ),
    )


def _force_deterministic_nutrition_fallback(monkeypatch: pytest.MonkeyPatch) -> None:
    """Force the function-calling runner into deterministic direct-tool execution."""
    def raise_connectivity_error(*args: Any, **kwargs: Any) -> None:
        raise LLMClientError(
            error_code=FunctionCallingErrorCode.CONNECTIVITY_ERROR,
            user_facing_message="Mocked connectivity failure for deterministic nutrition.",
            attempts=1,
        )

    monkeypatch.setattr(
        function_calling_runner_module,
        "call_openai_compatible_chat_completion",
        raise_connectivity_error,
    )


# ---------------------------------------------------------------------------
# Recipe generation
# ---------------------------------------------------------------------------

def test_generate_recipe_canonical_fields_variations_and_tool_math(monkeypatch):
    captured: list[dict[str, Any]] = []

    def fake_call(slot, messages, **kwargs):
        captured.append({"slot": slot, "messages": messages, "kwargs": kwargs})
        return _completion(_llm_recipe_payload())

    monkeypatch.setattr(
        recipe_ai_module, "call_openai_compatible_chat_completion", fake_call
    )
    request = _build_recipe_request(variation_count=2)
    response = generate_custom_recipe_with_rag(request, config=_build_config())

    assert response.fallback_used is False
    assert response.model_used == "deepseek-v4-pro"
    assert response.usage.prompt_cache_hit_tokens == 80
    assert len(response.variations) == 2

    primary = response.recipe
    assert primary.title == "AI Herb Bowl"
    assert primary.source == "ai-generated"
    assert primary.cuisine == "Mediterranean"
    assert primary.meal == "lunch"
    assert primary.servings == 2.0
    assert primary.time == 25
    assert primary.difficulty_level == "easy"
    assert primary.dietary_tags == ["high-protein"]
    assert primary.allergens == []
    assert primary.summary == "Primary custom recipe."
    assert primary.img == ""
    assert len(primary.ingredients) == 1
    assert primary.ingredients[0].id == "ing-chicken"
    assert primary.ingredients[0].name == "chicken breast"
    assert primary.ingredients[0].quantity == 200.0
    assert primary.ingredients[0].unit == "gram"
    assert primary.preparation[0].step == "1"
    assert primary.preparation[0].description == "Grill and serve."
    # Authoritative tool math: 200g chicken / 2 servings = 165 kcal, 31g protein per serving.
    assert primary.nutrition.calories == 165.0
    assert primary.nutrition.protein == 31.0
    # All variations also carry authoritative nutrition.
    for variation in response.variations:
        assert variation.nutrition.calories == 165.0
        assert variation.source == "ai-generated"


def test_generate_recipe_with_liquid_ingredient_labeled_in_gram_still_has_nonzero_nutrition(monkeypatch):
    liquid_payload = {
        "recipe": {
            "title": "Almond Milk Bowl",
            "cuisine": "Mediterranean",
            "meal": "lunch",
            "servings": 2,
            "ingredients": [
                {
                    "id": "ing-almond-milk-ai",
                    "name": "almond milk",
                    "quantity": 200,
                    "unit": "gram",
                }
            ],
            "summary": "Uses almond milk despite LLM unit mismatch.",
            "time": 10,
            "difficulty_level": "easy",
            "dietary_tags": [],
            "allergens": ["tree-nuts"],
            "source": "ai-generated",
            "img": "",
            "preparation": [],
        },
        "variations": [],
    }
    monkeypatch.setattr(
        recipe_ai_module,
        "call_openai_compatible_chat_completion",
        lambda slot, messages, **kwargs: _completion(liquid_payload),
    )
    request = _build_recipe_request(variation_count=0)
    response = generate_custom_recipe_with_rag(request, config=_build_config())

    nutrition = response.recipe.nutrition
    assert nutrition.calories == 24.0
    assert nutrition.protein == 1.0
    assert nutrition.carbs == 3.0
    assert nutrition.fats == 1.0
    assert nutrition.calories > 0
    assert nutrition.protein > 0
    assert nutrition.carbs > 0
    assert nutrition.fats > 0


def test_generate_recipe_static_first_rag_prompt_and_pii_scrubbing(monkeypatch):
    captured: list[dict[str, Any]] = []

    def fake_call(slot, messages, **kwargs):
        captured.append({"slot": slot, "messages": messages})
        return _completion(_llm_recipe_payload())

    monkeypatch.setattr(
        recipe_ai_module, "call_openai_compatible_chat_completion", fake_call
    )
    request = _build_recipe_request(variation_count=1)
    generate_custom_recipe_with_rag(request, config=_build_config())

    assert len(captured) == 1
    slot = captured[0]["slot"]
    messages = captured[0]["messages"]
    assert slot.temperature == 1.0
    assert slot.top_p == 0.95
    assert messages[0]["role"] == "system"
    assert messages[0]["content"] == recipe_ai_module.STATIC_RECIPE_GENERATION_SYSTEM_PROMPT

    user_content = messages[1]["content"]
    assert "retrieved_recipes" in user_content
    assert "Safe Chicken Bowl" in user_content
    assert "[REDACTED_EMAIL]" in user_content
    assert "jane.doe@example.com" not in user_content
    assert "555-123-4567" not in user_content
    assert "[REDACTED_PHONE]" in user_content
    # theme_prompt must be last in the dynamic user message.
    assert user_content.rstrip().endswith("[REDACTED_PHONE]")


def test_generate_recipe_blocks_hidden_allergen_and_replaces_with_safe_retrieved(monkeypatch):
    allergen_payload = {
        "recipe": {
            "title": "Peanut Crunch Bowl",
            "cuisine": "Thai",
            "meal": "lunch",
            "servings": 1,
            "ingredients": [
                {"id": "ing-peanut", "name": "peanut butter", "quantity": 50, "unit": "gram"}
            ],
            "summary": "Contains hidden peanut.",
            "time": 15,
            "difficulty_level": "easy",
            "dietary_tags": [],
            "allergens": [],
            "source": "ai-generated",
            "img": "",
            "preparation": [],
        },
        "variations": [],
    }
    monkeypatch.setattr(
        recipe_ai_module,
        "call_openai_compatible_chat_completion",
        lambda slot, messages, **kwargs: _completion(allergen_payload),
    )
    request = _build_recipe_request(
        allergies=["peanuts"], variation_count=0
    )
    response = generate_custom_recipe_with_rag(request, config=_build_config())

    assert response.guardrail_replacements == 1
    assert response.recipe.title == "Safe Chicken Bowl"
    serialized = json.dumps(response.model_dump(mode="json")).lower()
    assert "peanut" not in serialized


def test_generate_recipe_fail_closed_when_all_candidates_have_stated_allergy():
    request = _build_recipe_request(
        allow_ai_processing=False,
        allergies=["peanuts"],
        variation_count=0,
        retrieved_recipes=[
            _retrieved_recipe(
                "rec-unsafe", "Peanut Chicken", ingredient_id="ing-peanut", ingredient_name="peanut butter"
            )
        ],
    )
    with pytest.raises(ValueError, match="allergen-safe"):
        generate_custom_recipe_with_rag(request, config=_build_config(recipe_ready=False))


def test_generate_recipe_offline_fallback_makes_zero_http_calls(monkeypatch):
    def forbidden_call(*args, **kwargs):
        raise AssertionError("Offline fallback must make zero HTTP calls")

    monkeypatch.setattr(
        recipe_ai_module, "call_openai_compatible_chat_completion", forbidden_call
    )
    request = _build_recipe_request(allow_ai_processing=False, variation_count=2)
    response = generate_custom_recipe_with_rag(
        request, config=_build_config(recipe_ready=False)
    )
    assert response.fallback_used is True
    assert response.model_used == recipe_ai_module.DETERMINISTIC_RECIPE_GENERATOR_MODEL_NAME
    assert response.fallback_reason
    assert response.recipe.source == "ai-generated"
    assert len(response.variations) == 2
    # Retrieved safe recipe: 200g chicken, 1 serving => 330 kcal per serving.
    assert response.recipe.nutrition.calories == 330.0


# ---------------------------------------------------------------------------
# Ingredient substitution
# ---------------------------------------------------------------------------

def _build_substitute_request(
    target_ingredient_name: str = "chicken breast",
    allow_ai_processing: bool = True,
    allergies: list[str] | None = None,
    available_ingredients: list[str] | None = None,
    catalog: list[dict[str, Any]] | None = None,
) -> SubstituteIngredientRequest:
    """Build a valid SubstituteIngredientRequest for tests."""
    return SubstituteIngredientRequest.model_validate(
        {
            "recipe_title": "Test Bowl",
            "servings": 1,
            "ingredients": [
                {"id": "ing-chicken", "name": "chicken breast", "quantity": 100, "unit": "gram"},
                {"id": "ing-rice", "name": "brown rice", "quantity": 100, "unit": "gram"},
            ],
            "target_ingredient_name": target_ingredient_name,
            "available_ingredients": available_ingredients,
            "allergies": allergies or [],
            "dietary_preferences": ["omnivore"],
            "disliked_ingredients": [],
            "ingredient_catalog": catalog if catalog is not None else _catalog(),
            "allow_ai_processing": allow_ai_processing,
        }
    )


def test_substitute_prefers_available_ingredients_and_recalculates_exact_delta(monkeypatch):
    llm_payload = {
        "substitutes": [
            {
                "name": "firm tofu",
                "quantity": 100,
                "unit": "gram",
                "reason": "Plant-based protein.",
            },
            {
                "name": "brown rice",
                "quantity": 100,
                "unit": "gram",
                "reason": "You already have this available.",
            },
        ]
    }
    monkeypatch.setattr(
        recipe_ai_module,
        "call_openai_compatible_chat_completion",
        lambda slot, messages, **kwargs: _completion(llm_payload, model="deepseek-v4-pro"),
    )

    nutrition_calls: list[Any] = []
    original_function_calling = recipe_ai_module.run_nutrition_function_calling

    def counting_run_nutrition_function_calling(request, config=None):
        nutrition_calls.append(request)
        return original_function_calling(request, config=config)

    monkeypatch.setattr(
        recipe_ai_module,
        "run_nutrition_function_calling",
        counting_run_nutrition_function_calling,
    )
    _force_deterministic_nutrition_fallback(monkeypatch)
    request = _build_substitute_request(
        allergies=["peanuts"], available_ingredients=["brown rice"]
    )
    response = substitute_recipe_ingredient_with_ai(
        request, config=_build_config(analysis_ready=True)
    )

    assert response.fallback_used is False
    assert response.target_ingredient == "chicken breast"
    assert response.original_nutrition.calories == 275.0
    assert response.original_nutrition.protein == 33.6
    assert len(response.substitutes) == 2
    # Available ingredient sorted first.
    first = response.substitutes[0]
    assert first.name == "brown rice"
    assert first.uses_available_ingredient is True
    second = response.substitutes[1]
    assert second.name == "firm tofu"
    assert second.uses_available_ingredient is False
    # Exact authoritative math via run_nutrition_function_calling.
    assert len(nutrition_calls) == 3
    assert first.updated_nutrition.calories == 220.0
    assert first.updated_nutrition.carbs == 46.0
    assert first.updated_nutrition.protein == 5.2
    assert first.updated_nutrition.fats == 1.8
    assert first.nutrition_delta.calories == -55.0
    assert first.nutrition_delta.carbs == 23.0
    assert first.nutrition_delta.protein == -28.4
    assert first.nutrition_delta.fats == -2.7


def test_substitute_filters_stated_allergy_and_never_returns_unsafe(monkeypatch):
    llm_payload = {
        "substitutes": [
            {"name": "peanut butter", "quantity": 100, "unit": "gram", "reason": "Tasty."},
            {"name": "firm tofu", "quantity": 100, "unit": "gram", "reason": "Safe protein."},
        ]
    }
    monkeypatch.setattr(
        recipe_ai_module,
        "call_openai_compatible_chat_completion",
        lambda slot, messages, **kwargs: _completion(llm_payload),
    )
    _force_deterministic_nutrition_fallback(monkeypatch)
    request = _build_substitute_request(allergies=["peanuts"])
    response = substitute_recipe_ingredient_with_ai(
        request, config=_build_config(analysis_ready=True)
    )

    assert [item.name for item in response.substitutes] == ["firm tofu"]
    serialized = json.dumps(response.model_dump(mode="json")).lower()
    assert "peanut" not in serialized
    assert response.substitutes[0].updated_nutrition.calories == 254.0
    assert response.substitutes[0].nutrition_delta.calories == -21.0
    assert response.substitutes[0].nutrition_delta.protein == -16.0


def test_substitute_fail_closed_when_no_safe_substitute_exists(monkeypatch):
    unsafe_catalog = [
        {**_catalog()[0]},
        {**_catalog()[3]},
    ]
    monkeypatch.setattr(
        recipe_ai_module,
        "call_openai_compatible_chat_completion",
        lambda slot, messages, **kwargs: _completion(
            {
                "substitutes": [
                    {"name": "peanut butter", "quantity": 100, "unit": "gram", "reason": "Unsafe."}
                ]
            }
        ),
    )
    request = _build_substitute_request(
        allergies=["peanuts"], catalog=unsafe_catalog
    )
    with pytest.raises(ValueError, match="No safe substitute"):
        substitute_recipe_ingredient_with_ai(
            request, config=_build_config(analysis_ready=True)
        )


def test_substitute_rejects_unknown_and_blank_target_ingredient():
    unknown_request = _build_substitute_request(target_ingredient_name="unicorn dust")
    with pytest.raises(ValueError, match="was not found"):
        substitute_recipe_ingredient_with_ai(unknown_request, config=_build_config(False))

    blank_request = _build_substitute_request(target_ingredient_name="   ")
    with pytest.raises(ValueError, match="must not be blank"):
        substitute_recipe_ingredient_with_ai(blank_request, config=_build_config(False))


def test_substitute_recalculates_three_substitutes_concurrently_with_valid_deltas(monkeypatch):
    llm_payload = {
        "substitutes": [
            {"name": "firm tofu", "quantity": 100, "unit": "gram", "reason": "Plant protein."},
            {"name": "brown rice", "quantity": 100, "unit": "gram", "reason": "Available pantry item."},
            {"name": "peanut butter", "quantity": 100, "unit": "gram", "reason": "Rich fats."},
        ]
    }
    monkeypatch.setattr(
        recipe_ai_module,
        "call_openai_compatible_chat_completion",
        lambda slot, messages, **kwargs: _completion(llm_payload),
    )
    _force_deterministic_nutrition_fallback(monkeypatch)

    original_compute = recipe_ai_module.compute_authoritative_nutrition_for_ingredient_dicts
    concurrency_barrier = threading.Barrier(4, timeout=5)
    invocation_count_lock = threading.Lock()
    invocation_count = 0

    def synchronized_compute(*args, **kwargs):
        nonlocal invocation_count
        with invocation_count_lock:
            invocation_count += 1
        concurrency_barrier.wait()
        return original_compute(*args, **kwargs)

    monkeypatch.setattr(
        recipe_ai_module,
        "compute_authoritative_nutrition_for_ingredient_dicts",
        synchronized_compute,
    )
    request = _build_substitute_request(available_ingredients=["brown rice"])
    response = substitute_recipe_ingredient_with_ai(
        request, config=_build_config(analysis_ready=True)
    )

    assert invocation_count == 4
    assert response.original_nutrition.calories == 275.0
    assert len(response.substitutes) == 3
    assert response.substitutes[0].name == "brown rice"
    substitutes_by_name = {item.name: item for item in response.substitutes}
    assert substitutes_by_name["brown rice"].updated_nutrition.calories == 220.0
    assert substitutes_by_name["brown rice"].nutrition_delta.calories == -55.0
    assert substitutes_by_name["brown rice"].nutrition_delta.carbs == 23.0
    assert substitutes_by_name["brown rice"].nutrition_delta.protein == -28.4
    assert substitutes_by_name["brown rice"].nutrition_delta.fats == -2.7
    assert substitutes_by_name["firm tofu"].updated_nutrition.calories == 254.0
    assert substitutes_by_name["firm tofu"].nutrition_delta.calories == -21.0
    assert substitutes_by_name["peanut butter"].updated_nutrition.calories == 698.0
    assert substitutes_by_name["peanut butter"].nutrition_delta.calories == 423.0


def test_substitute_nutrition_tool_error_falls_back_gracefully(monkeypatch):
    llm_payload = {
        "substitutes": [
            {"name": "firm tofu", "quantity": 100, "unit": "gram", "reason": "Plant protein."},
        ]
    }
    monkeypatch.setattr(
        recipe_ai_module,
        "call_openai_compatible_chat_completion",
        lambda slot, messages, **kwargs: _completion(llm_payload),
    )

    def compute_raising_nutrition_tool_error(
        ingredients,
        servings,
        ingredient_catalog,
        allow_llm_orchestration,
        llm_configuration,
        suppress_tool_errors,
    ):
        if not suppress_tool_errors:
            raise NutritionToolError(
                error_code=FunctionCallingErrorCode.PARSING_ERROR,
                message="Mocked calculate_nutrition tool failure.",
            )
        return {
            "per_serving": {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
            "micronutrients": {},
            "allergens": [],
        }

    monkeypatch.setattr(
        recipe_ai_module,
        "compute_authoritative_nutrition_for_ingredient_dicts",
        compute_raising_nutrition_tool_error,
    )
    request = _build_substitute_request()
    response = substitute_recipe_ingredient_with_ai(
        request, config=_build_config(analysis_ready=True)
    )

    assert len(response.substitutes) == 1
    assert response.substitutes[0].name == "firm tofu"
    assert response.substitutes[0].updated_nutrition.calories == 0.0
    assert response.substitutes[0].nutrition_delta.calories == 0.0


def test_substitute_offline_fallback_makes_zero_http_calls(monkeypatch):
    def forbidden_call(*args, **kwargs):
        raise AssertionError("Offline fallback must make zero HTTP calls")

    monkeypatch.setattr(
        recipe_ai_module, "call_openai_compatible_chat_completion", forbidden_call
    )
    request = _build_substitute_request(
        allow_ai_processing=False, available_ingredients=["firm tofu"]
    )
    response = substitute_recipe_ingredient_with_ai(
        request, config=_build_config(analysis_ready=False)
    )
    assert response.fallback_used is True
    assert response.model_used == recipe_ai_module.DETERMINISTIC_INGREDIENT_SUBSTITUTER_MODEL_NAME
    assert 1 <= len(response.substitutes) <= 3
    substitute = response.substitutes[0]
    assert substitute.name == "firm tofu"
    assert substitute.uses_available_ingredient is True
    assert substitute.updated_nutrition.calories == 254.0
    assert substitute.nutrition_delta.calories == -21.0


# ---------------------------------------------------------------------------
# Nutritional analysis & insights
# ---------------------------------------------------------------------------

def _build_insights_request(
    daily_logs: list[dict[str, Any]],
    calorie_target: float = 2000,
    allergies: list[str] | None = None,
    allow_ai_processing: bool = True,
) -> AnalyzeNutritionInsightsRequest:
    """Build a valid AnalyzeNutritionInsightsRequest for tests."""
    return AnalyzeNutritionInsightsRequest.model_validate(
        {
            "anonymous_id": "anon-insights-1",
            "primary_goal": "lose_weight",
            "calorie_target": calorie_target,
            "macronutrient_targets": {"protein": 120, "carbs": 220, "fats": 65},
            "allergies": allergies or [],
            "dietary_preferences": ["omnivore"],
            "medical_conditions": "",
            "daily_logs": daily_logs,
            "allow_ai_processing": allow_ai_processing,
        }
    )


def test_insights_exact_pandas_numpy_math_and_color_thresholds():
    daily_logs = [
        {"date": "2026-12-01", "calories": 2000, "protein": 120, "carbs": 220, "fats": 65},
        {"date": "2026-12-02", "calories": 1800, "protein": 120, "carbs": 220, "fats": 65},
        {"date": "2026-12-03", "calories": 1700, "protein": 120, "carbs": 220, "fats": 65},
        {"date": "2026-12-04", "calories": 1500, "protein": 120, "carbs": 220, "fats": 65},
        {"date": "2026-12-05", "calories": 1400, "protein": 120, "carbs": 220, "fats": 65},
    ]
    request = _build_insights_request(daily_logs, allow_ai_processing=False)
    response = analyze_nutritional_intake_and_generate_insights(
        request, config=_build_config(False, False)
    )

    assert response.period_days == 5
    assert response.average_calories == 1680.0
    assert response.average_deficit_or_surplus == -320.0
    assert response.average_protein == 120.0
    assert response.average_carbs == 220.0
    assert response.average_fats == 65.0
    assert response.macro_target_percentages == {
        "protein": 100.0,
        "carbs": 100.0,
        "fats": 100.0,
    }
    assert response.overall_status_color == "yellow"
    assert [entry.deficit_or_surplus for entry in response.daily_breakdown] == [
        0.0,
        -200.0,
        -300.0,
        -500.0,
        -600.0,
    ]
    assert [entry.status_color for entry in response.daily_breakdown] == [
        "green",
        "green",
        "yellow",
        "red",
        "red",
    ]


def test_insights_red_status_for_deficit_below_minus_750_and_20pct_boundary():
    # 4200 vs 5000 target = -16% but deficit < -750 kcal => red.
    severe_request = _build_insights_request(
        [{"date": "2026-12-01", "calories": 4200, "protein": 120, "carbs": 220, "fats": 65}],
        calorie_target=5000,
        allow_ai_processing=False,
    )
    severe_response = analyze_nutritional_intake_and_generate_insights(
        severe_request, config=_build_config(False, False)
    )
    assert severe_response.daily_breakdown[0].deficit_or_surplus == -800.0
    assert severe_response.daily_breakdown[0].status_color == "red"

    # Exactly 20% => yellow (red only when > 20%).
    boundary_request = _build_insights_request(
        [{"date": "2026-12-01", "calories": 1600, "protein": 120, "carbs": 220, "fats": 65}],
        allow_ai_processing=False,
    )
    boundary_response = analyze_nutritional_intake_and_generate_insights(
        boundary_request, config=_build_config(False, False)
    )
    assert boundary_response.daily_breakdown[0].status_color == "yellow"


def test_insights_deficit_streak_and_large_deficit_concern():
    daily_logs = [
        {"date": "2026-12-01", "calories": 1200, "protein": 100, "carbs": 180, "fats": 55},
        {"date": "2026-12-02", "calories": 1800, "protein": 100, "carbs": 180, "fats": 55},
        {"date": "2026-12-03", "calories": 1850, "protein": 100, "carbs": 180, "fats": 55},
        {"date": "2026-12-04", "calories": 1900, "protein": 100, "carbs": 180, "fats": 55},
    ]
    request = _build_insights_request(daily_logs, allow_ai_processing=False)
    response = analyze_nutritional_intake_and_generate_insights(
        request, config=_build_config(False, False)
    )
    concerns_text = " ".join(response.highlights_summary.concerns)
    assert "4-day consecutive calorie deficit streak" in concerns_text
    assert "greater than 500 kcal" in concerns_text
    assert "1 day(s)" in concerns_text
    assert response.highlights_summary.achievements
    assert response.highlights_summary.macro_balance_analysis


def test_insights_q3_micronutrient_coverage_deficiencies_and_excess():
    micronutrients = {
        "vitamin_d_mcg": 30.0,
        "vitamin_b12_mcg": 2.4,
        "vitamin_c_mg": 90.0,
        "iron_mg": 7.0,
        "calcium_mg": 1000.0,
        "magnesium_mg": 400.0,
        "potassium_mg": 3400.0,
        "sodium_mg": 2300.0,
        "fiber_g": 28.0,
    }
    daily_logs = [
        {
            "date": "2026-12-01",
            "calories": 2000,
            "protein": 120,
            "carbs": 220,
            "fats": 65,
            "micronutrients": micronutrients,
        },
        {
            "date": "2026-12-02",
            "calories": 2000,
            "protein": 120,
            "carbs": 220,
            "fats": 65,
            "micronutrients": micronutrients,
        },
    ]
    request = _build_insights_request(daily_logs, allow_ai_processing=False)
    response = analyze_nutritional_intake_and_generate_insights(
        request, config=_build_config(False, False)
    )
    coverage = response.micronutrient_coverage
    assert coverage is not None
    assert coverage.deficiencies == ["iron_mg"]
    assert coverage.excess == ["vitamin_d_mcg"]
    # 8 nutrients at min(100, pct) + iron at 50 => mean 94.44.
    assert coverage.percentage == 94.44


def test_insights_ai_narrative_has_all_5_categories_and_filters_allergens(monkeypatch):
    captured: list[dict[str, Any]] = []

    def fake_call(slot, messages, **kwargs):
        captured.append({"slot": slot, "messages": messages})
        return _completion(
            {
                "highlightsSummary": {
                    "achievements": ["You logged every day."],
                    "concerns": ["Protein slightly low."],
                    "macroBalanceAnalysis": "Balanced calories with steady fats.",
                },
                "improvementSuggestions": {
                    "foodRecommendations": [
                        "Spread peanut butter on toast",
                        "Include oats and berries",
                    ],
                    "mealTimingAdjustments": ["Eat lunch at a consistent time."],
                    "portionSizeModifications": ["Keep dinner portions consistent."],
                    "alternativeIngredients": [
                        "Try almond milk in smoothies",
                        "Use peanut protein bars",
                    ],
                    "weeklyPlanOptimizations": ["Plan weekly meals in advance."],
                },
            },
            model="deepseek-flash",
        )

    monkeypatch.setattr(
        analyzer_module, "call_openai_compatible_chat_completion", fake_call
    )
    request = _build_insights_request(
        [
            {"date": "2026-12-01", "calories": 1900, "protein": 100, "carbs": 200, "fats": 60},
            {"date": "2026-12-02", "calories": 1950, "protein": 105, "carbs": 205, "fats": 62},
        ],
        allergies=["peanuts"],
    )
    response = analyze_nutritional_intake_and_generate_insights(
        request, config=_build_config(False, True)
    )

    assert response.fallback_used is False
    assert response.model_used == "deepseek-flash"
    assert len(captured) == 1
    slot = captured[0]["slot"]
    messages = captured[0]["messages"]
    assert slot.temperature == 0.3
    assert slot.top_p == 0.9
    assert messages[0]["role"] == "system"
    assert messages[0]["content"] == analyzer_module.STATIC_NUTRITION_INSIGHTS_SYSTEM_PROMPT

    suggestions = response.improvement_suggestions
    assert suggestions.food_recommendations == ["Include oats and berries"]
    assert suggestions.alternative_ingredients == ["Try almond milk in smoothies"]
    assert suggestions.meal_timing_adjustments == ["Eat lunch at a consistent time."]
    assert suggestions.portion_size_modifications == ["Keep dinner portions consistent."]
    assert suggestions.weekly_plan_optimizations == ["Plan weekly meals in advance."]
    serialized_suggestions = json.dumps(suggestions.model_dump(mode="json")).lower()
    assert "peanut" not in serialized_suggestions
    assert response.highlights_summary.achievements == ["You logged every day."]
    assert response.highlights_summary.concerns == ["Protein slightly low."]
    assert response.highlights_summary.macro_balance_analysis == (
        "Balanced calories with steady fats."
    )


def test_insights_offline_fallback_zero_http_and_allergen_safe_categories(monkeypatch):
    def forbidden_call(*args, **kwargs):
        raise AssertionError("Offline fallback must make zero HTTP calls")

    monkeypatch.setattr(
        analyzer_module, "call_openai_compatible_chat_completion", forbidden_call
    )
    request = _build_insights_request(
        [
            {"date": "2026-12-01", "calories": 1200, "protein": 60, "carbs": 150, "fats": 40},
            {"date": "2026-12-02", "calories": 1300, "protein": 65, "carbs": 155, "fats": 42},
        ],
        allergies=["peanuts"],
        allow_ai_processing=False,
    )
    response = analyze_nutritional_intake_and_generate_insights(
        request, config=_build_config(False, False)
    )
    assert response.fallback_used is True
    assert response.model_used == analyzer_module.DETERMINISTIC_NUTRITION_ANALYZER_MODEL_NAME
    assert response.fallback_reason

    suggestions = response.improvement_suggestions
    category_lists = {
        "food_recommendations": suggestions.food_recommendations,
        "meal_timing_adjustments": suggestions.meal_timing_adjustments,
        "portion_size_modifications": suggestions.portion_size_modifications,
        "alternative_ingredients": suggestions.alternative_ingredients,
        "weekly_plan_optimizations": suggestions.weekly_plan_optimizations,
    }
    forbidden_terms = collect_allergen_forbidden_terms(["peanuts"])
    for category_name, items in category_lists.items():
        assert items, f"{category_name} must be populated"
        for suggestion in items:
            assert find_matching_forbidden_term(suggestion, forbidden_terms) is None
    assert response.highlights_summary.achievements
    assert response.highlights_summary.concerns
    assert "500 kcal" in " ".join(response.highlights_summary.concerns)
    assert response.highlights_summary.macro_balance_analysis


# ---------------------------------------------------------------------------
# FastAPI endpoint integration (HTTP mocked / offline)
# ---------------------------------------------------------------------------

def test_endpoints_offline_generate_insights_and_400_error_mapping(monkeypatch):
    _clear_nutrition_llm_environment(monkeypatch)

    recipe_payload = _build_recipe_request(
        allow_ai_processing=False, variation_count=1
    ).model_dump()
    generate_response = client.post(
        "/api/v1/nutrition/recipes/generate", json=recipe_payload
    )
    assert generate_response.status_code == 200
    generated_body = generate_response.json()
    assert generated_body["fallbackUsed"] is True
    assert generated_body["recipe"]["difficultyLevel"] == "easy"
    assert generated_body["recipe"]["dietaryTags"] == ["high-protein"]
    assert len(generated_body["variations"]) == 1

    insights_payload = _build_insights_request(
        [
            {"date": "2026-12-01", "calories": 1900, "protein": 110, "carbs": 210, "fats": 60},
            {"date": "2026-12-02", "calories": 1850, "protein": 108, "carbs": 205, "fats": 58},
        ],
        allow_ai_processing=False,
    ).model_dump()
    insights_response = client.post(
        "/api/v1/nutrition/analysis/insights", json=insights_payload
    )
    assert insights_response.status_code == 200
    insights_body = insights_response.json()
    assert insights_body["periodDays"] == 2
    assert insights_body["averageCalories"] == 1875.0
    assert insights_body["averageDeficitOrSurplus"] == -125.0
    assert insights_body["dailyBreakdown"][0]["deficitOrSurplus"] == -100.0
    assert insights_body["dailyBreakdown"][0]["statusColor"] == "green"
    assert insights_body["highlightsSummary"]["macroBalanceAnalysis"]
    suggestions_body = insights_body["improvementSuggestions"]
    assert suggestions_body["foodRecommendations"]
    assert suggestions_body["mealTimingAdjustments"]
    assert suggestions_body["portionSizeModifications"]
    assert suggestions_body["alternativeIngredients"]
    assert suggestions_body["weeklyPlanOptimizations"]
    assert insights_body["fallbackUsed"] is True

    unknown_substitute_payload = _build_substitute_request(
        target_ingredient_name="unicorn dust", allow_ai_processing=False
    ).model_dump()
    unknown_response = client.post(
        "/api/v1/nutrition/recipes/substitute", json=unknown_substitute_payload
    )
    assert unknown_response.status_code == 400
    assert "error" in unknown_response.json()

    blank_substitute_payload = _build_substitute_request(
        target_ingredient_name="   ", allow_ai_processing=False
    ).model_dump()
    blank_response = client.post(
        "/api/v1/nutrition/recipes/substitute", json=blank_substitute_payload
    )
    assert blank_response.status_code == 400
    assert "error" in blank_response.json()

    unsafe_generate_payload = _build_recipe_request(
        allow_ai_processing=False,
        allergies=["peanuts"],
        variation_count=0,
        retrieved_recipes=[
            _retrieved_recipe(
                "rec-unsafe",
                "Peanut Chicken",
                ingredient_id="ing-peanut",
                ingredient_name="peanut butter",
            )
        ],
    ).model_dump()
    unsafe_response = client.post(
        "/api/v1/nutrition/recipes/generate", json=unsafe_generate_payload
    )
    assert unsafe_response.status_code == 400
    assert "error" in unsafe_response.json()


def test_substitute_endpoint_offline_success(monkeypatch):
    _clear_nutrition_llm_environment(monkeypatch)
    payload = _build_substitute_request(
        allow_ai_processing=False, available_ingredients=["firm tofu"]
    ).model_dump()
    response = client.post("/api/v1/nutrition/recipes/substitute", json=payload)
    assert response.status_code == 200
    body = response.json()
    assert body["targetIngredient"] == "chicken breast"
    assert body["originalNutrition"]["calories"] == 275.0
    assert body["fallbackUsed"] is True
    assert body["substitutes"][0]["name"] == "firm tofu"
    assert body["substitutes"][0]["usesAvailableIngredient"] is True
    assert body["substitutes"][0]["nutritionDelta"]["calories"] == -21.0
