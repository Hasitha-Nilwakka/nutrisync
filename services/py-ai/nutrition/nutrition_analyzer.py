"""Slice 2C Nutritional Analysis & AI Insights engine.

Deterministic Pandas/NumPy engine computing daily calorie deficit/surplus, green/yellow/red
status thresholds, period averages, macro target percentages, streak facts, >500 kcal
deficit concern flags, and Q3 micronutrient RDA coverage/deficiencies/excess. Slot 2
(`analysis_slot`, temp=0.3, top_p=0.9) generates a static-first narrative with
`highlightsSummary` and all five `improvementSuggestions` categories, scanned through
`find_matching_forbidden_term` to strip any suggestion containing a stated allergy. A
deterministic offline fallback makes zero outbound HTTP calls.
"""

import json
import re
from typing import Any

import numpy as np
import pandas as pd
from pipeline.layer3_llama_validator import find_matching_forbidden_term
from schemas.nutrition_schemas import (
    MICRONUTRIENT_DEFICIENCY_COVERAGE_THRESHOLD_PERCENT,
    MICRONUTRIENT_EXCESS_COVERAGE_THRESHOLD_PERCENT,
    MISSING_MICRONUTRIENT_DEFAULT_VALUE,
    STANDARD_DAILY_MICRONUTRIENT_REFERENCE_VALUES,
    AnalyzeNutritionInsightsRequest,
    AnalyzeNutritionInsightsResponse,
    DailyNutritionBreakdown,
    MicronutrientCoverage,
    NutritionHighlightsSummary,
    NutritionImprovementSuggestions,
)

from nutrition.allergen_guardrails import scrub_meal_plan_free_text_fields
from nutrition.llm_client import (
    LLMChatCompletionResult,
    LLMClientError,
    call_openai_compatible_chat_completion,
)
from nutrition.llm_config import (
    DualModelNutritionLLMConfiguration,
    NutritionLLMModelSlot,
)

DETERMINISTIC_NUTRITION_ANALYZER_MODEL_NAME: str = "deterministic-nutrition-analyzer"

INSIGHTS_TEMPERATURE: float = 0.3
INSIGHTS_TOP_P: float = 0.9

GREEN_STATUS_MAX_ABSOLUTE_PERCENT: float = 10.0
YELLOW_STATUS_MAX_ABSOLUTE_PERCENT: float = 20.0
SEVERE_DEFICIT_THRESHOLD_KCAL: float = -750.0
LARGE_DEFICIT_CONCERN_THRESHOLD_KCAL: float = -500.0
SUSTAINED_DEFICIT_STREAK_CONCERN_DAYS: int = 3

_CODE_FENCE_PATTERN = re.compile(r"^```(?:json)?\s*|\s*```$", re.IGNORECASE | re.MULTILINE)

_MICRONUTRIENT_DISPLAY_NAMES: dict[str, str] = {
    "vitamin_d_mcg": "vitamin D",
    "vitamin_b12_mcg": "vitamin B12",
    "vitamin_c_mg": "vitamin C",
    "iron_mg": "iron",
    "calcium_mg": "calcium",
    "magnesium_mg": "magnesium",
    "potassium_mg": "potassium",
    "sodium_mg": "sodium",
    "fiber_g": "fiber",
}

_SAFE_GENERIC_SUGGESTION_DEFAULTS: dict[str, str] = {
    "food_recommendations": "Follow your personalized nutrition plan with balanced meals.",
    "meal_timing_adjustments": "Keep consistent meal times throughout the day.",
    "portion_size_modifications": "Use consistent portion sizes aligned with your calorie target.",
    "alternative_ingredients": "Select nutrient-dense alternatives that fit your dietary preferences.",
    "weekly_plan_optimizations": "Review your weekly nutrition plan and adjust portions gradually.",
}

STATIC_NUTRITION_INSIGHTS_SYSTEM_PROMPT: str = (
    "You are NutriSync's nutritional insights analyst. Given deterministic period statistics "
    "about calories, macros, streaks, and micronutrients, return strict JSON only with keys "
    "\"highlightsSummary\" (object with achievements: array of strings, concerns: array of "
    "strings, macroBalanceAnalysis: string) and \"improvementSuggestions\" (object with all "
    "five arrays: foodRecommendations, mealTimingAdjustments, portionSizeModifications, "
    "alternativeIngredients, weeklyPlanOptimizations). Never suggest any ingredient that "
    "conflicts with the user's allergies or restrictions. Never output PII or markdown. "
    "Few-shot example output: {\"highlightsSummary\": {\"achievements\": [\"Average intake "
    "stayed within 10% of your calorie target.\"], \"concerns\": [\"Protein intake was below "
    "80% of the target.\"], \"macroBalanceAnalysis\": \"Average daily intake was 1800 kcal "
    "with balanced fats and carbohydrates.\"}, \"improvementSuggestions\": {"
    "\"foodRecommendations\": [\"Add a lean protein source to lunch.\"], "
    "\"mealTimingAdjustments\": [\"Space meals evenly across the day.\"], "
    "\"portionSizeModifications\": [\"Keep dinner portions consistent.\"], "
    "\"alternativeIngredients\": [\"Choose whole-grain alternatives.\"], "
    "\"weeklyPlanOptimizations\": [\"Plan weekly meals around your calorie target.\"]}}."
)


# ---------------------------------------------------------------------------
# Configuration and JSON helpers
# ---------------------------------------------------------------------------

def resolve_analysis_llm_configuration(
    llm_configuration: DualModelNutritionLLMConfiguration | None,
) -> DualModelNutritionLLMConfiguration:
    """Return the supplied configuration or load one from the environment."""
    if llm_configuration is not None:
        return llm_configuration
    return DualModelNutritionLLMConfiguration.from_environment()


def build_insights_model_slot(
    llm_configuration: DualModelNutritionLLMConfiguration,
) -> NutritionLLMModelSlot:
    """Build a Slot 2 (`analysis_slot`) copy at temp=0.3, top_p=0.9."""
    return llm_configuration.analysis_slot.model_copy(
        update={"temperature": INSIGHTS_TEMPERATURE, "top_p": INSIGHTS_TOP_P}
    )


def parse_llm_json_object(raw_text: str | None) -> dict[str, Any] | None:
    """Parse a strict JSON object from raw LLM text, stripping fences and prose."""
    if not raw_text or not raw_text.strip():
        return None
    cleaned_text = _CODE_FENCE_PATTERN.sub("", raw_text).strip()
    start_index = cleaned_text.find("{")
    end_index = cleaned_text.rfind("}")
    if start_index == -1 or end_index == -1 or end_index < start_index:
        return None
    try:
        parsed_object = json.loads(cleaned_text[start_index : end_index + 1])
    except ValueError:
        return None
    if not isinstance(parsed_object, dict):
        return None
    return parsed_object


# ---------------------------------------------------------------------------
# Deterministic Pandas/NumPy engine
# ---------------------------------------------------------------------------

def compute_calorie_status_color(
    deficit_or_surplus_calories: float,
    calorie_target: float,
) -> str:
    """Return green (<=10%), yellow (<=20%), or red (>20% or deficit < -750 kcal)."""
    if calorie_target <= 0:
        return "green"
    absolute_percent = abs((deficit_or_surplus_calories / calorie_target) * 100.0)
    if (
        deficit_or_surplus_calories < SEVERE_DEFICIT_THRESHOLD_KCAL
        or absolute_percent > YELLOW_STATUS_MAX_ABSOLUTE_PERCENT
    ):
        return "red"
    if absolute_percent > GREEN_STATUS_MAX_ABSOLUTE_PERCENT:
        return "yellow"
    return "green"


def compute_longest_consecutive_true_run(boolean_mask: np.ndarray) -> int:
    """Return the longest consecutive run of True values in a boolean array."""
    longest_run = 0
    current_run = 0
    for flag in boolean_mask:
        if bool(flag):
            current_run += 1
            longest_run = max(longest_run, current_run)
        else:
            current_run = 0
    return longest_run


def compute_q3_micronutrient_coverage(
    daily_logs_frame: pd.DataFrame,
    raw_micronutrient_rows: list[dict[str, float] | None],
) -> dict[str, Any] | None:
    """Compute Q3 RDA coverage %, deficiencies (<80%), and excess (>150%)."""
    has_micronutrients = any(
        isinstance(row, dict) and len(row) > 0 for row in raw_micronutrient_rows
    )
    if not has_micronutrients:
        return None

    per_nutrient_coverage: dict[str, float] = {}
    for nutrient_name, reference_daily_value in STANDARD_DAILY_MICRONUTRIENT_REFERENCE_VALUES.items():
        daily_amounts = np.array(
            [
                float((row or {}).get(nutrient_name, MISSING_MICRONUTRIENT_DEFAULT_VALUE))
                if isinstance(row, dict)
                else MISSING_MICRONUTRIENT_DEFAULT_VALUE
                for row in raw_micronutrient_rows
            ],
            dtype=float,
        )
        average_amount = float(np.mean(daily_amounts)) if daily_amounts.size else 0.0
        if reference_daily_value <= 0:
            coverage_percent = 0.0
        else:
            coverage_percent = (average_amount / reference_daily_value) * 100.0
        per_nutrient_coverage[nutrient_name] = coverage_percent

    clamped_coverages = [
        min(100.0, percent) for percent in per_nutrient_coverage.values()
    ]
    overall_percentage = round(float(np.mean(clamped_coverages)), 2) if clamped_coverages else 0.0
    deficiencies = [
        nutrient_name
        for nutrient_name, percent in per_nutrient_coverage.items()
        if percent < MICRONUTRIENT_DEFICIENCY_COVERAGE_THRESHOLD_PERCENT
    ]
    excess = [
        nutrient_name
        for nutrient_name, percent in per_nutrient_coverage.items()
        if percent > MICRONUTRIENT_EXCESS_COVERAGE_THRESHOLD_PERCENT
    ]
    return {
        "percentage": overall_percentage,
        "deficiencies": deficiencies,
        "excess": excess,
    }


def compute_deterministic_nutrition_analysis_stats(
    request: AnalyzeNutritionInsightsRequest,
) -> dict[str, Any]:
    """Compute exact daily breakdown, averages, statuses, streaks, and micronutrients."""
    calorie_target = float(request.calorie_target)
    raw_micronutrient_rows = [log.micronutrients for log in request.daily_logs]
    daily_logs_frame = pd.DataFrame(
        [
            {
                "date": log.date,
                "calories": float(log.calories),
                "protein": float(log.protein),
                "carbs": float(log.carbs),
                "fats": float(log.fats),
            }
            for log in request.daily_logs
        ]
    )

    deficits = np.array(
        [
            round(float(calories) - calorie_target, 2)
            for calories in daily_logs_frame["calories"].tolist()
        ],
        dtype=float,
    )
    calories_array = daily_logs_frame["calories"].to_numpy(dtype=float)
    protein_array = daily_logs_frame["protein"].to_numpy(dtype=float)
    carbs_array = daily_logs_frame["carbs"].to_numpy(dtype=float)
    fats_array = daily_logs_frame["fats"].to_numpy(dtype=float)

    status_colors = [
        compute_calorie_status_color(float(deficit), calorie_target)
        for deficit in deficits
    ]
    daily_breakdown = [
        {
            "date": str(date_value),
            "calories": round(float(calories_value), 2),
            "deficit_or_surplus": float(deficit_value),
            "status_color": status_color,
        }
        for date_value, calories_value, deficit_value, status_color in zip(
            daily_logs_frame["date"].tolist(),
            calories_array.tolist(),
            deficits.tolist(),
            status_colors,
        )
    ]

    average_calories = round(float(np.mean(calories_array)), 2)
    average_protein = round(float(np.mean(protein_array)), 2)
    average_carbs = round(float(np.mean(carbs_array)), 2)
    average_fats = round(float(np.mean(fats_array)), 2)
    average_deficit_or_surplus = round(float(np.mean(deficits)), 2)
    overall_status_color = compute_calorie_status_color(
        average_deficit_or_surplus, calorie_target
    )

    targets = request.macronutrient_targets
    macro_target_percentages = {
        "protein": round((average_protein / targets.protein) * 100.0, 2)
        if targets.protein > 0
        else 0.0,
        "carbs": round((average_carbs / targets.carbs) * 100.0, 2)
        if targets.carbs > 0
        else 0.0,
        "fats": round((average_fats / targets.fats) * 100.0, 2)
        if targets.fats > 0
        else 0.0,
    }

    deficit_days_mask = deficits < 0
    surplus_days_mask = deficits > 0
    on_target_days_mask = np.array(
        [status_color == "green" for status_color in status_colors], dtype=bool
    )
    large_deficit_days_mask = deficits < LARGE_DEFICIT_CONCERN_THRESHOLD_KCAL

    micronutrient_coverage = compute_q3_micronutrient_coverage(
        daily_logs_frame, raw_micronutrient_rows
    )

    return {
        "period_days": len(request.daily_logs),
        "average_calories": average_calories,
        "average_protein": average_protein,
        "average_carbs": average_carbs,
        "average_fats": average_fats,
        "average_deficit_or_surplus": average_deficit_or_surplus,
        "macro_target_percentages": macro_target_percentages,
        "overall_status_color": overall_status_color,
        "daily_breakdown": daily_breakdown,
        "micronutrient_coverage": micronutrient_coverage,
        "longest_deficit_streak_days": compute_longest_consecutive_true_run(deficit_days_mask),
        "longest_surplus_streak_days": compute_longest_consecutive_true_run(surplus_days_mask),
        "longest_on_target_streak_days": compute_longest_consecutive_true_run(on_target_days_mask),
        "large_deficit_days_count": int(np.count_nonzero(large_deficit_days_mask)),
    }


# ---------------------------------------------------------------------------
# Deterministic narrative & five-category suggestions
# ---------------------------------------------------------------------------

def display_micronutrient_names(nutrient_keys: list[str]) -> list[str]:
    """Map internal micronutrient keys to readable labels."""
    return [_MICRONUTRIENT_DISPLAY_NAMES.get(key, key) for key in nutrient_keys]


def build_deterministic_highlights_summary(
    stats: dict[str, Any],
    request: AnalyzeNutritionInsightsRequest,
) -> dict[str, Any]:
    """Build exact data-driven achievements, concerns, and macro balance analysis."""
    achievements: list[str] = [
        f"Logged nutrition consistently for {stats['period_days']} day(s)."
    ]
    concerns: list[str] = []
    macro_percentages = stats["macro_target_percentages"]

    if stats["overall_status_color"] == "green":
        achievements.append(
            "Average intake stayed within 10% of your daily calorie target."
        )
    if macro_percentages.get("protein", 0.0) >= 90.0:
        achievements.append("Average protein intake met at least 90% of your daily target.")
    if stats["longest_on_target_streak_days"] >= 2:
        achievements.append(
            f"Maintained a {stats['longest_on_target_streak_days']}-day streak within 10% of your calorie target."
        )
    micronutrients = stats.get("micronutrient_coverage")
    if micronutrients is not None and micronutrients["percentage"] >= 80.0:
        achievements.append(
            "Average micronutrient coverage reached at least 80% of reference daily values."
        )

    if stats["overall_status_color"] == "red":
        concerns.append(
            "Average intake deviated more than 20% from your calorie target or included a severe calorie deficit."
        )
    elif stats["overall_status_color"] == "yellow":
        concerns.append(
            "Average intake deviated between 10% and 20% from your calorie target."
        )
    if stats["large_deficit_days_count"] > 0:
        concerns.append(
            f"Detected {stats['large_deficit_days_count']} day(s) with a calorie deficit greater than 500 kcal."
        )
    if stats["longest_deficit_streak_days"] >= SUSTAINED_DEFICIT_STREAK_CONCERN_DAYS:
        concerns.append(
            f"Detected a {stats['longest_deficit_streak_days']}-day consecutive calorie deficit streak."
        )
    for macro_name in ("protein", "carbs", "fats"):
        if macro_percentages.get(macro_name, 0.0) < 80.0:
            concerns.append(
                f"Average {macro_name} intake was below 80% of your daily target."
            )
    if micronutrients is not None and micronutrients["deficiencies"]:
        readable_deficiencies = display_micronutrient_names(
            micronutrients["deficiencies"]
        )
        concerns.append(
            "Micronutrient intake was below 80% of reference daily values for: "
            f"{', '.join(readable_deficiencies)}."
        )
    if micronutrients is not None and micronutrients["excess"]:
        readable_excess = display_micronutrient_names(micronutrients["excess"])
        concerns.append(
            "Micronutrient intake exceeded 150% of reference daily values for: "
            f"{', '.join(readable_excess)}."
        )
    if not concerns:
        concerns.append("No major nutritional concerns detected for this period.")

    macro_balance_analysis = (
        f"Average daily intake was {stats['average_calories']} kcal "
        f"({stats['average_deficit_or_surplus']} kcal vs. target) with "
        f"{stats['average_protein']}g protein ({macro_percentages.get('protein', 0.0)}% of target), "
        f"{stats['average_carbs']}g carbs ({macro_percentages.get('carbs', 0.0)}% of target), and "
        f"{stats['average_fats']}g fats ({macro_percentages.get('fats', 0.0)}% of target)."
    )
    return {
        "achievements": achievements,
        "concerns": concerns,
        "macro_balance_analysis": macro_balance_analysis,
    }


def build_deterministic_improvement_suggestions(
    stats: dict[str, Any],
    request: AnalyzeNutritionInsightsRequest,
) -> dict[str, list[str]]:
    """Build data-driven suggestions for all five required categories."""
    macro_percentages = stats["macro_target_percentages"]
    micronutrients = stats.get("micronutrient_coverage")
    average_deficit = stats["average_deficit_or_surplus"]

    food_recommendations: list[str] = []
    if micronutrients is not None and micronutrients["deficiencies"]:
        readable_deficiencies = display_micronutrient_names(
            micronutrients["deficiencies"]
        )
        food_recommendations.append(
            f"Include foods rich in {', '.join(readable_deficiencies)} to close micronutrient gaps."
        )
    if macro_percentages.get("protein", 0.0) < 90.0:
        food_recommendations.append(
            "Add a protein-rich component to each main meal to better meet your protein target."
        )
    if average_deficit < LARGE_DEFICIT_CONCERN_THRESHOLD_KCAL:
        food_recommendations.append(
            "Add a balanced energy-dense snack to reduce overly large calorie deficits."
        )
    if average_deficit > 200.0:
        food_recommendations.append(
            "Prioritize high-fiber vegetables and minimally processed foods to improve satiety."
        )
    if not food_recommendations:
        food_recommendations.append(
            "Continue prioritizing minimally processed foods that fit your dietary preferences."
        )

    meal_timing_adjustments: list[str] = [
        "Space meals and snacks evenly across the day to support steady energy levels."
    ]
    if average_deficit < -200.0:
        meal_timing_adjustments.append(
            "Add a scheduled snack between main meals to reduce large calorie gaps."
        )

    portion_size_modifications: list[str] = []
    if average_deficit > 200.0:
        portion_size_modifications.append(
            "Reduce portion sizes of calorie-dense components by about 10-15%."
        )
    elif average_deficit < -200.0:
        portion_size_modifications.append(
            "Increase portion sizes of staple carbohydrates and protein by about 10-15%."
        )
    else:
        portion_size_modifications.append(
            "Use consistent portion measures to stay close to your calorie target."
        )

    alternative_ingredients: list[str] = [
        "Replace refined grain products with whole-grain alternatives that fit your preferences.",
        "Swap sugary beverages for water or unsweetened herbal tea.",
        "Choose lower-sodium seasonings such as herbs, spices, and citrus.",
    ]

    weekly_plan_optimizations: list[str] = [
        "Plan weekly meals around your calorie and macronutrient targets.",
        "Repeat successful meals to simplify shopping and preparation.",
    ]
    if stats["longest_deficit_streak_days"] >= SUSTAINED_DEFICIT_STREAK_CONCERN_DAYS:
        weekly_plan_optimizations.append(
            "Include a structured maintenance-calorie day when deficit streaks exceed several days."
        )
    if micronutrients is not None and (micronutrients["deficiencies"] or micronutrients["excess"]):
        weekly_plan_optimizations.append(
            "Review micronutrient coverage weekly and adjust food choices accordingly."
        )

    return {
        "food_recommendations": food_recommendations,
        "meal_timing_adjustments": meal_timing_adjustments,
        "portion_size_modifications": portion_size_modifications,
        "alternative_ingredients": alternative_ingredients,
        "weekly_plan_optimizations": weekly_plan_optimizations,
    }


def sanitize_suggestion_category(
    raw_items: list[str],
    fallback_items: list[str],
    forbidden_terms: list[str],
    category_name: str,
) -> list[str]:
    """Remove any suggestion containing a forbidden/allergen term; keep category populated."""
    source_items = raw_items if raw_items else fallback_items
    safe_items = [
        str(item).strip()
        for item in source_items
        if str(item).strip()
        and find_matching_forbidden_term(str(item), forbidden_terms) is None
    ]
    if safe_items:
        return safe_items
    default_text = _SAFE_GENERIC_SUGGESTION_DEFAULTS[category_name]
    if find_matching_forbidden_term(default_text, forbidden_terms) is None:
        return [default_text]
    return ["Continue following your personalized nutrition plan."]


def normalize_string_list(raw_value: Any) -> list[str]:
    """Coerce a raw LLM list/string into a clean list of non-blank strings."""
    if isinstance(raw_value, list):
        return [
            str(item).strip()
            for item in raw_value
            if isinstance(item, (str, int, float)) and str(item).strip()
        ]
    if isinstance(raw_value, str) and raw_value.strip():
        return [raw_value.strip()]
    return []


def build_ai_highlights_and_suggestions_from_payload(
    parsed_payload: dict[str, Any],
    deterministic_highlights: dict[str, Any],
    deterministic_suggestions: dict[str, list[str]],
    forbidden_terms: list[str],
) -> tuple:
    """Normalize AI narrative output and filter all suggestion categories allergen-safe."""
    raw_highlights = parsed_payload.get("highlightsSummary")
    if not isinstance(raw_highlights, dict):
        raw_highlights = parsed_payload.get("highlights_summary")
    if not isinstance(raw_highlights, dict):
        raw_highlights = {}

    achievements = normalize_string_list(raw_highlights.get("achievements"))
    if not achievements:
        achievements = list(deterministic_highlights["achievements"])
    concerns = normalize_string_list(raw_highlights.get("concerns"))
    if not concerns:
        concerns = list(deterministic_highlights["concerns"])
    macro_balance_analysis = raw_highlights.get("macroBalanceAnalysis")
    if not isinstance(macro_balance_analysis, str) or not macro_balance_analysis.strip():
        macro_balance_analysis = raw_highlights.get("macro_balance_analysis")
    if not isinstance(macro_balance_analysis, str) or not macro_balance_analysis.strip():
        macro_balance_analysis = deterministic_highlights["macro_balance_analysis"]

    raw_suggestions = parsed_payload.get("improvementSuggestions")
    if not isinstance(raw_suggestions, dict):
        raw_suggestions = parsed_payload.get("improvement_suggestions")
    if not isinstance(raw_suggestions, dict):
        raw_suggestions = {}

    category_key_aliases = {
        "food_recommendations": ("foodRecommendations", "food_recommendations"),
        "meal_timing_adjustments": ("mealTimingAdjustments", "meal_timing_adjustments"),
        "portion_size_modifications": (
            "portionSizeModifications",
            "portion_size_modifications",
        ),
        "alternative_ingredients": ("alternativeIngredients", "alternative_ingredients"),
        "weekly_plan_optimizations": (
            "weeklyPlanOptimizations",
            "weekly_plan_optimizations",
        ),
    }
    sanitized_suggestions: dict[str, list[str]] = {}
    for category_name, alias_keys in category_key_aliases.items():
        raw_category_items: list[str] = []
        for alias_key in alias_keys:
            raw_category_items = normalize_string_list(raw_suggestions.get(alias_key))
            if raw_category_items:
                break
        sanitized_suggestions[category_name] = sanitize_suggestion_category(
            raw_items=raw_category_items,
            fallback_items=list(deterministic_suggestions[category_name]),
            forbidden_terms=forbidden_terms,
            category_name=category_name,
        )

    highlights = {
        "achievements": achievements,
        "concerns": concerns,
        "macro_balance_analysis": macro_balance_analysis.strip(),
    }
    return highlights, sanitized_suggestions


def build_insights_user_prompt(stats: dict[str, Any], request: AnalyzeNutritionInsightsRequest) -> str:
    """Build compacted deterministic statistics user prompt (no raw unbounded history)."""
    compact_stats = {
        "primary_goal": request.primary_goal,
        "calorie_target": request.calorie_target,
        "macronutrient_targets": request.macronutrient_targets.model_dump(),
        "period_days": stats["period_days"],
        "average_calories": stats["average_calories"],
        "average_protein": stats["average_protein"],
        "average_carbs": stats["average_carbs"],
        "average_fats": stats["average_fats"],
        "average_deficit_or_surplus": stats["average_deficit_or_surplus"],
        "macro_target_percentages": stats["macro_target_percentages"],
        "overall_status_color": stats["overall_status_color"],
        "longest_deficit_streak_days": stats["longest_deficit_streak_days"],
        "longest_surplus_streak_days": stats["longest_surplus_streak_days"],
        "longest_on_target_streak_days": stats["longest_on_target_streak_days"],
        "large_deficit_days_count": stats["large_deficit_days_count"],
        "micronutrient_coverage": stats["micronutrient_coverage"],
        "allergies": list(request.allergies),
        "dietary_preferences": list(request.dietary_preferences),
    }
    return (
        "Deterministic nutrition period statistics:\n"
        f"{json.dumps(compact_stats, sort_keys=True, separators=(',', ':'))}"
    )


def analyze_nutritional_intake_and_generate_insights(
    request: AnalyzeNutritionInsightsRequest,
    config: DualModelNutritionLLMConfiguration | None = None,
) -> AnalyzeNutritionInsightsResponse:
    """Run the deterministic analyzer and Slot 2 AI narrative (with offline fallback)."""
    llm_configuration = resolve_analysis_llm_configuration(config)
    scrubbing = scrub_meal_plan_free_text_fields(
        medical_conditions=request.medical_conditions or "",
        disliked_ingredients=[],
        preference_history_summary="",
        allergies=list(request.allergies or []),
        dietary_preferences=list(request.dietary_preferences or []),
    )
    forbidden_terms = list(scrubbing.forbidden_terms)

    stats = compute_deterministic_nutrition_analysis_stats(request)
    deterministic_highlights = build_deterministic_highlights_summary(stats, request)
    deterministic_suggestions = build_deterministic_improvement_suggestions(stats, request)

    fallback_used = False
    fallback_reason: str | None = None
    model_used = DETERMINISTIC_NUTRITION_ANALYZER_MODEL_NAME
    highlights = deterministic_highlights
    suggestions = {
        category_name: sanitize_suggestion_category(
            raw_items=list(items),
            fallback_items=list(items),
            forbidden_terms=forbidden_terms,
            category_name=category_name,
        )
        for category_name, items in deterministic_suggestions.items()
    }

    use_llm = bool(
        request.allow_ai_processing
        and llm_configuration.analysis_slot.is_ready_for_outbound_inference()
    )
    if use_llm:
        slot = build_insights_model_slot(llm_configuration)
        messages = [
            {"role": "system", "content": STATIC_NUTRITION_INSIGHTS_SYSTEM_PROMPT},
            {"role": "user", "content": build_insights_user_prompt(stats, request)},
        ]
        try:
            completion: LLMChatCompletionResult = call_openai_compatible_chat_completion(
                slot=slot, messages=messages
            )
            parsed_payload = parse_llm_json_object(completion.content)
            if parsed_payload is not None:
                highlights, suggestions = build_ai_highlights_and_suggestions_from_payload(
                    parsed_payload=parsed_payload,
                    deterministic_highlights=deterministic_highlights,
                    deterministic_suggestions=deterministic_suggestions,
                    forbidden_terms=forbidden_terms,
                )
                model_used = completion.model or slot.model
            else:
                fallback_used = True
                fallback_reason = "LLM returned unparseable JSON; using deterministic nutrition analysis."
        except LLMClientError as exc:
            fallback_used = True
            fallback_reason = exc.user_facing_message
    else:
        fallback_used = True
        fallback_reason = (
            "AI processing was disabled or no LLM provider was configured; "
            "used deterministic nutrition analysis."
        )

    micronutrient_coverage_model: MicronutrientCoverage | None = None
    if stats["micronutrient_coverage"] is not None:
        micronutrient_coverage_model = MicronutrientCoverage(
            percentage=stats["micronutrient_coverage"]["percentage"],
            deficiencies=list(stats["micronutrient_coverage"]["deficiencies"]),
            excess=list(stats["micronutrient_coverage"]["excess"]),
        )

    return AnalyzeNutritionInsightsResponse(
        period_days=stats["period_days"],
        average_calories=stats["average_calories"],
        average_protein=stats["average_protein"],
        average_carbs=stats["average_carbs"],
        average_fats=stats["average_fats"],
        average_deficit_or_surplus=stats["average_deficit_or_surplus"],
        macro_target_percentages=dict(stats["macro_target_percentages"]),
        overall_status_color=stats["overall_status_color"],
        daily_breakdown=[
            DailyNutritionBreakdown(
                date=entry["date"],
                calories=entry["calories"],
                deficit_or_surplus=entry["deficit_or_surplus"],
                status_color=entry["status_color"],
            )
            for entry in stats["daily_breakdown"]
        ],
        micronutrient_coverage=micronutrient_coverage_model,
        highlights_summary=NutritionHighlightsSummary(
            achievements=list(highlights["achievements"]),
            concerns=list(highlights["concerns"]),
            macro_balance_analysis=highlights["macro_balance_analysis"],
        ),
        improvement_suggestions=NutritionImprovementSuggestions(
            food_recommendations=list(suggestions["food_recommendations"]),
            meal_timing_adjustments=list(suggestions["meal_timing_adjustments"]),
            portion_size_modifications=list(suggestions["portion_size_modifications"]),
            alternative_ingredients=list(suggestions["alternative_ingredients"]),
            weekly_plan_optimizations=list(suggestions["weekly_plan_optimizations"]),
        ),
        model_used=model_used,
        fallback_used=fallback_used,
        fallback_reason=fallback_reason,
    )
