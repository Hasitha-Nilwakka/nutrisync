"""Pydantic v2 request and response contracts for NutriSync Part 2 nutrition endpoints.

Synchronized with Go's services/go-api/nutrition/defaults_client.go and Slice 1A
specification (docs/specs/part2/01a-nutrition-preferences.md). Inbound payloads use
snake_case with zero PII; outbound payloads inherit CamelCaseBaseModel for camelCase JSON.
"""

import math
import re
from collections.abc import Callable
from datetime import date
from enum import Enum
from typing import Any
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from pydantic import BaseModel, Field, field_validator, model_validator

from schemas.analysis_schemas import CamelCaseBaseModel

CANONICAL_DIETARY_PREFERENCES: tuple[str, ...] = (
    "omnivore",
    "vegetarian",
    "vegan",
    "pescatarian",
    "flexitarian",
    "keto",
    "paleo",
    "mediterranean",
    "low-carb",
    "low-fat",
    "high-protein",
    "gluten-free",
    "dairy-free",
    "halal",
    "kosher",
    "whole30",
)

CANONICAL_ALLERGIES_AND_INTOLERANCES: tuple[str, ...] = (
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
)

_PART1_DIETARY_PREFERENCE_ALIASES: dict[str, str] = {
    "balanced": "omnivore",
    "low_carb": "low-carb",
    "low_fat": "low-fat",
    "high_protein": "high-protein",
    "gluten_free": "gluten-free",
    "dairy_free": "dairy-free",
}

_PART1_ALLERGY_ALIASES: dict[str, str] = {
    "peanut": "peanuts",
    "peanut_allergy": "peanuts",
    "peanut-allergy": "peanuts",
    "tree_nuts": "tree-nuts",
    "tree_nut": "tree-nuts",
    "nut_allergy": "tree-nuts",
    "nut-allergy": "tree-nuts",
    "milk_dairy": "milk-dairy",
    "dairy": "milk-dairy",
    "dairy_free": "milk-dairy",
    "lactose": "milk-dairy",
    "lactose_intolerance": "milk-dairy",
    "egg": "eggs",
    "egg_free": "eggs",
    "egg_allergy": "eggs",
    "wheat_gluten": "wheat-gluten",
    "gluten": "wheat-gluten",
    "gluten_free": "wheat-gluten",
    "celiac": "wheat-gluten",
    "soy_free": "soy",
    "soy_allergy": "soy",
    "fish_allergy": "fish",
    "shellfish_allergy": "shellfish",
    "sesame_allergy": "sesame",
    "mustard_allergy": "mustard",
    "sulfite": "sulfites",
    "sulphites": "sulfites",
    "celery_allergy": "celery",
}


def normalize_and_validate_timezone_identifier(raw_timezone: str) -> str:
    """Validate that raw_timezone is a safe, known IANA timezone identifier."""
    cleaned_timezone = (raw_timezone or "").strip()
    if not cleaned_timezone:
        raise ValueError("Timezone must be a non-empty IANA identifier")
    if (
        cleaned_timezone.startswith(("/", "."))
        or ".." in cleaned_timezone
        or "\x00" in cleaned_timezone
    ):
        raise ValueError(f"Invalid IANA timezone identifier: {raw_timezone!r}")
    try:
        ZoneInfo(cleaned_timezone)
    except (ZoneInfoNotFoundError, KeyError, ValueError) as exc:
        raise ValueError(f"Unknown IANA timezone identifier: {cleaned_timezone!r}") from exc
    return cleaned_timezone


CUSTOM_SLUG_PATTERN = re.compile(r"^[a-z0-9][a-z0-9 -]{0,63}$")
CUSTOM_SLUG_MAX_CHARACTERS: int = 64


def normalize_and_validate_slug_against_canonical_or_custom(
    raw_slug: str,
    alias_map: dict[str, str],
    canonical_slugs: tuple[str, ...],
    slug_description: str,
) -> str:
    """Trim/lowercase a slug, map aliases to canonical slugs, then accept valid custom terms.

    Canonical slugs and Part 1 aliases are resolved first so underscore aliases such as
    ``low_carb`` map to ``low-carb`` before the custom regex is consulted. Any remaining
    term must be 1..64 characters after trimming and match ``^[a-z0-9][a-z0-9 -]{0,63}$``
    (lowercase letters, digits, spaces, and hyphens only; no ``@``, PII characters,
    underscores, or leading space/hyphen).
    """
    cleaned_slug = (raw_slug or "").strip().lower()
    if not cleaned_slug:
        raise ValueError(f"{slug_description} must not be blank")
    mapped_slug = alias_map.get(cleaned_slug, cleaned_slug)
    if mapped_slug in canonical_slugs:
        return mapped_slug
    if len(mapped_slug) > CUSTOM_SLUG_MAX_CHARACTERS or not CUSTOM_SLUG_PATTERN.fullmatch(mapped_slug):
        raise ValueError(
            f"Unsupported {slug_description} {raw_slug!r}; must be one of {canonical_slugs} "
            f"or a 1-64 character lowercase custom term matching {CUSTOM_SLUG_PATTERN.pattern}"
        )
    return mapped_slug


def normalize_and_validate_dietary_preference_slug(raw_preference: str) -> str:
    """Normalize a dietary preference slug to a canonical slug or a valid custom term."""
    return normalize_and_validate_slug_against_canonical_or_custom(
        raw_slug=raw_preference,
        alias_map=_PART1_DIETARY_PREFERENCE_ALIASES,
        canonical_slugs=CANONICAL_DIETARY_PREFERENCES,
        slug_description="dietary preference",
    )


def normalize_and_validate_allergy_slug(raw_allergy: str) -> str:
    """Normalize an allergy/intolerance slug to a canonical slug or a valid custom term."""
    return normalize_and_validate_slug_against_canonical_or_custom(
        raw_slug=raw_allergy,
        alias_map=_PART1_ALLERGY_ALIASES,
        canonical_slugs=CANONICAL_ALLERGIES_AND_INTOLERANCES,
        slug_description="allergy/intolerance",
    )


def normalize_and_deduplicate_slug_list(
    raw_slugs: list[str],
    normalize_function: Callable[[str], str],
) -> list[str]:
    """Normalize each slug and deduplicate while preserving first-seen order."""
    normalized_slugs: list[str] = []
    for item in raw_slugs:
        normalized_slug = normalize_function(item)
        if normalized_slug not in normalized_slugs:
            normalized_slugs.append(normalized_slug)
    return normalized_slugs


class AnonymizedNutritionDefaultsRequest(BaseModel):
    """Inbound anonymized biometrics and preference request from Go API (zero PII)."""

    anonymous_id: str = Field(..., min_length=1, max_length=128)
    age: int = Field(..., ge=13, le=120)
    gender: str = Field(..., min_length=1, max_length=32)
    height_cm: float = Field(..., ge=80.0, le=260.0)
    current_weight_kg: float = Field(..., ge=20.0, le=350.0)
    target_weight_kg: float = Field(..., ge=20.0, le=350.0)
    activity_level: str = Field(..., min_length=1, max_length=64)
    primary_goal: str = Field(..., min_length=1, max_length=64)
    dietary_preferences: list[str] = Field(default_factory=list)
    allergies: list[str] = Field(default_factory=list)
    timezone: str = Field(default="UTC", min_length=1, max_length=64)
    allow_llm_rationale: bool = Field(default=True)

    @field_validator("anonymous_id")
    @classmethod
    def validate_anonymous_identifier_has_no_email_pii(cls, raw_identifier: str) -> str:
        """Ensure anonymous_id is non-empty after trimming and is not a raw email address."""
        cleaned_identifier = raw_identifier.strip()
        if not cleaned_identifier:
            raise ValueError("anonymous_id must not be blank")
        if "@" in cleaned_identifier:
            raise ValueError("anonymous_id must be an anonymized token, not an email address")
        return cleaned_identifier

    @field_validator("gender", "activity_level", "primary_goal")
    @classmethod
    def validate_non_blank_text_attribute(cls, raw_value: str) -> str:
        """Trim string attributes and reject whitespace-only values."""
        cleaned_value = raw_value.strip()
        if not cleaned_value:
            raise ValueError("Field must not be blank")
        return cleaned_value

    @field_validator("timezone")
    @classmethod
    def validate_iana_timezone(cls, raw_timezone: str) -> str:
        """Validate IANA timezone string using zoneinfo.ZoneInfo."""
        return normalize_and_validate_timezone_identifier(raw_timezone)

    @field_validator("dietary_preferences")
    @classmethod
    def validate_dietary_preferences_list(cls, raw_preferences: list[str]) -> list[str]:
        """Deduplicate and normalize dietary preferences to canonical slugs or custom terms."""
        return normalize_and_deduplicate_slug_list(
            raw_preferences, normalize_and_validate_dietary_preference_slug
        )

    @field_validator("allergies")
    @classmethod
    def validate_allergies_list(cls, raw_allergies: list[str]) -> list[str]:
        """Deduplicate and normalize allergies to canonical slugs or custom terms."""
        return normalize_and_deduplicate_slug_list(
            raw_allergies, normalize_and_validate_allergy_slug
        )

    @model_validator(mode="after")
    def validate_physiological_body_mass_index_bounds(self) -> "AnonymizedNutritionDefaultsRequest":
        """Verify height and current weight produce a physiologically realistic human BMI [10.0, 80.0]."""
        height_meters = self.height_cm / 100.0
        calculated_bmi = self.current_weight_kg / (height_meters * height_meters)
        if calculated_bmi < 10.0 or calculated_bmi > 80.0:
            raise ValueError(
                f"Calculated BMI {calculated_bmi:.2f} is outside the realistic physiological range [10.0, 80.0]"
            )
        return self


class MacronutrientTargets(CamelCaseBaseModel):
    """Daily macronutrient gram targets serialized in camelCase for Go/Next.js consumption."""

    protein: int = Field(..., ge=20, le=400)
    carbs: int = Field(..., ge=0, le=800)
    fats: int = Field(..., ge=15, le=300)


MAX_EMBEDDING_TEXTS_PER_BATCH: int = 128
MAX_EMBEDDING_TEXT_CHARACTERS: int = 4000


class EmbedTextsRequest(BaseModel):
    """Inbound batch of texts to embed via fastembed (ADR-0004 / Slice 1B).

    Contract: 1 <= len(texts) <= 128; each text is stripped, non-empty, and at most
    4000 characters. Free-text PII is not expected here (Go sends synthesized catalog
    strings), but the batch bounds still protect against unbounded requests.
    """

    texts: list[str] = Field(..., min_length=1, max_length=MAX_EMBEDDING_TEXTS_PER_BATCH)

    @field_validator("texts")
    @classmethod
    def validate_and_strip_embedding_texts(cls, raw_texts: list[str]) -> list[str]:
        """Strip whitespace, reject blank entries, and enforce the per-text character cap."""
        cleaned_texts: list[str] = []
        for raw_text in raw_texts:
            cleaned_text = raw_text.strip()
            if not cleaned_text:
                raise ValueError("Every embedding text must be non-empty after stripping whitespace")
            if len(cleaned_text) > MAX_EMBEDDING_TEXT_CHARACTERS:
                raise ValueError(
                    f"Each embedding text must be at most {MAX_EMBEDDING_TEXT_CHARACTERS} characters"
                )
            cleaned_texts.append(cleaned_text)
        return cleaned_texts


class EmbedTextsResponse(BaseModel):
    """Outbound embedding batch: model identifier, dimensionality, and normalized vectors."""

    model: str
    dimensions: int
    embeddings: list[list[float]]


class NutritionDefaultsResponse(CamelCaseBaseModel):
    """Outbound AI-suggested nutrition defaults serialized in camelCase."""

    calorie_target: int = Field(..., ge=1000, le=6000)
    macronutrient_targets: MacronutrientTargets
    meals_per_day: int = Field(..., ge=1, le=6)
    snacks_per_day: int = Field(..., ge=0, le=4)
    meal_structure: list[str]
    preferred_meal_times: dict[str, str]
    cuisine_preferences: list[str]
    rationale: str
    fallback_used: bool


# ---------------------------------------------------------------------------
# Slice 2A: Function Calling Engine contracts (`calculate_nutrition`)
# ---------------------------------------------------------------------------


class FunctionCallingErrorCode(str, Enum):
    """The 7 canonical function-calling error categories (Slice 2A §2.2)."""

    PARSING_ERROR = "parsing_error"
    MISSING_PARAMETER = "missing_parameter"
    INVALID_VALUE = "invalid_value"
    EXECUTION_ERROR = "execution_error"
    TIMEOUT_ERROR = "timeout_error"
    RATE_LIMIT_ERROR = "rate_limit_error"
    CONNECTIVITY_ERROR = "connectivity_error"


CANONICAL_UNIT_ALIASES: dict[str, str] = {
    "gram": "gram",
    "g": "gram",
    "milliliter": "milliliter",
    "ml": "milliliter",
}


def normalize_and_validate_canonical_nutrition_unit(raw_unit: str) -> str:
    """Normalize gram/milliliter aliases; reject any non-canonical unit such as 'cup'."""
    if not isinstance(raw_unit, str):
        raise ValueError("unit must be a string")  # noqa: TRY004
    cleaned_unit = raw_unit.strip().lower()
    canonical_unit = CANONICAL_UNIT_ALIASES.get(cleaned_unit)
    if canonical_unit is None:
        raise ValueError(
            f"Unsupported unit {raw_unit!r}; must be one of {tuple(CANONICAL_UNIT_ALIASES)}"
        )
    return canonical_unit


def validate_finite_positive_numeric_value(raw_value: Any, field_name: str) -> float:
    """Reject booleans, NaN/inf, and non-positive values for nutritional dimensions."""
    if isinstance(raw_value, bool) or not isinstance(raw_value, (int, float)):
        raise ValueError(f"{field_name} must be a finite number")  # noqa: TRY004
    numeric_value = float(raw_value)
    if not math.isfinite(numeric_value) or numeric_value <= 0:
        raise ValueError(f"{field_name} must be a finite number strictly greater than zero")
    return numeric_value


class NutritionIngredientInput(BaseModel):
    """One ingredient line item supplied in the calculate-nutrition request (snake_case in)."""

    id: str | None = Field(default=None, max_length=128)
    name: str = Field(..., min_length=1, max_length=256)
    quantity: float
    unit: str

    @field_validator("name")
    @classmethod
    def validate_ingredient_name_is_not_blank(cls, raw_name: str) -> str:
        """Trim ingredient name and reject whitespace-only values."""
        cleaned_name = raw_name.strip()
        if not cleaned_name:
            raise ValueError("Ingredient name must not be blank")
        return cleaned_name

    @field_validator("quantity", mode="before")
    @classmethod
    def validate_ingredient_quantity_positive_finite(cls, raw_quantity: Any) -> float:
        """Require a finite positive ingredient quantity."""
        return validate_finite_positive_numeric_value(raw_quantity, "quantity")

    @field_validator("unit")
    @classmethod
    def validate_ingredient_unit_canonical(cls, raw_unit: str) -> str:
        """Normalize unit aliases to canonical 'gram' or 'milliliter'."""
        return normalize_and_validate_canonical_nutrition_unit(raw_unit)


class NutritionValues(BaseModel):
    """Macronutrient and energy values (used inside catalog entries and responses)."""

    calories: float = 0.0
    carbs: float = 0.0
    protein: float = 0.0
    fats: float = 0.0

    @field_validator("calories", "carbs", "protein", "fats", mode="before")
    @classmethod
    def validate_nutrition_value_non_negative_finite(cls, raw_value: Any) -> float:
        """Require finite, non-negative nutrient values."""
        if isinstance(raw_value, bool) or not isinstance(raw_value, (int, float)):
            raise ValueError("Nutrition values must be finite numbers")  # noqa: TRY004
        numeric_value = float(raw_value)
        if not math.isfinite(numeric_value) or numeric_value < 0:
            raise ValueError("Nutrition values must be finite and non-negative")
        return numeric_value


class IngredientCatalogEntry(BaseModel):
    """One stateless ingredient catalog entry passed in the request payload."""

    id: str = Field(..., min_length=1, max_length=128)
    label: str = Field(..., min_length=1, max_length=256)
    unit: str
    quantity: float
    allergens: list[str] = Field(default_factory=list)
    nutrition: NutritionValues
    micronutrients: dict[str, float] = Field(default_factory=dict)

    @field_validator("unit")
    @classmethod
    def validate_catalog_unit_canonical(cls, raw_unit: str) -> str:
        """Normalize catalog unit aliases to canonical 'gram' or 'milliliter'."""
        return normalize_and_validate_canonical_nutrition_unit(raw_unit)

    @field_validator("quantity", mode="before")
    @classmethod
    def validate_catalog_quantity_positive_finite(cls, raw_quantity: Any) -> float:
        """Require a finite positive catalog reference quantity."""
        return validate_finite_positive_numeric_value(raw_quantity, "quantity")

    @field_validator("micronutrients")
    @classmethod
    def validate_micronutrient_values_non_negative_finite(
        cls, raw_micronutrients: dict[str, float]
    ) -> dict[str, float]:
        """Require finite, non-negative micronutrient amounts."""
        validated_micronutrients: dict[str, float] = {}
        for nutrient_name, raw_amount in raw_micronutrients.items():
            if isinstance(raw_amount, bool) or not isinstance(raw_amount, (int, float)):
                raise ValueError(f"Micronutrient {nutrient_name!r} must be a finite number")  # noqa: TRY004
            numeric_amount = float(raw_amount)
            if not math.isfinite(numeric_amount) or numeric_amount < 0:
                raise ValueError(
                    f"Micronutrient {nutrient_name!r} must be finite and non-negative"
                )
            validated_micronutrients[nutrient_name] = numeric_amount
        return validated_micronutrients


class CalculateNutritionRequest(BaseModel):
    """Inbound request for POST /api/v1/nutrition/calculate (snake_case, stateless catalog)."""

    ingredients: list[NutritionIngredientInput] = Field(..., min_length=1, max_length=200)
    servings: float
    ingredient_catalog: list[IngredientCatalogEntry] = Field(default_factory=list, max_length=5000)
    allow_llm_orchestration: bool = Field(default=True)

    @field_validator("servings", mode="before")
    @classmethod
    def validate_servings_positive_finite(cls, raw_servings: Any) -> float:
        """Require a finite positive servings count."""
        return validate_finite_positive_numeric_value(raw_servings, "servings")


class LLMCallUsage(CamelCaseBaseModel):
    """Token usage with DeepSeek prefix-caching hit/miss observability (ADR-0008)."""

    prompt_tokens: int = Field(default=0, ge=0)
    completion_tokens: int = Field(default=0, ge=0)
    prompt_cache_hit_tokens: int = Field(default=0, ge=0)
    prompt_cache_miss_tokens: int = Field(default=0, ge=0)


class FunctionCallingErrorRecord(CamelCaseBaseModel):
    """Sanitized record of one failed attempt during 3-tier function-calling recovery."""

    stage: str
    error_code: FunctionCallingErrorCode
    message: str
    attempts: int = Field(default=1, ge=0)


class CalculateNutritionResponse(CamelCaseBaseModel):
    """Outbound camelCase response for POST /api/v1/nutrition/calculate."""

    servings: float
    per_serving: NutritionValues
    total: NutritionValues
    per_serving_micronutrients: dict[str, float] = Field(default_factory=dict)
    allergens: list[str] = Field(default_factory=list)
    unmatched_ingredients: list[str] = Field(default_factory=list)
    tool_call_count: int = Field(default=1, ge=0)
    fallback_used: bool = False
    fallback_reason: str | None = None
    model_used: str
    usage: LLMCallUsage = Field(default_factory=LLMCallUsage)
    error_history: list[FunctionCallingErrorRecord] = Field(default_factory=list)


# ---------------------------------------------------------------------------
# Slice 2B: 5-Step Sequential Meal Planner contracts (generate + regenerate-meal)
# ---------------------------------------------------------------------------

MEAL_PLAN_DURATION_OPTIONS: tuple[str, ...] = ("daily", "weekly")


def normalize_and_validate_iso_calendar_date(raw_date: str) -> str:
    """Validate that raw_date is a real ISO 8601 calendar date in YYYY-MM-DD form."""
    cleaned_date = (raw_date or "").strip()
    if not cleaned_date:
        raise ValueError("Date must be a non-empty ISO 8601 YYYY-MM-DD value")
    try:
        date.fromisoformat(cleaned_date)
    except ValueError as exc:
        raise ValueError(
            f"Invalid ISO 8601 date {raw_date!r}; expected YYYY-MM-DD"
        ) from exc
    return cleaned_date


class MealPlanUserProfile(BaseModel):
    """Anonymized biometric profile for sequential meal-plan generation (zero PII)."""

    bmi: float = Field(..., ge=10.0, le=80.0)
    age: int = Field(..., ge=13, le=120)
    gender: str = Field(..., min_length=1, max_length=32)
    activity_level: str = Field(..., min_length=1, max_length=64)
    primary_goal: str = Field(..., min_length=1, max_length=64)
    medical_conditions: str = Field(default="", max_length=4000)
    allow_ai_processing: bool = Field(default=True)

    @field_validator("gender", "activity_level", "primary_goal")
    @classmethod
    def validate_non_blank_profile_attribute(cls, raw_value: str) -> str:
        """Trim and reject whitespace-only profile attributes."""
        cleaned_value = raw_value.strip()
        if not cleaned_value:
            raise ValueError("Field must not be blank")
        return cleaned_value


class MealPlanUserPreferences(BaseModel):
    """Dietary, allergy, cuisine, and calorie-structure preferences for meal planning."""

    timezone: str = Field(default="UTC", min_length=1, max_length=64)
    dietary_preferences: list[str] = Field(default_factory=list)
    allergies: list[str] = Field(default_factory=list)
    disliked_ingredients: list[str] = Field(default_factory=list)
    cuisine_preferences: list[str] = Field(default_factory=list)
    calorie_target: int = Field(..., ge=1000, le=6000)
    macronutrient_targets: MacronutrientTargets | None = None
    meals_per_day: int = Field(default=3, ge=1, le=6)
    snacks_per_day: int = Field(default=1, ge=0, le=4)
    meal_structure: list[str] = Field(default_factory=list)
    preferred_meal_times: dict[str, str] = Field(default_factory=dict)

    @field_validator("timezone")
    @classmethod
    def validate_iana_timezone(cls, raw_timezone: str) -> str:
        """Validate the IANA timezone identifier using zoneinfo.ZoneInfo."""
        return normalize_and_validate_timezone_identifier(raw_timezone)

    @field_validator("dietary_preferences")
    @classmethod
    def validate_dietary_preferences_list(cls, raw_preferences: list[str]) -> list[str]:
        """Deduplicate and normalize dietary preferences to canonical slugs or custom terms."""
        return normalize_and_deduplicate_slug_list(
            raw_preferences, normalize_and_validate_dietary_preference_slug
        )

    @field_validator("allergies")
    @classmethod
    def validate_allergies_list(cls, raw_allergies: list[str]) -> list[str]:
        """Deduplicate and normalize allergies to canonical slugs or custom terms."""
        return normalize_and_deduplicate_slug_list(
            raw_allergies, normalize_and_validate_allergy_slug
        )


class RetrievedRecipeIngredient(BaseModel):
    """One ingredient line item inside a RAG-retrieved recipe (units are permissive)."""

    id: str | None = Field(default=None, max_length=128)
    name: str = Field(..., min_length=1, max_length=256)
    quantity: float
    unit: str = Field(..., min_length=1, max_length=32)

    @field_validator("name")
    @classmethod
    def validate_ingredient_name_is_not_blank(cls, raw_name: str) -> str:
        """Trim ingredient name and reject whitespace-only values."""
        cleaned_name = raw_name.strip()
        if not cleaned_name:
            raise ValueError("Ingredient name must not be blank")
        return cleaned_name

    @field_validator("quantity", mode="before")
    @classmethod
    def validate_ingredient_quantity_positive_finite(cls, raw_quantity: Any) -> float:
        """Require a finite positive ingredient quantity."""
        return validate_finite_positive_numeric_value(raw_quantity, "quantity")


class RetrievedRecipePreparationStep(BaseModel):
    """One preparation step within a RAG-retrieved recipe."""

    step: str = Field(..., min_length=1, max_length=256)
    description: str = Field(default="", max_length=2000)
    ingredients: list[str] = Field(default_factory=list)


class RetrievedRecipe(BaseModel):
    """A single RAG-retrieved candidate recipe passed into the meal planner."""

    id: str = Field(..., min_length=1, max_length=128)
    title: str = Field(..., min_length=1, max_length=256)
    cuisine: str = Field(default="", max_length=128)
    meal: str = Field(default="", max_length=64)
    servings: float = Field(default=1.0)
    time: int = Field(default=0, ge=0)
    difficulty_level: str = Field(default="", max_length=64)
    summary: str = Field(default="", max_length=2000)
    dietary_tags: list[str] = Field(default_factory=list)
    allergens: list[str] = Field(default_factory=list)
    source: str = Field(default="", max_length=128)
    img: str = Field(default="", max_length=512)
    ingredients: list[RetrievedRecipeIngredient] = Field(default_factory=list)
    preparation: list[RetrievedRecipePreparationStep] = Field(default_factory=list)
    relevance_score: float = Field(default=0.0)


class GenerateMealPlanRequest(BaseModel):
    """Inbound request for POST /api/v1/nutrition/meal-plans/generate (zero PII)."""

    anonymous_id: str = Field(..., min_length=1, max_length=128)
    user_profile: MealPlanUserProfile
    user_preferences: MealPlanUserPreferences
    duration: str = Field(..., min_length=1, max_length=16)
    start_date: str = Field(..., min_length=1, max_length=32)
    retrieved_recipes: list[RetrievedRecipe] = Field(..., min_length=1)
    ingredient_catalog: list[IngredientCatalogEntry] = Field(default_factory=list)
    preference_history_summary: str = Field(default="", max_length=4000)

    @field_validator("anonymous_id")
    @classmethod
    def validate_anonymous_identifier_has_no_email_pii(cls, raw_identifier: str) -> str:
        """Ensure anonymous_id is non-empty after trimming and is not a raw email address."""
        cleaned_identifier = raw_identifier.strip()
        if not cleaned_identifier:
            raise ValueError("anonymous_id must not be blank")
        if "@" in cleaned_identifier:
            raise ValueError("anonymous_id must be an anonymized token, not an email address")
        return cleaned_identifier

    @field_validator("duration")
    @classmethod
    def validate_duration_is_daily_or_weekly(cls, raw_duration: str) -> str:
        """Restrict duration to the daily/weekly enumeration."""
        cleaned_duration = raw_duration.strip().lower()
        if cleaned_duration not in MEAL_PLAN_DURATION_OPTIONS:
            raise ValueError(
                f"duration must be one of {MEAL_PLAN_DURATION_OPTIONS}, got {raw_duration!r}"
            )
        return cleaned_duration

    @field_validator("start_date")
    @classmethod
    def validate_start_date_is_iso_calendar_date(cls, raw_date: str) -> str:
        """Validate start_date as a real ISO 8601 YYYY-MM-DD date."""
        return normalize_and_validate_iso_calendar_date(raw_date)

    @field_validator("retrieved_recipes")
    @classmethod
    def validate_retrieved_recipes_are_non_empty(
        cls, raw_recipes: list[RetrievedRecipe]
    ) -> list[RetrievedRecipe]:
        """Require at least one retrieved candidate recipe."""
        if len(raw_recipes) < 1:
            raise ValueError("retrieved_recipes must contain at least one recipe")
        return raw_recipes


class RegenerateMealRequest(BaseModel):
    """Inbound request for POST /api/v1/nutrition/meal-plans/regenerate-meal."""

    user_profile: MealPlanUserProfile
    user_preferences: MealPlanUserPreferences
    day_date: str = Field(..., min_length=1, max_length=32)
    slot_index: int = Field(..., ge=0)
    meal_type: str = Field(..., min_length=1, max_length=64)
    scheduled_time: str = Field(default="", max_length=64)
    target_calories: float = Field(..., ge=50, le=6000)
    excluded_recipe_ids: list[str] = Field(default_factory=list)
    retrieved_recipes: list[RetrievedRecipe] = Field(..., min_length=1)
    ingredient_catalog: list[IngredientCatalogEntry] = Field(default_factory=list)

    @field_validator("day_date")
    @classmethod
    def validate_day_date_is_iso_calendar_date(cls, raw_date: str) -> str:
        """Validate day_date as a real ISO 8601 YYYY-MM-DD date."""
        return normalize_and_validate_iso_calendar_date(raw_date)


class GeneratedMealIngredient(CamelCaseBaseModel):
    """Outbound ingredient line item inside a generated meal slot."""

    id: str | None = None
    name: str
    quantity: float
    unit: str


class GeneratedMealPreparationStep(CamelCaseBaseModel):
    """Outbound preparation step inside a generated meal slot."""

    step: str
    description: str = ""
    ingredients: list[str] = Field(default_factory=list)


class GeneratedMealAlternative(CamelCaseBaseModel):
    """Outbound alternative meal suggestion inside a generated meal slot."""

    recipe_id: str
    title: str
    servings: float
    nutrition: NutritionValues
    allergens: list[str] = Field(default_factory=list)
    img: str = ""


class GeneratedMealSlot(CamelCaseBaseModel):
    """Outbound single meal slot with authoritative recalculated nutrition."""

    slot_index: int
    meal_type: str
    scheduled_time: str = ""
    recipe_id: str
    title: str
    cuisine: str = ""
    servings: float = 1.0
    time: int = 0
    difficulty_level: str = ""
    summary: str = ""
    dietary_tags: list[str] = Field(default_factory=list)
    allergens: list[str] = Field(default_factory=list)
    img: str = ""
    ingredients: list[GeneratedMealIngredient] = Field(default_factory=list)
    preparation: list[GeneratedMealPreparationStep] = Field(default_factory=list)
    nutrition: NutritionValues
    micronutrients: dict[str, float] = Field(default_factory=dict)
    alternatives: list[GeneratedMealAlternative] = Field(default_factory=list)


class GeneratedMealDay(CamelCaseBaseModel):
    """Outbound one day of generated meals with daily totals and deviation."""

    day_date: str
    meals: list[GeneratedMealSlot]
    daily_totals: NutritionValues
    calorie_deviation_pct: float = 0.0
    was_refined: bool = False


class PipelineStepTrace(CamelCaseBaseModel):
    """Outbound observability trace for one sequential planner step."""

    step_number: int
    step_name: str
    model_used: str
    temperature: float
    top_p: float
    prompt_cache_hit_tokens: int = Field(default=0, ge=0)
    prompt_cache_miss_tokens: int = Field(default=0, ge=0)
    fallback_used: bool = False
    summary: str = ""


class GenerateMealPlanResponse(CamelCaseBaseModel):
    """Outbound camelCase response for POST /api/v1/nutrition/meal-plans/generate."""

    duration: str
    start_date: str
    end_date: str
    strategy_summary: str
    days: list[GeneratedMealDay]
    pipeline_steps: list[PipelineStepTrace]
    guardrail_replacements: int = Field(default=0, ge=0)
    fallback_used: bool = False
    fallback_reason: str | None = None
    enhanced_metrics: dict[str, Any] | None = None


# ---------------------------------------------------------------------------
# Slice 2C: Recipe AI (generate + substitute) and Nutritional Insights contracts
# ---------------------------------------------------------------------------

RECIPE_MEAL_TYPE_OPTIONS: tuple[str, ...] = ("breakfast", "lunch", "dinner", "snack")


class GeneratedRecipe(CamelCaseBaseModel):
    """Canonical outbound recipe with authoritative per-serving nutrition."""

    title: str
    cuisine: str = ""
    meal: str = ""
    servings: float = Field(default=1.0, gt=0)
    ingredients: list[GeneratedMealIngredient] = Field(default_factory=list)
    summary: str = ""
    time: int = Field(default=0, ge=0)
    difficulty_level: str = ""
    dietary_tags: list[str] = Field(default_factory=list)
    allergens: list[str] = Field(default_factory=list)
    source: str = "ai-generated"
    img: str = ""
    preparation: list[GeneratedMealPreparationStep] = Field(default_factory=list)
    nutrition: NutritionValues = Field(default_factory=NutritionValues)
    micronutrients: dict[str, float] = Field(default_factory=dict)


class GenerateRecipeRequest(BaseModel):
    """Inbound request for POST /api/v1/nutrition/recipes/generate (zero PII)."""

    anonymous_id: str = Field(..., min_length=1, max_length=128)
    user_profile: MealPlanUserProfile
    user_preferences: MealPlanUserPreferences
    meal: str = Field(..., min_length=1, max_length=32)
    cuisine: str | None = Field(default=None, max_length=128)
    max_time_minutes: int | None = Field(default=None, ge=5, le=240)
    theme_prompt: str | None = Field(default=None, max_length=2000)
    variation_count: int = Field(default=1, ge=0, le=3)
    retrieved_recipes: list[RetrievedRecipe] = Field(..., min_length=1)
    ingredient_catalog: list[IngredientCatalogEntry] = Field(default_factory=list)
    allow_ai_processing: bool = Field(default=True)

    @field_validator("anonymous_id")
    @classmethod
    def validate_recipe_anonymous_identifier(cls, raw_identifier: str) -> str:
        """Ensure anonymous_id is non-blank and not an email address."""
        cleaned_identifier = raw_identifier.strip()
        if not cleaned_identifier:
            raise ValueError("anonymous_id must not be blank")
        if "@" in cleaned_identifier:
            raise ValueError("anonymous_id must be an anonymized token, not an email address")
        return cleaned_identifier

    @field_validator("meal")
    @classmethod
    def validate_recipe_meal_type(cls, raw_meal: str) -> str:
        """Restrict meal to breakfast/lunch/dinner/snack."""
        cleaned_meal = raw_meal.strip().lower()
        if cleaned_meal not in RECIPE_MEAL_TYPE_OPTIONS:
            raise ValueError(
                f"meal must be one of {RECIPE_MEAL_TYPE_OPTIONS}, got {raw_meal!r}"
            )
        return cleaned_meal


class GenerateRecipeResponse(CamelCaseBaseModel):
    """Outbound camelCase response for POST /api/v1/nutrition/recipes/generate."""

    recipe: GeneratedRecipe
    variations: list[GeneratedRecipe] = Field(default_factory=list, max_length=3)
    guardrail_replacements: int = Field(default=0, ge=0)
    model_used: str
    usage: LLMCallUsage = Field(default_factory=LLMCallUsage)
    fallback_used: bool = False
    fallback_reason: str | None = None


class NutritionDeltaValues(CamelCaseBaseModel):
    """Signed macronutrient/energy difference between updated and original nutrition."""

    calories: float = 0.0
    carbs: float = 0.0
    protein: float = 0.0
    fats: float = 0.0

    @field_validator("calories", "carbs", "protein", "fats", mode="before")
    @classmethod
    def validate_signed_finite_nutrition_delta(cls, raw_value: Any) -> float:
        """Require finite (possibly negative) numeric delta values."""
        if isinstance(raw_value, bool) or not isinstance(raw_value, (int, float)):
            raise ValueError("Nutrition delta values must be finite numbers")  # noqa: TRY004
        numeric_value = float(raw_value)
        if not math.isfinite(numeric_value):
            raise ValueError("Nutrition delta values must be finite")
        return numeric_value


class SubstituteIngredientRequest(BaseModel):
    """Inbound request for POST /api/v1/nutrition/recipes/substitute."""

    recipe_title: str = Field(..., min_length=1, max_length=256)
    servings: float
    ingredients: list[RetrievedRecipeIngredient] = Field(..., min_length=1)
    target_ingredient_name: str = Field(..., min_length=1, max_length=256)
    available_ingredients: list[str] | None = Field(default=None)
    candidate_ingredients: list[str] | None = Field(default=None)
    allergies: list[str] = Field(default_factory=list)
    dietary_preferences: list[str] = Field(default_factory=list)
    disliked_ingredients: list[str] = Field(default_factory=list)
    ingredient_catalog: list[IngredientCatalogEntry] = Field(default_factory=list)
    allow_ai_processing: bool = Field(default=True)

    @field_validator("servings", mode="before")
    @classmethod
    def validate_substitute_servings_positive_finite(cls, raw_servings: Any) -> float:
        """Require a finite positive servings count."""
        return validate_finite_positive_numeric_value(raw_servings, "servings")

    @field_validator("allergies")
    @classmethod
    def validate_substitute_allergies_list(cls, raw_allergies: list[str]) -> list[str]:
        """Deduplicate and normalize allergies to canonical slugs or custom terms."""
        return normalize_and_deduplicate_slug_list(
            raw_allergies, normalize_and_validate_allergy_slug
        )

    @field_validator("dietary_preferences")
    @classmethod
    def validate_substitute_dietary_preferences_list(
        cls, raw_preferences: list[str]
    ) -> list[str]:
        """Deduplicate and normalize dietary preferences to canonical slugs or custom terms."""
        return normalize_and_deduplicate_slug_list(
            raw_preferences, normalize_and_validate_dietary_preference_slug
        )


class IngredientSubstitute(CamelCaseBaseModel):
    """One safe ingredient substitute with recalculated nutrition and delta."""

    ingredient_id: str | None = None
    name: str
    quantity: float = Field(..., gt=0)
    unit: str
    reason: str = ""
    uses_available_ingredient: bool = False
    updated_nutrition: NutritionValues
    nutrition_delta: NutritionDeltaValues


class SubstituteIngredientResponse(CamelCaseBaseModel):
    """Outbound camelCase response for POST /api/v1/nutrition/recipes/substitute."""

    target_ingredient: str
    original_nutrition: NutritionValues
    substitutes: list[IngredientSubstitute] = Field(default_factory=list)
    model_used: str
    fallback_used: bool = False
    fallback_reason: str | None = None


# Reference daily values for Q3 micronutrient RDA coverage.
STANDARD_DAILY_MICRONUTRIENT_REFERENCE_VALUES: dict[str, float] = {
    "vitamin_d_mcg": 15.0,
    "vitamin_b12_mcg": 2.4,
    "vitamin_c_mg": 90.0,
    "iron_mg": 14.0,
    "calcium_mg": 1000.0,
    "magnesium_mg": 400.0,
    "potassium_mg": 3400.0,
    "sodium_mg": 2300.0,
    "fiber_g": 28.0,
}

MISSING_MICRONUTRIENT_DEFAULT_VALUE: float = 0.0
MICRONUTRIENT_DEFICIENCY_COVERAGE_THRESHOLD_PERCENT: float = 80.0
MICRONUTRIENT_EXCESS_COVERAGE_THRESHOLD_PERCENT: float = 150.0


class DailyNutritionLog(BaseModel):
    """One day's logged calories, macros, and optional micronutrients."""

    date: str = Field(..., min_length=1, max_length=32)
    calories: float = Field(..., ge=0)
    protein: float = Field(..., ge=0)
    carbs: float = Field(..., ge=0)
    fats: float = Field(..., ge=0)
    micronutrients: dict[str, float] | None = None

    @field_validator("date")
    @classmethod
    def validate_daily_log_date_iso(cls, raw_date: str) -> str:
        """Validate date as a real ISO 8601 YYYY-MM-DD date."""
        return normalize_and_validate_iso_calendar_date(raw_date)

    @field_validator("calories", "protein", "carbs", "fats", mode="before")
    @classmethod
    def validate_non_negative_finite_macro(cls, raw_value: Any) -> float:
        """Require finite non-negative calorie/macro values."""
        if isinstance(raw_value, bool) or not isinstance(raw_value, (int, float)):
            raise ValueError("Daily nutrition values must be finite numbers")  # noqa: TRY004
        numeric_value = float(raw_value)
        if not math.isfinite(numeric_value) or numeric_value < 0:
            raise ValueError("Daily nutrition values must be finite and non-negative")
        return numeric_value

    @field_validator("micronutrients")
    @classmethod
    def validate_daily_micronutrients_finite_non_negative(
        cls, raw_micronutrients: dict[str, float] | None
    ) -> dict[str, float] | None:
        """Require finite non-negative values for any supplied micronutrients."""
        if raw_micronutrients is None:
            return None
        validated: dict[str, float] = {}
        for nutrient_name, raw_amount in raw_micronutrients.items():
            if isinstance(raw_amount, bool) or not isinstance(raw_amount, (int, float)):
                raise ValueError(f"Micronutrient {nutrient_name!r} must be a finite number")  # noqa: TRY004
            numeric_amount = float(raw_amount)
            if not math.isfinite(numeric_amount) or numeric_amount < 0:
                raise ValueError(
                    f"Micronutrient {nutrient_name!r} must be finite and non-negative"
                )
            validated[str(nutrient_name)] = numeric_amount
        return validated


class AnalyzeNutritionInsightsRequest(BaseModel):
    """Inbound request for POST /api/v1/nutrition/analysis/insights."""

    anonymous_id: str = Field(..., min_length=1, max_length=128)
    primary_goal: str = Field(..., min_length=1, max_length=64)
    calorie_target: float = Field(..., ge=500, le=10000)
    macronutrient_targets: MacronutrientTargets
    allergies: list[str] = Field(default_factory=list)
    dietary_preferences: list[str] = Field(default_factory=list)
    medical_conditions: str | None = Field(default="", max_length=4000)
    daily_logs: list[DailyNutritionLog] = Field(..., min_length=1)
    allow_ai_processing: bool = Field(default=True)

    @field_validator("anonymous_id")
    @classmethod
    def validate_insights_anonymous_identifier(cls, raw_identifier: str) -> str:
        """Ensure anonymous_id is non-blank and not an email address."""
        cleaned_identifier = raw_identifier.strip()
        if not cleaned_identifier:
            raise ValueError("anonymous_id must not be blank")
        if "@" in cleaned_identifier:
            raise ValueError("anonymous_id must be an anonymized token, not an email address")
        return cleaned_identifier

    @field_validator("primary_goal")
    @classmethod
    def validate_primary_goal_not_blank(cls, raw_goal: str) -> str:
        """Trim and reject whitespace-only primary_goal values."""
        cleaned_goal = raw_goal.strip()
        if not cleaned_goal:
            raise ValueError("primary_goal must not be blank")
        return cleaned_goal

    @field_validator("allergies")
    @classmethod
    def validate_insights_allergies_list(cls, raw_allergies: list[str]) -> list[str]:
        """Deduplicate and normalize allergies to canonical slugs or custom terms."""
        return normalize_and_deduplicate_slug_list(
            raw_allergies, normalize_and_validate_allergy_slug
        )

    @field_validator("dietary_preferences")
    @classmethod
    def validate_insights_dietary_preferences_list(
        cls, raw_preferences: list[str]
    ) -> list[str]:
        """Deduplicate and normalize dietary preferences to canonical slugs or custom terms."""
        return normalize_and_deduplicate_slug_list(
            raw_preferences, normalize_and_validate_dietary_preference_slug
        )


class DailyNutritionBreakdown(CamelCaseBaseModel):
    """One day's calorie intake vs target with color-coded status."""

    date: str
    calories: float
    deficit_or_surplus: float
    status_color: str


class MicronutrientCoverage(CamelCaseBaseModel):
    """Q3 micronutrient RDA coverage summary."""

    percentage: float = 0.0
    deficiencies: list[str] = Field(default_factory=list)
    excess: list[str] = Field(default_factory=list)


class NutritionHighlightsSummary(CamelCaseBaseModel):
    """AI-generated (or deterministic) period highlights summary."""

    achievements: list[str] = Field(default_factory=list)
    concerns: list[str] = Field(default_factory=list)
    macro_balance_analysis: str = ""


class NutritionImprovementSuggestions(CamelCaseBaseModel):
    """All five required improvement suggestion categories."""

    food_recommendations: list[str] = Field(default_factory=list)
    meal_timing_adjustments: list[str] = Field(default_factory=list)
    portion_size_modifications: list[str] = Field(default_factory=list)
    alternative_ingredients: list[str] = Field(default_factory=list)
    weekly_plan_optimizations: list[str] = Field(default_factory=list)


class AnalyzeNutritionInsightsResponse(CamelCaseBaseModel):
    """Outbound camelCase response for POST /api/v1/nutrition/analysis/insights."""

    period_days: int = Field(..., ge=1)
    average_calories: float
    average_protein: float
    average_carbs: float
    average_fats: float
    average_deficit_or_surplus: float
    macro_target_percentages: dict[str, float] = Field(default_factory=dict)
    overall_status_color: str
    daily_breakdown: list[DailyNutritionBreakdown] = Field(default_factory=list)
    micronutrient_coverage: MicronutrientCoverage | None = None
    highlights_summary: NutritionHighlightsSummary
    improvement_suggestions: NutritionImprovementSuggestions
    model_used: str
    fallback_used: bool = False
    fallback_reason: str | None = None
