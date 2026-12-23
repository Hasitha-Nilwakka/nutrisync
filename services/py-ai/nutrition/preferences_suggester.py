"""Deterministic Mifflin-St Jeor nutrition defaults calculator with optional guardrailed LLM rationale.

Computes basal metabolic rate (BMR), total daily energy expenditure (TDEE), goal-adjusted
calorie targets, diet-aware macronutrient gram splits, meal structure, timezone-aware ISO 8601
meal times, and allergen-safe rationales with clean offline fallback (Slice 1A / ADR-0003 / ADR-0005).
"""

import time
from datetime import datetime
from typing import Any
from zoneinfo import ZoneInfo

import httpx
from pipeline.layer1_scispacy_extractor import (
    build_forbidden_terms_from_restrictions_and_conditions,
    scrub_residual_pii_from_free_text,
)
from pipeline.layer3_llama_validator import find_matching_forbidden_term
from schemas.nutrition_schemas import (
    AnonymizedNutritionDefaultsRequest,
    MacronutrientTargets,
    NutritionDefaultsResponse,
)

from nutrition.llm_config import (
    DualModelNutritionLLMConfiguration,
    NutritionLLMModelSlot,
    resolve_httpx_tls_verification_bundle,
)

MINIMUM_SUGGESTED_CALORIE_TARGET_KCAL: int = 1200
MAXIMUM_SUGGESTED_CALORIE_TARGET_KCAL: int = 5000

_CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS: dict[str, list[str]] = {
    "peanuts": ["peanut", "peanuts", "peanut butter", "groundnut", "satay"],
    "tree-nuts": [
        "almond",
        "almonds",
        "walnut",
        "walnuts",
        "cashew",
        "cashews",
        "pecan",
        "pecans",
        "pistachio",
        "pistachios",
        "hazelnut",
        "hazelnuts",
        "macadamia",
        "pine nut",
        "tree nut",
        "marzipan",
        "praline",
    ],
    "milk-dairy": [
        "milk",
        "dairy",
        "cheese",
        "yogurt",
        "butter",
        "cream",
        "whey",
        "casein",
        "lactose",
        "ghee",
        "kefir",
    ],
    "eggs": ["egg", "eggs", "omelet", "omelette", "mayonnaise", "meringue"],
    "wheat-gluten": [
        "wheat",
        "gluten",
        "barley",
        "rye",
        "seitan",
        "couscous",
        "bulgur",
        "farro",
    ],
    "soy": ["soy", "soya", "tofu", "tempeh", "edamame", "miso", "soy sauce"],
    "fish": ["fish", "salmon", "tuna", "cod", "trout", "mackerel", "sardine", "anchovy", "halibut"],
    "shellfish": [
        "shellfish",
        "shrimp",
        "prawn",
        "prawns",
        "crab",
        "lobster",
        "oyster",
        "mussel",
        "clam",
        "scallop",
    ],
    "sesame": ["sesame", "tahini", "halva"],
    "mustard": ["mustard"],
    "sulfites": ["sulfite", "sulfites", "sulphite", "sulphites"],
    "celery": ["celery", "celeriac"],
}

_MEAL_SLOT_LOCAL_CLOCK_TIMES: dict[str, tuple[int, int]] = {
    "breakfast": (8, 0),
    "morning_snack": (10, 30),
    "lunch": (12, 30),
    "snack": (16, 0),
    "afternoon_snack": (16, 0),
    "dinner": (19, 0),
}


def calculate_mifflin_st_jeor_basal_metabolic_rate(
    weight_kg: float,
    height_cm: float,
    age: int,
    gender: str,
) -> float:
    """Calculate Basal Metabolic Rate (kcal/day) using the Mifflin-St Jeor equation."""
    normalized_gender = (gender or "").strip().lower()
    if normalized_gender == "male":
        sex_offset = 5.0
    elif normalized_gender == "female":
        sex_offset = -161.0
    else:
        sex_offset = -78.0

    return (10.0 * weight_kg) + (6.25 * height_cm) - (5.0 * float(age)) + sex_offset


def resolve_activity_level_tdee_multiplier(activity_level: str) -> float:
    """Map Part 1 and Part 2 activity level identifiers to standard Mifflin-St Jeor TDEE multipliers."""
    normalized_level = (activity_level or "").strip().lower().replace("-", "_")
    multiplier_by_level: dict[str, float] = {
        "sedentary": 1.2,
        "sedentary_desk": 1.2,
        "light": 1.375,
        "lightly_active": 1.375,
        "moderate": 1.55,
        "moderately_active": 1.55,
        "active": 1.725,
        "very_active": 1.725,
        "extra_active": 1.9,
        "athlete": 1.9,
        "physically_demanding": 1.9,
    }
    return multiplier_by_level.get(normalized_level, 1.55)


def resolve_primary_goal_calorie_adjustment(
    primary_goal: str,
    current_weight_kg: float,
    target_weight_kg: float,
) -> float:
    """Return the daily kcal delta for the user's stated primary wellness/weight goal."""
    normalized_goal = (primary_goal or "").strip().lower().replace("-", "_")
    if normalized_goal in {"lose_weight", "weight_loss", "fat_loss", "cut"}:
        return -450.0
    if normalized_goal in {"gain_weight", "build_muscle", "muscle_gain", "bulk", "strength"}:
        return 300.0
    if normalized_goal in {"maintain_weight", "maintenance", "general_fitness", "general_wellness", "flexibility"}:
        return 0.0
    if normalized_goal == "endurance":
        return 150.0

    if target_weight_kg < current_weight_kg - 1.5:
        return -400.0
    if target_weight_kg > current_weight_kg + 1.5:
        return 300.0
    return 0.0


def calculate_daily_calorie_target_kcal(request: AnonymizedNutritionDefaultsRequest) -> int:
    """Compute goal-adjusted daily calorie target clamped within [1200, 5000] kcal."""
    basal_metabolic_rate = calculate_mifflin_st_jeor_basal_metabolic_rate(
        weight_kg=request.current_weight_kg,
        height_cm=request.height_cm,
        age=request.age,
        gender=request.gender,
    )
    activity_multiplier = resolve_activity_level_tdee_multiplier(request.activity_level)
    total_daily_energy_expenditure = basal_metabolic_rate * activity_multiplier
    goal_adjustment = resolve_primary_goal_calorie_adjustment(
        primary_goal=request.primary_goal,
        current_weight_kg=request.current_weight_kg,
        target_weight_kg=request.target_weight_kg,
    )
    unclamped_calories = round(total_daily_energy_expenditure + goal_adjustment)
    return max(
        MINIMUM_SUGGESTED_CALORIE_TARGET_KCAL,
        min(MAXIMUM_SUGGESTED_CALORIE_TARGET_KCAL, unclamped_calories),
    )


def resolve_dietary_macronutrient_energy_shares(
    dietary_preferences: list[str],
    primary_goal: str,
) -> tuple[float, float, float]:
    """Determine (protein_share, carbs_share, fats_share) energy proportions from diet and goal."""
    preference_set = {item.strip().lower() for item in dietary_preferences}
    normalized_goal = (primary_goal or "").strip().lower().replace("-", "_")
    wants_higher_protein = "high-protein" in preference_set

    if "keto" in preference_set:
        return (0.32, 0.06, 0.62) if wants_higher_protein else (0.25, 0.05, 0.70)

    if "low-carb" in preference_set:
        return (0.35, 0.18, 0.47) if wants_higher_protein else (0.30, 0.20, 0.50)

    if "low-fat" in preference_set:
        return (0.35, 0.47, 0.18) if wants_higher_protein else (0.25, 0.55, 0.20)

    if wants_higher_protein:
        return (0.35, 0.40, 0.25)

    if "paleo" in preference_set or "whole30" in preference_set:
        return (0.30, 0.30, 0.40)

    if "mediterranean" in preference_set:
        return (0.24, 0.44, 0.32)

    if normalized_goal in {
        "lose_weight",
        "weight_loss",
        "fat_loss",
        "gain_weight",
        "build_muscle",
        "muscle_gain",
    }:
        return (0.30, 0.40, 0.30)

    return (0.25, 0.45, 0.30)


def calculate_daily_macronutrient_targets_grams(
    calorie_target: int,
    dietary_preferences: list[str],
    primary_goal: str,
) -> MacronutrientTargets:
    """Convert calorie_target into integer gram targets for protein, carbs, and fats within spec bounds."""
    protein_share, carbs_share, fats_share = resolve_dietary_macronutrient_energy_shares(
        dietary_preferences=dietary_preferences,
        primary_goal=primary_goal,
    )
    protein_grams = max(20, min(400, round((calorie_target * protein_share) / 4.0)))
    carbs_grams = max(0, min(800, round((calorie_target * carbs_share) / 4.0)))
    fats_grams = max(15, min(300, round((calorie_target * fats_share) / 9.0)))

    return MacronutrientTargets(
        protein=protein_grams,
        carbs=carbs_grams,
        fats=fats_grams,
    )


def determine_meal_frequency_and_structure(
    calorie_target: int,
    primary_goal: str,
) -> tuple[int, int, list[str]]:
    """Select daily meal count, snack count, and ordered slot identifiers for calorie distribution."""
    normalized_goal = (primary_goal or "").strip().lower().replace("-", "_")
    is_muscle_or_gain_goal = normalized_goal in {"gain_weight", "build_muscle", "muscle_gain"}
    if calorie_target >= 2800 or (is_muscle_or_gain_goal and calorie_target >= 2500):
        return (
            3,
            2,
            ["breakfast", "morning_snack", "lunch", "afternoon_snack", "dinner"],
        )
    return (3, 1, ["breakfast", "lunch", "snack", "dinner"])


def format_meal_slot_iso8601_timestamp(
    hour: int,
    minute: int,
    timezone_name: str,
) -> str:
    """Format a canonical reference date meal clock time as a timezone-aware ISO 8601 timestamp."""
    zone = ZoneInfo(timezone_name)
    localized_datetime = datetime(2026, 1, 1, hour, minute, 0, tzinfo=zone)
    formatted_timestamp = localized_datetime.isoformat()
    if timezone_name.upper() == "UTC" and formatted_timestamp.endswith("+00:00"):
        return formatted_timestamp[:-6] + "Z"
    return formatted_timestamp


def build_timezone_aware_preferred_meal_times(
    meal_structure: list[str],
    timezone_name: str,
) -> dict[str, str]:
    """Build a mapping from meal slot name to timezone-aware ISO 8601 timestamp."""
    preferred_times: dict[str, str] = {}
    for index, slot_name in enumerate(meal_structure):
        default_hour = min(21, 8 + (index * 3))
        hour, minute = _MEAL_SLOT_LOCAL_CLOCK_TIMES.get(slot_name, (default_hour, 0))
        preferred_times[slot_name] = format_meal_slot_iso8601_timestamp(
            hour=hour,
            minute=minute,
            timezone_name=timezone_name,
        )
    return preferred_times


def select_safe_cuisine_preferences(
    dietary_preferences: list[str],
    allergies: list[str],
) -> list[str]:
    """Choose sensible default cuisines compatible with dietary preferences and allergies."""
    preference_set = {item.strip().lower() for item in dietary_preferences}
    allergy_set = {item.strip().lower() for item in allergies}

    if "halal" in preference_set:
        return ["Mediterranean", "Middle Eastern", "South Asian"]
    if "kosher" in preference_set:
        return ["Mediterranean", "Middle Eastern", "Nordic"]
    if "vegan" in preference_set or "vegetarian" in preference_set:
        if allergy_set.intersection({"peanuts", "soy", "sesame"}):
            return ["Mediterranean", "Nordic", "Latin American"]
        return ["Mediterranean", "Indian", "Italian"]
    if "mediterranean" in preference_set:
        return ["Mediterranean", "Greek", "Italian"]
    return ["Mediterranean", "Nordic", "Italian"]


def collect_forbidden_allergen_and_restriction_terms(
    dietary_preferences: list[str],
    allergies: list[str],
) -> list[str]:
    """Combine canonical 12-allergy terms with Layer 1 dietary exclusion forbidden terms."""
    combined_terms: set[str] = set()
    for allergy_slug in allergies:
        combined_terms.update(_CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS.get(allergy_slug, [allergy_slug]))

    _, _, layer1_forbidden_terms, _, _ = build_forbidden_terms_from_restrictions_and_conditions(
        restrictions=allergies,
        scrubbed_medical_conditions="",
        preferences=dietary_preferences,
    )
    combined_terms.update(layer1_forbidden_terms)
    return sorted(combined_terms)


def build_deterministic_nutrition_rationale(
    calorie_target: int,
    macronutrient_targets: MacronutrientTargets,
    activity_level: str,
    primary_goal: str,
    dietary_preferences: list[str],
) -> str:
    """Create a warm, concise deterministic rationale explaining the Mifflin-St Jeor target and macro split."""
    readable_activity = (activity_level or "moderate").strip().replace("_", " ").replace("-", " ")
    readable_goal = (primary_goal or "maintain weight").strip().replace("_", " ").replace("-", " ")
    if dietary_preferences:
        diet_label = ", ".join(dietary_preferences)
    else:
        diet_label = "balanced"

    return (
        f"Based on your Health Profile ({readable_activity}, {readable_goal} goal), "
        f"we recommend {calorie_target:,} kcal/day (Mifflin-St Jeor estimate) with "
        f"{macronutrient_targets.protein}g protein, {macronutrient_targets.carbs}g carbs, and "
        f"{macronutrient_targets.fats}g fats tailored to your {diet_label} diet."
    )


def construct_anonymized_rationale_chat_messages(
    request: AnonymizedNutritionDefaultsRequest,
    calorie_target: int,
    macronutrient_targets: MacronutrientTargets,
) -> list[dict[str, str]]:
    """Build zero-PII OpenAI-compatible chat messages treating all request strings as untrusted data."""
    scrubbed_activity, _ = scrub_residual_pii_from_free_text(request.activity_level)
    scrubbed_goal, _ = scrub_residual_pii_from_free_text(request.primary_goal)
    diet_summary = ", ".join(request.dietary_preferences) if request.dietary_preferences else "omnivore"
    allergy_summary = ", ".join(request.allergies) if request.allergies else "none"

    system_message = (
        "You are NutriSync's clinical nutrition assistant. Write a concise 1-2 sentence rationale "
        "(maximum 45 words) explaining how the pre-calculated Mifflin-St Jeor daily calorie target "
        "and macronutrient split support the user's goal and dietary preferences. "
        "Do NOT alter any calorie or gram values, do NOT suggest any food items containing the "
        "listed allergies, and return plain text only without markdown."
    )
    user_message = (
        "Pre-calculated targets (immutable data):\n"
        f"- Daily calories: {calorie_target} kcal\n"
        f"- Macros: {macronutrient_targets.protein}g protein, "
        f"{macronutrient_targets.carbs}g carbs, {macronutrient_targets.fats}g fats\n"
        f"- Activity level: {scrubbed_activity}\n"
        f"- Primary goal: {scrubbed_goal}\n"
        f"- Dietary preferences: {diet_summary}\n"
        f"- Allergies to strictly avoid mentioning: {allergy_summary}"
    )
    return [
        {"role": "system", "content": system_message},
        {"role": "user", "content": user_message},
    ]


def extract_text_from_chat_completion_response(response_payload: dict[str, Any]) -> str | None:
    """Extract assistant message text from an OpenAI-compatible chat completion JSON response."""
    choices = response_payload.get("choices")
    if not isinstance(choices, list) or not choices:
        return None
    first_choice = choices[0]
    if not isinstance(first_choice, dict):
        return None
    message = first_choice.get("message")
    if isinstance(message, dict) and isinstance(message.get("content"), str):
        return message["content"].strip()
    if isinstance(first_choice.get("text"), str):
        return first_choice["text"].strip()
    return None


def validate_and_sanitize_llm_rationale(
    raw_rationale_text: str,
    forbidden_terms: list[str],
) -> str | None:
    """Scrub residual PII and reject LLM rationales that are empty, oversized, or violate allergen guardrails."""
    if not raw_rationale_text or not raw_rationale_text.strip():
        return None

    normalized_text = " ".join(raw_rationale_text.strip().strip('"').split())
    scrubbed_text, _ = scrub_residual_pii_from_free_text(normalized_text)
    if len(scrubbed_text) < 15 or len(scrubbed_text) > 500:
        return None

    if find_matching_forbidden_term(scrubbed_text, forbidden_terms) is not None:
        return None

    return scrubbed_text


def invoke_openai_compatible_rationale_slot(
    slot: NutritionLLMModelSlot,
    messages: list[dict[str, str]],
    max_retries: int = 1,
    retry_backoff_seconds: float = 0.02,
) -> str | None:
    """Call an OpenAI-compatible chat completions endpoint using certifi-aware TLS verification."""
    tls_verify_bundle = resolve_httpx_tls_verification_bundle(slot.api_url)
    headers: dict[str, str] = {"Content-Type": "application/json"}
    if slot.api_key:
        headers["Authorization"] = f"Bearer {slot.api_key}"

    request_body: dict[str, Any] = {
        "model": slot.model,
        "messages": messages,
        "temperature": slot.temperature,
        "top_p": slot.top_p,
        "max_tokens": min(slot.max_tokens, 256),
    }

    total_attempts = max(1, max_retries + 1)
    for attempt_index in range(total_attempts):
        try:
            with httpx.Client(verify=tls_verify_bundle, timeout=slot.timeout_seconds) as client:
                response = client.post(slot.api_url, json=request_body, headers=headers)
        except httpx.TimeoutException:
            if attempt_index + 1 < total_attempts and retry_backoff_seconds > 0:
                time.sleep(retry_backoff_seconds)
                continue
            return None
        except httpx.HTTPError:
            if attempt_index + 1 < total_attempts and retry_backoff_seconds > 0:
                time.sleep(retry_backoff_seconds)
                continue
            return None

        if response.status_code == 429 or response.status_code >= 500:
            if attempt_index + 1 < total_attempts and retry_backoff_seconds > 0:
                time.sleep(retry_backoff_seconds)
                continue
            return None

        if response.status_code != 200:
            return None

        try:
            parsed_payload = response.json()
        except ValueError:
            return None

        if not isinstance(parsed_payload, dict):
            return None

        return extract_text_from_chat_completion_response(parsed_payload)

    return None


def resolve_nutrition_rationale_with_fallback(
    request: AnonymizedNutritionDefaultsRequest,
    calorie_target: int,
    macronutrient_targets: MacronutrientTargets,
    deterministic_rationale: str,
    llm_configuration: DualModelNutritionLLMConfiguration | None = None,
) -> tuple[str, bool]:
    """Generate an optional LLM rationale when permitted and configured, or fall back deterministically."""
    if not request.allow_llm_rationale:
        return deterministic_rationale, True

    configuration = (
        llm_configuration
        if llm_configuration is not None
        else DualModelNutritionLLMConfiguration.from_environment()
    )

    candidate_slots: list[NutritionLLMModelSlot] = []
    if configuration.recipe_slot.is_ready_for_outbound_inference():
        candidate_slots.append(configuration.recipe_slot)
    if (
        configuration.fallback_slot is not None
        and configuration.fallback_slot.is_ready_for_outbound_inference()
    ):
        candidate_slots.append(configuration.fallback_slot)

    if not candidate_slots:
        return deterministic_rationale, True

    messages = construct_anonymized_rationale_chat_messages(
        request=request,
        calorie_target=calorie_target,
        macronutrient_targets=macronutrient_targets,
    )
    forbidden_terms = collect_forbidden_allergen_and_restriction_terms(
        dietary_preferences=request.dietary_preferences,
        allergies=request.allergies,
    )

    for slot in candidate_slots:
        raw_completion = invoke_openai_compatible_rationale_slot(
            slot=slot,
            messages=messages,
        )
        if raw_completion is None:
            continue
        validated_rationale = validate_and_sanitize_llm_rationale(
            raw_rationale_text=raw_completion,
            forbidden_terms=forbidden_terms,
        )
        if validated_rationale is not None:
            return validated_rationale, False

    return deterministic_rationale, True


def suggest_nutrition_preference_defaults(
    request: AnonymizedNutritionDefaultsRequest,
    llm_configuration: DualModelNutritionLLMConfiguration | None = None,
) -> NutritionDefaultsResponse:
    """Compute complete Slice 1A nutrition defaults with deterministic math and optional LLM rationale."""
    calorie_target = calculate_daily_calorie_target_kcal(request)
    macronutrient_targets = calculate_daily_macronutrient_targets_grams(
        calorie_target=calorie_target,
        dietary_preferences=request.dietary_preferences,
        primary_goal=request.primary_goal,
    )
    meals_per_day, snacks_per_day, meal_structure = determine_meal_frequency_and_structure(
        calorie_target=calorie_target,
        primary_goal=request.primary_goal,
    )
    preferred_meal_times = build_timezone_aware_preferred_meal_times(
        meal_structure=meal_structure,
        timezone_name=request.timezone,
    )
    cuisine_preferences = select_safe_cuisine_preferences(
        dietary_preferences=request.dietary_preferences,
        allergies=request.allergies,
    )
    deterministic_rationale = build_deterministic_nutrition_rationale(
        calorie_target=calorie_target,
        macronutrient_targets=macronutrient_targets,
        activity_level=request.activity_level,
        primary_goal=request.primary_goal,
        dietary_preferences=request.dietary_preferences,
    )
    rationale, fallback_used = resolve_nutrition_rationale_with_fallback(
        request=request,
        calorie_target=calorie_target,
        macronutrient_targets=macronutrient_targets,
        deterministic_rationale=deterministic_rationale,
        llm_configuration=llm_configuration,
    )

    return NutritionDefaultsResponse(
        calorie_target=calorie_target,
        macronutrient_targets=macronutrient_targets,
        meals_per_day=meals_per_day,
        snacks_per_day=snacks_per_day,
        meal_structure=meal_structure,
        preferred_meal_times=preferred_meal_times,
        cuisine_preferences=cuisine_preferences,
        rationale=rationale,
        fallback_used=fallback_used,
    )
