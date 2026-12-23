"""Deterministic unit tests for custom allergy and dietary preference slug handling.

Covers accepting and normalizing custom terms ("tomato", "low-fodmap") across all four
Part 2 request families, canonical/Part 1 alias mapping, invalid-term rejection, and
custom-allergen singular/plural blocking through Layer 3 guardrail primitives. No live
LLM, database, or network access.
"""

from collections.abc import Callable
from typing import Any

import pytest
from nutrition.allergen_guardrails import (
    collect_allergen_forbidden_terms,
    recipe_contains_forbidden_allergen,
    scrub_meal_plan_free_text_fields,
)
from pipeline.layer3_llama_validator import find_matching_forbidden_term
from pydantic import ValidationError
from schemas.nutrition_schemas import (
    AnalyzeNutritionInsightsRequest,
    AnonymizedNutritionDefaultsRequest,
    GenerateMealPlanRequest,
    GenerateRecipeRequest,
    MealPlanUserPreferences,
    SubstituteIngredientRequest,
    normalize_and_validate_allergy_slug,
    normalize_and_validate_dietary_preference_slug,
)

# ---------------------------------------------------------------------------
# Minimal request builders (no PII, no network)
# ---------------------------------------------------------------------------

def _build_user_profile() -> dict[str, Any]:
    """Build a minimal valid MealPlanUserProfile dict."""
    return {
        "bmi": 23.5,
        "age": 30,
        "gender": "female",
        "activity_level": "moderately_active",
        "primary_goal": "lose_weight",
        "medical_conditions": "",
        "allow_ai_processing": True,
    }


def _build_user_preferences(
    dietary_preferences: list[str],
    allergies: list[str],
) -> dict[str, Any]:
    """Build a minimal valid MealPlanUserPreferences dict with custom slugs."""
    return {
        "timezone": "UTC",
        "dietary_preferences": dietary_preferences,
        "allergies": allergies,
        "disliked_ingredients": [],
        "cuisine_preferences": ["Mediterranean"],
        "calorie_target": 2000,
        "macronutrient_targets": {"protein": 120, "carbs": 220, "fats": 65},
        "meals_per_day": 3,
        "snacks_per_day": 1,
        "meal_structure": ["breakfast", "lunch", "dinner"],
        "preferred_meal_times": {},
    }


def _build_recipe_request(
    dietary_preferences: list[str],
    allergies: list[str],
) -> GenerateRecipeRequest:
    """Build a minimal valid GenerateRecipeRequest with custom slugs."""
    return GenerateRecipeRequest.model_validate(
        {
            "anonymous_id": "anon-recipe-custom",
            "user_profile": _build_user_profile(),
            "user_preferences": _build_user_preferences(dietary_preferences, allergies),
            "meal": "lunch",
            "variation_count": 0,
            "retrieved_recipes": [{"id": "rec-safe", "title": "Safe Bowl"}],
            "ingredient_catalog": [],
            "allow_ai_processing": True,
        }
    )


def _build_substitute_request(
    dietary_preferences: list[str],
    allergies: list[str],
) -> SubstituteIngredientRequest:
    """Build a minimal valid SubstituteIngredientRequest with custom slugs."""
    return SubstituteIngredientRequest.model_validate(
        {
            "recipe_title": "Test Bowl",
            "servings": 1,
            "ingredients": [
                {"id": "ing-1", "name": "chicken breast", "quantity": 100, "unit": "gram"}
            ],
            "target_ingredient_name": "chicken breast",
            "allergies": allergies,
            "dietary_preferences": dietary_preferences,
            "disliked_ingredients": [],
            "ingredient_catalog": [],
            "allow_ai_processing": True,
        }
    )


def _build_insights_request(
    dietary_preferences: list[str],
    allergies: list[str],
) -> AnalyzeNutritionInsightsRequest:
    """Build a minimal valid AnalyzeNutritionInsightsRequest with custom slugs."""
    return AnalyzeNutritionInsightsRequest.model_validate(
        {
            "anonymous_id": "anon-insights-custom",
            "primary_goal": "lose_weight",
            "calorie_target": 2000,
            "macronutrient_targets": {"protein": 120, "carbs": 220, "fats": 65},
            "allergies": allergies,
            "dietary_preferences": dietary_preferences,
            "medical_conditions": "",
            "daily_logs": [
                {
                    "date": "2026-12-01",
                    "calories": 1800,
                    "protein": 100,
                    "carbs": 200,
                    "fats": 60,
                }
            ],
            "allow_ai_processing": True,
        }
    )


def _build_meal_plan_request(
    dietary_preferences: list[str],
    allergies: list[str],
) -> GenerateMealPlanRequest:
    """Build a minimal valid GenerateMealPlanRequest with custom slugs."""
    return GenerateMealPlanRequest.model_validate(
        {
            "anonymous_id": "anon-mealplan-custom",
            "user_profile": _build_user_profile(),
            "user_preferences": _build_user_preferences(dietary_preferences, allergies),
            "duration": "daily",
            "start_date": "2026-12-19",
            "retrieved_recipes": [{"id": "rec-safe", "title": "Safe Bowl"}],
            "ingredient_catalog": [],
            "preference_history_summary": "",
        }
    )


# ---------------------------------------------------------------------------
# Custom term acceptance + normalization across all four request families
# ---------------------------------------------------------------------------

@pytest.mark.parametrize(
    "request_builder",
    [
        _build_recipe_request,
        _build_substitute_request,
        _build_insights_request,
        _build_meal_plan_request,
    ],
)
def test_custom_allergy_and_preference_terms_are_accepted_and_normalized_across_families(
    request_builder: Callable[[list[str], list[str]], Any],
):
    request = request_builder(
        dietary_preferences=["low-fodmap", " Low-Fodmap "],
        allergies=["tomato", " Tomato "],
    )

    if hasattr(request, "user_preferences"):
        preferences = request.user_preferences
    else:
        preferences = request

    assert preferences.dietary_preferences == ["low-fodmap"]
    assert preferences.allergies == ["tomato"]


def test_meal_plan_user_preferences_direct_accepts_custom_slugs_and_deduplicates():
    preferences = MealPlanUserPreferences.model_validate(
        _build_user_preferences(
            dietary_preferences=["low-fodmap", "low-fodmap", "Low-Fodmap"],
            allergies=["tomato", " Tomato ", "tomatoes"],
        )
    )
    assert preferences.dietary_preferences == ["low-fodmap"]
    assert preferences.allergies == ["tomato", "tomatoes"]


def test_anonymized_nutrition_defaults_request_accepts_custom_slugs():
    request = AnonymizedNutritionDefaultsRequest.model_validate(
        {
            "anonymous_id": "sha256-anon-custom",
            "age": 30,
            "gender": "male",
            "height_cm": 178.0,
            "current_weight_kg": 76.0,
            "target_weight_kg": 72.0,
            "activity_level": "moderately_active",
            "primary_goal": "lose_weight",
            "dietary_preferences": ["low-fodmap", " Low-Fodmap "],
            "allergies": ["tomato", " Tomato "],
            "timezone": "UTC",
            "allow_llm_rationale": False,
        }
    )
    assert request.dietary_preferences == ["low-fodmap"]
    assert request.allergies == ["tomato"]


# ---------------------------------------------------------------------------
# Canonical slugs and Part 1 aliases still map
# ---------------------------------------------------------------------------

@pytest.mark.parametrize(
    ("raw_slug", "expected"),
    [
        ("omnivore", "omnivore"),
        ("Keto", "keto"),
        ("low-carb", "low-carb"),
        ("low_carb", "low-carb"),
        (" LOW_FAT ", "low-fat"),
        ("gluten_free", "gluten-free"),
        ("high_protein", "high-protein"),
        ("balanced", "omnivore"),
    ],
)
def test_dietary_preference_canonical_and_alias_slugs_still_map(raw_slug, expected):
    assert normalize_and_validate_dietary_preference_slug(raw_slug) == expected


@pytest.mark.parametrize(
    ("raw_slug", "expected"),
    [
        ("peanuts", "peanuts"),
        ("Peanut", "peanuts"),
        ("peanut_allergy", "peanuts"),
        ("tree_nut", "tree-nuts"),
        ("dairy", "milk-dairy"),
        ("lactose_intolerance", "milk-dairy"),
        ("egg", "eggs"),
        ("gluten", "wheat-gluten"),
        ("sulfite", "sulfites"),
        ("sulphites", "sulfites"),
    ],
)
def test_allergy_canonical_and_alias_slugs_still_map(raw_slug, expected):
    assert normalize_and_validate_allergy_slug(raw_slug) == expected


# ---------------------------------------------------------------------------
# Invalid custom terms rejected
# ---------------------------------------------------------------------------

@pytest.mark.parametrize(
    "raw_slug",
    [
        "",
        "   ",
        "bad@email.com",
        "x" * 65,
        "-leading",
        "foo_bar",
        "café",
        "Tomato!",
    ],
)
def test_invalid_custom_dietary_preference_slugs_are_rejected(raw_slug):
    with pytest.raises(ValueError):
        normalize_and_validate_dietary_preference_slug(raw_slug)


@pytest.mark.parametrize(
    "raw_slug",
    [
        "",
        "   ",
        "bad@email.com",
        "x" * 65,
        "-leading",
        "foo_bar",
        "café",
        "Tomato!",
    ],
)
def test_invalid_custom_allergy_slugs_are_rejected(raw_slug):
    with pytest.raises(ValueError):
        normalize_and_validate_allergy_slug(raw_slug)


def test_invalid_custom_slug_in_list_raises_pydantic_validation_error():
    with pytest.raises(ValidationError):
        MealPlanUserPreferences.model_validate(
            _build_user_preferences(
                dietary_preferences=["bad@email.com"],
                allergies=[],
            )
        )
    with pytest.raises(ValidationError):
        MealPlanUserPreferences.model_validate(
            _build_user_preferences(
                dietary_preferences=[],
                allergies=["foo_bar"],
            )
        )


# ---------------------------------------------------------------------------
# Custom allergen singular/plural blocking in guardrails
# ---------------------------------------------------------------------------

def test_collect_allergen_forbidden_terms_includes_tomato_and_tomatoes():
    singular_terms = collect_allergen_forbidden_terms(["tomato"])
    assert "tomato" in singular_terms
    assert "tomatoes" in singular_terms

    plural_terms = collect_allergen_forbidden_terms(["tomatoes"])
    assert "tomato" in plural_terms
    assert "tomatoes" in plural_terms


def test_collect_allergen_forbidden_terms_generates_y_to_ies_variants():
    terms = collect_allergen_forbidden_terms(["strawberry"])
    assert "strawberry" in terms
    assert "strawberries" in terms


def test_custom_tomato_allergen_blocks_recipe_title_and_ingredients():
    terms = collect_allergen_forbidden_terms(["tomato"])

    assert find_matching_forbidden_term("Contains tomato sauce", terms) == "tomato"
    assert find_matching_forbidden_term("Contains tomatoes", terms) == "tomatoes"
    assert (
        recipe_contains_forbidden_allergen("Tomato Soup", [], [], terms)
        == "tomato"
    )
    assert (
        recipe_contains_forbidden_allergen(
            "Roasted Bowl", ["fresh tomatoes"], [], terms
        )
        == "tomatoes"
    )
    assert (
        recipe_contains_forbidden_allergen(
            "Quinoa Bowl", ["cucumber", "lettuce"], [], terms
        )
        is None
    )


def test_meal_plan_layer1_scrub_includes_tomato_variants_and_keeps_low_fodmap_safe():
    scrubbing = scrub_meal_plan_free_text_fields(
        medical_conditions="",
        disliked_ingredients=[],
        preference_history_summary="",
        allergies=["tomato"],
        dietary_preferences=["low-fodmap"],
    )
    assert "tomato" in scrubbing.forbidden_terms
    assert "tomatoes" in scrubbing.forbidden_terms
    assert "low-fodmap" not in scrubbing.forbidden_terms
    assert "low_fodmap" not in scrubbing.forbidden_terms
