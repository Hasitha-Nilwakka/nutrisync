"""5-step sequential meal planner + single-meal regeneration (Slice 2B).

Implements a deterministic-first, guardrailed 5-step LLM orchestration engine where each
step consumes the structured output of the prior step and uses static-first prompt ordering
(ADR-0008) with few-shot examples so the constant system prompt (messages[0]) is identical
across users/runs for prefix caching:

  1. initial_assessment  (analysis_slot, temp=0.2, top_p=0.9)
  2. meal_structure      (analysis_slot, temp=0.4, top_p=0.9)
  3. recipe_grounding    (recipe_slot,   temp=1.0, top_p=0.95)
  4. nutritional_analysis(analysis_slot, temp=0.0, top_p=1.0)
  5. refinement          (analysis_slot, temp=0.2, top_p=0.9)

All nutritional math is routed through `run_nutrition_function_calling` (`calculate_nutrition`)
so the LLM can never alter authoritative calories/macros/allergens. A full deterministic
offline fallback produces a complete valid plan with zero outbound HTTP calls.
"""

import json
import re
from dataclasses import dataclass, field
from datetime import date, timedelta
from typing import Any

from schemas.nutrition_schemas import (
    CalculateNutritionRequest,
    GeneratedMealAlternative,
    GeneratedMealDay,
    GeneratedMealIngredient,
    GeneratedMealPreparationStep,
    GeneratedMealSlot,
    GenerateMealPlanRequest,
    GenerateMealPlanResponse,
    NutritionIngredientInput,
    NutritionValues,
    PipelineStepTrace,
    RegenerateMealRequest,
    normalize_and_validate_canonical_nutrition_unit,
)

from nutrition.allergen_guardrails import (
    MealPlanLayer1ScrubbingResult,
    collect_allergen_forbidden_terms,
    meal_is_forbidden_by_guardrail,
    retrieved_recipe_is_safe,
    scrub_meal_plan_free_text_fields,
    select_safe_candidate_recipe_dicts,
)
from nutrition.function_calling_runner import run_nutrition_function_calling
from nutrition.llm_client import (
    LLMChatCompletionResult,
    LLMClientError,
    call_openai_compatible_chat_completion,
)
from nutrition.llm_config import (
    DualModelNutritionLLMConfiguration,
    NutritionLLMModelSlot,
)
from nutrition.tools import NutritionToolError

DETERMINISTIC_MEAL_PLANNER_MODEL_NAME: str = "deterministic-meal-planner"

STEP_NAME_INITIAL_ASSESSMENT: str = "initial_assessment"
STEP_NAME_MEAL_STRUCTURE: str = "meal_structure"
STEP_NAME_RECIPE_GROUNDING: str = "recipe_grounding"
STEP_NAME_NUTRITIONAL_ANALYSIS: str = "nutritional_analysis"
STEP_NAME_REFINEMENT: str = "refinement"

# (step_name, slot_name, temperature, top_p) in canonical execution order.
STEP_DEFINITIONS: tuple[tuple[str, str, float, float], ...] = (
    (STEP_NAME_INITIAL_ASSESSMENT, "analysis", 0.2, 0.9),
    (STEP_NAME_MEAL_STRUCTURE, "analysis", 0.4, 0.9),
    (STEP_NAME_RECIPE_GROUNDING, "recipe", 1.0, 0.95),
    (STEP_NAME_NUTRITIONAL_ANALYSIS, "analysis", 0.0, 1.0),
    (STEP_NAME_REFINEMENT, "analysis", 0.2, 0.9),
)

REFINEMENT_CALORIE_DEVIATION_TOLERANCE: float = 0.08
MINIMUM_SERVINGS: float = 0.5
MAXIMUM_SERVINGS: float = 3.0
SERVINGS_ROUNDING_STEP: float = 0.25
MAX_ALTERNATIVES_PER_SLOT: int = 2

_MEAL_TYPE_DEFAULT_CALORIE_SHARE: dict[str, float] = {
    "breakfast": 0.25,
    "lunch": 0.35,
    "dinner": 0.30,
    "snack": 0.10,
    "morning_snack": 0.08,
    "afternoon_snack": 0.12,
}

_CODE_FENCE_PATTERN = re.compile(r"^```(?:json)?\s*|\s*```$", re.IGNORECASE | re.MULTILINE)

# ---------------------------------------------------------------------------
# Static-first system prompts (constant across users/runs for prefix caching).
# ---------------------------------------------------------------------------

STATIC_INITIAL_ASSESSMENT_SYSTEM_PROMPT: str = (
    "You are NutriSync's clinical meal-planning strategist. Analyze an anonymized nutrition "
    "profile and return strict JSON only with keys: strategy_summary (string), "
    "daily_calorie_target (integer), macronutrient_targets (object with protein/carbs/fats "
    "grams), meal_calorie_shares (object mapping each meal type to a decimal share summing to "
    "1.0), and nutritionist_guidance (string). Never output PII, emails, phone numbers, or "
    "markdown. Few-shot example input: bmi 23.4, age 30, male, moderately_active, lose_weight, "
    "calorie_target 2000. Few-shot example output: {\"strategy_summary\": \"Moderate caloric "
    "deficit with balanced protein...\", \"daily_calorie_target\": 2000, "
    "\"macronutrient_targets\": {\"protein\": 110, \"carbs\": 225, \"fats\": 67}, "
    "\"meal_calorie_shares\": {\"breakfast\": 0.25, \"lunch\": 0.35, \"snack\": 0.10, "
    "\"dinner\": 0.30}, \"nutritionist_guidance\": \"Prioritize lean protein and whole grains.\"}."
)

STATIC_MEAL_STRUCTURE_SYSTEM_PROMPT: str = (
    "You are NutriSync's meal-structure planner. Given a strategy and day list, return strict "
    "JSON only with key days: an array of objects each with day_date (ISO YYYY-MM-DD) and slots: "
    "an array of objects with slot_index (integer), meal_type (string), scheduled_time "
    "(ISO 8601), target_calories (integer), and candidate_recipe_ids (array of recipe ID "
    "strings). Never output PII or markdown. Few-shot example: {\"days\": [{\"day_date\": "
    "\"2026-12-19\", \"slots\": [{\"slot_index\": 0, \"meal_type\": \"breakfast\", "
    "\"scheduled_time\": \"2026-12-19T08:00:00+02:00\", \"target_calories\": 500, "
    "\"candidate_recipe_ids\": [\"rec-0001\", \"rec-0002\"]}]}]}."
)

STATIC_RECIPE_GROUNDING_SYSTEM_PROMPT: str = (
    "You are NutriSync's recipe-grounding assistant. Given slot skeletons and RAG candidate "
    "recipes, select exactly one primary recipe per slot plus up to 2 alternatives, avoiding "
    "disliked ingredients and any forbidden allergen. Maximize variety across the plan and "
    "never repeat the same recipe_id across different days or slots unless fewer unique "
    "candidates exist. Return strict JSON only with key days: an "
    "array of objects each with day_date and meals: an array of objects with slot_index, "
    "meal_type, recipe_id, servings (number), and alternatives (array of objects with recipe_id "
    "and servings). Never output PII or markdown. Few-shot example: {\"days\": [{\"day_date\": "
    "\"2026-12-19\", \"meals\": [{\"slot_index\": 0, \"meal_type\": \"breakfast\", "
    "\"recipe_id\": \"rec-0012\", \"servings\": 1.0, \"alternatives\": [{\"recipe_id\": "
    "\"rec-0015\", \"servings\": 1.0}]}]}]}."
)

STATIC_NUTRITIONAL_ANALYSIS_SYSTEM_PROMPT: str = (
    "You are NutriSync's nutritional-analysis assistant. Given grounded meals, summarize the "
    "authoritative nutrition analysis. The `calculate_nutrition` tool output is authoritative; "
    "never invent or alter calories or macros. Return strict JSON only with key "
    "nutrition_summary (string). Never output PII or markdown."
)

STATIC_REFINEMENT_SYSTEM_PROMPT: str = (
    "You are NutriSync's meal-plan refinement assistant. Given each day's total calories versus "
    "the calorie target, recommend serving adjustments (0.25 increments, clamped 0.5 to 3.0) or "
    "alternative swaps to bring deviation within 8%. Return strict JSON only with key "
    "refinement_notes (string). Never output PII or markdown."
)


# ---------------------------------------------------------------------------
# Context and small helpers
# ---------------------------------------------------------------------------

@dataclass
class MealPlanPipelineContext:
    """Shared immutable-ish state threaded through the 5 sequential steps."""

    request: GenerateMealPlanRequest
    llm_configuration: DualModelNutritionLLMConfiguration
    scrubbing: MealPlanLayer1ScrubbingResult
    use_llm: bool
    allow_nutrition_orchestration: bool
    retrieved_recipe_dicts: list[dict[str, Any]]
    recipe_by_id: dict[str, dict[str, Any]]
    guardrail_replacements: int = 0
    nutrition_dedup_cache: dict[tuple[str, float], dict[str, Any]] = field(
        default_factory=dict
    )


def resolve_llm_configuration(
    llm_configuration: DualModelNutritionLLMConfiguration | None,
) -> DualModelNutritionLLMConfiguration:
    """Return the supplied configuration or load one from the environment."""
    if llm_configuration is not None:
        return llm_configuration
    return DualModelNutritionLLMConfiguration.from_environment()


def determine_llm_availability(
    allow_ai_processing: bool,
    llm_configuration: DualModelNutritionLLMConfiguration,
) -> bool:
    """Return True only when AI processing is allowed and a model slot is ready."""
    if not allow_ai_processing:
        return False
    return (
        llm_configuration.analysis_slot.is_ready_for_outbound_inference()
        or llm_configuration.recipe_slot.is_ready_for_outbound_inference()
    )


def build_step_model_slot(
    llm_configuration: DualModelNutritionLLMConfiguration,
    slot_name: str,
    temperature: float,
    top_p: float,
) -> NutritionLLMModelSlot:
    """Build a per-step slot copy with the requested temperature/top_p."""
    base_slot = (
        llm_configuration.analysis_slot
        if slot_name == "analysis"
        else llm_configuration.recipe_slot
    )
    return base_slot.model_copy(update={"temperature": temperature, "top_p": top_p})


def parse_llm_json_object(raw_text: str | None) -> dict[str, Any] | None:
    """Parse a strict JSON object from raw LLM text, stripping code fences and prose."""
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


def build_pipeline_context(
    request: GenerateMealPlanRequest,
    llm_configuration: DualModelNutritionLLMConfiguration | None,
) -> MealPlanPipelineContext:
    """Build the pipeline context including Layer 1 scrubbing and LLM availability."""
    llm_config = resolve_llm_configuration(llm_configuration)
    scrubbing = scrub_meal_plan_free_text_fields(
        medical_conditions=request.user_profile.medical_conditions,
        disliked_ingredients=request.user_preferences.disliked_ingredients,
        preference_history_summary=request.preference_history_summary,
        allergies=request.user_preferences.allergies,
        dietary_preferences=request.user_preferences.dietary_preferences,
    )
    use_llm = determine_llm_availability(request.user_profile.allow_ai_processing, llm_config)
    allow_nutrition_orchestration = (
        use_llm and llm_config.analysis_slot.is_ready_for_outbound_inference()
    )
    retrieved_recipe_dicts = [recipe.model_dump() for recipe in request.retrieved_recipes]
    return MealPlanPipelineContext(
        request=request,
        llm_configuration=llm_config,
        scrubbing=scrubbing,
        use_llm=use_llm,
        allow_nutrition_orchestration=allow_nutrition_orchestration,
        retrieved_recipe_dicts=retrieved_recipe_dicts,
        recipe_by_id={recipe["id"]: recipe for recipe in retrieved_recipe_dicts},
    )


def invoke_sequential_step_llm(
    slot: NutritionLLMModelSlot,
    messages: list[dict[str, str]],
    use_llm: bool,
) -> tuple[dict[str, Any] | None, LLMChatCompletionResult | None, bool, str]:
    """Invoke one sequential step's LLM call and parse JSON, degrading deterministically."""
    if not use_llm:
        return None, None, True, "Deterministic fallback (AI processing disabled or unavailable)."
    try:
        completion = call_openai_compatible_chat_completion(
            slot=slot,
            messages=messages,
            response_format={"type": "json_object"},
        )
    except LLMClientError as exc:
        return None, None, True, exc.user_facing_message
    parsed_object = parse_llm_json_object(completion.content)
    if parsed_object is None:
        return (
            None,
            completion,
            True,
            "LLM returned unparseable JSON; using deterministic fallback.",
        )
    return parsed_object, completion, False, ""


def build_pipeline_step_trace(
    step_number: int,
    step_name: str,
    slot: NutritionLLMModelSlot,
    temperature: float,
    top_p: float,
    completion: LLMChatCompletionResult | None,
    fallback_used: bool,
    use_llm: bool,
    summary: str,
) -> PipelineStepTrace:
    """Assemble one observability trace with prefix-cache token counters when available."""
    usage = completion.usage if completion is not None else None
    return PipelineStepTrace(
        step_number=step_number,
        step_name=step_name,
        model_used=slot.model if use_llm else DETERMINISTIC_MEAL_PLANNER_MODEL_NAME,
        temperature=temperature,
        top_p=top_p,
        prompt_cache_hit_tokens=usage.prompt_cache_hit_tokens if usage else 0,
        prompt_cache_miss_tokens=usage.prompt_cache_miss_tokens if usage else 0,
        fallback_used=fallback_used,
        summary=summary,
    )


# ---------------------------------------------------------------------------
# Deterministic math helpers
# ---------------------------------------------------------------------------

def compute_plan_day_dates(start_date: str, duration: str) -> list[str]:
    """Return 1 (daily) or 7 (weekly) consecutive ISO dates from start_date."""
    start = date.fromisoformat(start_date)
    day_count = 1 if duration == "daily" else 7
    return [(start + timedelta(days=index)).isoformat() for index in range(day_count)]


def compute_plan_end_date(start_date: str, duration: str) -> str:
    """Return the plan's inclusive end date for daily or weekly durations."""
    day_dates = compute_plan_day_dates(start_date, duration)
    return day_dates[-1]


def compute_deterministic_meal_calorie_shares(meal_structure: list[str]) -> dict[str, float]:
    """Distribute calorie shares across meal types, defaulting to balanced weights."""
    structure = list(meal_structure) if meal_structure else ["breakfast", "lunch", "dinner"]
    raw_shares: dict[str, float] = {}
    for meal_type in structure:
        raw_shares[meal_type] = _MEAL_TYPE_DEFAULT_CALORIE_SHARE.get(meal_type, 0.0)
    unassigned = [
        meal_type
        for meal_type in structure
        if _MEAL_TYPE_DEFAULT_CALORIE_SHARE.get(meal_type, 0.0) == 0.0
    ]
    assigned_total = sum(raw_shares.values())
    if unassigned:
        remaining_share = max(0.0, 1.0 - assigned_total)
        per_unassigned = remaining_share / len(unassigned)
        for meal_type in unassigned:
            raw_shares[meal_type] = per_unassigned
    total_share = sum(raw_shares.values()) or 1.0
    return {meal_type: round(share / total_share, 4) for meal_type, share in raw_shares.items()}


def build_scheduled_time_for_day(preferred_time: str, day_date: str) -> str:
    """Re-anchor an ISO meal time to a target day date, preserving the clock portion."""
    if not preferred_time:
        return f"{day_date}T08:00:00"
    if "T" in preferred_time:
        return f"{day_date}T{preferred_time.split('T', 1)[1]}"
    return preferred_time


def compute_calorie_deviation_percentage(actual_calories: float, target_calories: float) -> float:
    """Compute signed calorie deviation percentage against a target."""
    if target_calories <= 0:
        return 0.0
    return ((actual_calories - target_calories) / target_calories) * 100.0


def round_servings_to_nearest_quarter(servings: float) -> float:
    """Round servings to the nearest 0.25 increment."""
    return round(servings * 4) / 4


def clamp_servings(servings: float) -> float:
    """Clamp servings to the [0.5, 3.0] range."""
    return max(MINIMUM_SERVINGS, min(MAXIMUM_SERVINGS, servings))


def collect_safe_candidate_recipes(
    context: MealPlanPipelineContext,
    excluded_recipe_ids: list[str] | None = None,
) -> list[dict[str, Any]]:
    """Return safe, non-excluded retrieved recipe dicts for deterministic selection."""
    return select_safe_candidate_recipe_dicts(
        retrieved_recipes=context.retrieved_recipe_dicts,
        forbidden_terms=context.scrubbing.forbidden_terms,
        excluded_recipe_ids=excluded_recipe_ids,
    )


def prefer_recipes_matching_meal_type(
    recipes: list[dict[str, Any]],
    meal_type: str,
) -> list[dict[str, Any]]:
    """Prefer recipes whose `meal` field matches the requested meal type."""
    if not meal_type:
        return recipes
    matched = [recipe for recipe in recipes if recipe.get("meal") == meal_type]
    return matched or recipes


def select_primary_and_alternative_recipes(
    context: MealPlanPipelineContext,
    safe_recipes: list[dict[str, Any]],
    meal_type: str,
    day_index: int,
    excluded_recipe_ids: list[str] | None = None,
    used_recipe_ids: set[str] | None = None,
) -> tuple[dict[str, Any] | None, list[dict[str, Any]]]:
    """Deterministically select a primary recipe and up to 2 alternatives (weekly variation).

    Prefers candidates not yet used across earlier days/slots, cycling only once all
    unique safe candidates for the meal type have been exhausted.
    """
    excluded = set(excluded_recipe_ids or [])
    used = set(used_recipe_ids or [])
    candidates = [
        recipe for recipe in safe_recipes if recipe.get("id") not in excluded
    ]
    candidates = prefer_recipes_matching_meal_type(candidates, meal_type)
    if not candidates:
        return None, []
    unused_candidates = [
        recipe for recipe in candidates if recipe.get("id") not in used
    ]
    selection_pool = unused_candidates or candidates
    primary = selection_pool[day_index % len(selection_pool)]
    remaining_candidates = [
        recipe for recipe in candidates if recipe.get("id") != primary.get("id")
    ]
    remaining_candidates.sort(key=lambda recipe: recipe.get("id") in used)
    alternatives = remaining_candidates[:MAX_ALTERNATIVES_PER_SLOT]
    return primary, alternatives


# ---------------------------------------------------------------------------
# Step 1: initial_assessment
# ---------------------------------------------------------------------------

def build_initial_assessment_user_prompt(
    request: GenerateMealPlanRequest,
    scrubbing: MealPlanLayer1ScrubbingResult,
) -> str:
    """Build the dynamic user prompt for initial assessment (scrubbed, zero PII)."""
    profile = request.user_profile
    preferences = request.user_preferences
    macro_targets = preferences.macronutrient_targets
    macro_summary = (
        f"{macro_targets.protein}g protein, {macro_targets.carbs}g carbs, "
        f"{macro_targets.fats}g fats"
        if macro_targets is not None
        else "not specified"
    )
    lines = [
        "Anonymized nutrition profile:",
        f"- BMI: {profile.bmi}",
        f"- Age: {profile.age}",
        f"- Gender: {profile.gender}",
        f"- Activity level: {profile.activity_level}",
        f"- Primary goal: {profile.primary_goal}",
        f"- Medical conditions (scrubbed): {scrubbing.scrubbed_medical_conditions or 'none'}",
        f"- Dietary preferences: {', '.join(preferences.dietary_preferences) or 'omnivore'}",
        f"- Allergies: {', '.join(preferences.allergies) or 'none'}",
        f"- Disliked ingredients (scrubbed): {', '.join(scrubbing.scrubbed_disliked_ingredients) or 'none'}",
        f"- Cuisine preferences: {', '.join(preferences.cuisine_preferences) or 'any'}",
        f"- Daily calorie target: {preferences.calorie_target}",
        f"- Macronutrient targets: {macro_summary}",
        f"- Meals per day: {preferences.meals_per_day}, snacks: {preferences.snacks_per_day}",
        f"- Meal structure: {', '.join(preferences.meal_structure) or 'breakfast, lunch, dinner'}",
        f"- Preference history summary (scrubbed): {scrubbing.scrubbed_preference_history_summary or 'none'}",
    ]
    return "\n".join(lines)


def build_deterministic_initial_assessment(request: GenerateMealPlanRequest) -> dict[str, Any]:
    """Build a deterministic MealPlanStrategy from request targets and meal structure."""
    preferences = request.user_preferences
    meal_shares = compute_deterministic_meal_calorie_shares(preferences.meal_structure)
    macro_targets = preferences.macronutrient_targets
    if macro_targets is not None:
        macro_dict = {
            "protein": macro_targets.protein,
            "carbs": macro_targets.carbs,
            "fats": macro_targets.fats,
        }
    else:
        macro_dict = {
            "protein": max(20, min(400, round(preferences.calorie_target * 0.30 / 4))),
            "carbs": max(0, min(800, round(preferences.calorie_target * 0.40 / 4))),
            "fats": max(15, min(300, round(preferences.calorie_target * 0.30 / 9))),
        }
    return {
        "strategy_summary": (
            f"Deterministic {preferences.calorie_target} kcal/day plan distributed across "
            f"{len(preferences.meal_structure) or 3} meal slot(s) honoring all allergies "
            "and dietary preferences."
        ),
        "daily_calorie_target": preferences.calorie_target,
        "macronutrient_targets": macro_dict,
        "meal_calorie_shares": meal_shares,
        "nutritionist_guidance": (
            "Distribute calories across meals using the computed shares while strictly "
            "avoiding listed allergens and disliked ingredients."
        ),
    }


def normalize_initial_assessment_output(
    parsed: dict[str, Any],
    request: GenerateMealPlanRequest,
) -> dict[str, Any]:
    """Validate/default an LLM strategy output, falling back to request targets when needed."""
    deterministic = build_deterministic_initial_assessment(request)
    if not isinstance(parsed, dict):
        return deterministic
    daily_calorie_target = parsed.get("daily_calorie_target")
    if not isinstance(daily_calorie_target, (int, float)) or daily_calorie_target <= 0:
        daily_calorie_target = deterministic["daily_calorie_target"]
    macro_targets = parsed.get("macronutrient_targets")
    if not isinstance(macro_targets, dict):
        macro_targets = deterministic["macronutrient_targets"]
    meal_shares = parsed.get("meal_calorie_shares")
    if not isinstance(meal_shares, dict) or not meal_shares:
        meal_shares = deterministic["meal_calorie_shares"]
    strategy_summary = parsed.get("strategy_summary")
    if not isinstance(strategy_summary, str) or not strategy_summary.strip():
        strategy_summary = deterministic["strategy_summary"]
    nutritionist_guidance = parsed.get("nutritionist_guidance")
    if not isinstance(nutritionist_guidance, str):
        nutritionist_guidance = deterministic["nutritionist_guidance"]
    return {
        "strategy_summary": strategy_summary,
        "daily_calorie_target": int(daily_calorie_target),
        "macronutrient_targets": macro_targets,
        "meal_calorie_shares": meal_shares,
        "nutritionist_guidance": nutritionist_guidance,
    }


def run_initial_assessment_step(
    context: MealPlanPipelineContext,
) -> tuple[dict[str, Any], PipelineStepTrace]:
    """Step 1: analyze anonymized profile into a MealPlanStrategy."""
    step_name, slot_name, temperature, top_p = STEP_DEFINITIONS[0]
    slot = build_step_model_slot(context.llm_configuration, slot_name, temperature, top_p)
    messages = [
        {"role": "system", "content": STATIC_INITIAL_ASSESSMENT_SYSTEM_PROMPT},
        {
            "role": "user",
            "content": build_initial_assessment_user_prompt(context.request, context.scrubbing),
        },
    ]
    parsed, completion, fallback_used, _reason = invoke_sequential_step_llm(
        slot, messages, context.use_llm
    )
    output = normalize_initial_assessment_output(parsed or {}, context.request)
    trace = build_pipeline_step_trace(
        step_number=1,
        step_name=step_name,
        slot=slot,
        temperature=temperature,
        top_p=top_p,
        completion=completion,
        fallback_used=fallback_used,
        use_llm=context.use_llm,
        summary=output.get("strategy_summary", ""),
    )
    return output, trace


# ---------------------------------------------------------------------------
# Step 2: meal_structure
# ---------------------------------------------------------------------------

def build_meal_structure_user_prompt(strategy: dict[str, Any]) -> str:
    """Build the dynamic user prompt carrying the prior step's strategy output."""
    return (
        "MealPlanStrategy (prior step output):\n"
        f"{json.dumps(strategy, sort_keys=True, separators=(',', ':'))}"
    )


def build_deterministic_meal_structure(
    request: GenerateMealPlanRequest,
    strategy: dict[str, Any],
) -> dict[str, Any]:
    """Build deterministic day/slot skeletons from the strategy and request."""
    day_dates = compute_plan_day_dates(request.start_date, request.duration)
    meal_structure = request.user_preferences.meal_structure or ["breakfast", "lunch", "dinner"]
    shares = strategy.get("meal_calorie_shares", {})
    calorie_target = strategy.get(
        "daily_calorie_target", request.user_preferences.calorie_target
    )
    preferred_meal_times = request.user_preferences.preferred_meal_times
    days: list[dict[str, Any]] = []
    for day_date in day_dates:
        slots: list[dict[str, Any]] = []
        for slot_index, meal_type in enumerate(meal_structure):
            share = shares.get(meal_type, 1.0 / max(1, len(meal_structure)))
            slots.append(
                {
                    "slot_index": slot_index,
                    "meal_type": meal_type,
                    "scheduled_time": build_scheduled_time_for_day(
                        preferred_meal_times.get(meal_type, ""), day_date
                    ),
                    "target_calories": round(calorie_target * share),
                    "candidate_recipe_ids": [],
                }
            )
        days.append({"day_date": day_date, "slots": slots})
    return {"days": days}


def normalize_meal_structure_output(
    parsed: dict[str, Any],
    request: GenerateMealPlanRequest,
    strategy: dict[str, Any],
) -> dict[str, Any]:
    """Validate/default an LLM structure output against deterministic skeletons."""
    deterministic = build_deterministic_meal_structure(request, strategy)
    if not isinstance(parsed, dict):
        return deterministic
    raw_days = parsed.get("days")
    if not isinstance(raw_days, list) or not raw_days:
        return deterministic
    expected_day_dates = compute_plan_day_dates(request.start_date, request.duration)
    normalized_days: list[dict[str, Any]] = []
    for index, raw_day in enumerate(raw_days):
        if not isinstance(raw_day, dict):
            continue
        day_date = raw_day.get("day_date")
        if not isinstance(day_date, str) or not day_date.strip():
            day_date = expected_day_dates[index] if index < len(expected_day_dates) else ""
        raw_slots = raw_day.get("slots")
        if not isinstance(raw_slots, list) or not raw_slots:
            raw_slots = deterministic["days"][0]["slots"] if deterministic["days"] else []
        slots: list[dict[str, Any]] = []
        for slot_index, raw_slot in enumerate(raw_slots):
            if not isinstance(raw_slot, dict):
                continue
            meal_type = raw_slot.get("meal_type", "")
            if not isinstance(meal_type, str) or not meal_type.strip():
                meal_type = (
                    deterministic["days"][0]["slots"][slot_index]["meal_type"]
                    if deterministic["days"] and slot_index < len(deterministic["days"][0]["slots"])
                    else ""
                )
            target_calories = raw_slot.get("target_calories", 0)
            if not isinstance(target_calories, (int, float)):
                target_calories = 0
            candidate_ids = raw_slot.get("candidate_recipe_ids", [])
            if not isinstance(candidate_ids, list):
                candidate_ids = []
            slots.append(
                {
                    "slot_index": raw_slot.get("slot_index", slot_index)
                    if isinstance(raw_slot.get("slot_index"), int)
                    else slot_index,
                    "meal_type": meal_type,
                    "scheduled_time": raw_slot.get("scheduled_time", "")
                    if isinstance(raw_slot.get("scheduled_time"), str)
                    else "",
                    "target_calories": int(target_calories),
                    "candidate_recipe_ids": candidate_ids,
                }
            )
        normalized_days.append({"day_date": day_date, "slots": slots})
    if not normalized_days:
        return deterministic
    return {"days": normalized_days}


def run_meal_structure_step(
    context: MealPlanPipelineContext,
    strategy: dict[str, Any],
) -> tuple[dict[str, Any], PipelineStepTrace]:
    """Step 2: build day/slot skeletons consuming the prior strategy output."""
    step_name, slot_name, temperature, top_p = STEP_DEFINITIONS[1]
    slot = build_step_model_slot(context.llm_configuration, slot_name, temperature, top_p)
    messages = [
        {"role": "system", "content": STATIC_MEAL_STRUCTURE_SYSTEM_PROMPT},
        {
            "role": "user",
            "content": (
                "Duration: " + context.request.duration + "\n"
                "Start date: " + context.request.start_date + "\n"
                + build_meal_structure_user_prompt(strategy)
            ),
        },
    ]
    parsed, completion, fallback_used, _reason = invoke_sequential_step_llm(
        slot, messages, context.use_llm
    )
    output = normalize_meal_structure_output(parsed or {}, context.request, strategy)
    day_count = len(output.get("days", []))
    slot_count = sum(len(day.get("slots", [])) for day in output.get("days", []))
    trace = build_pipeline_step_trace(
        step_number=2,
        step_name=step_name,
        slot=slot,
        temperature=temperature,
        top_p=top_p,
        completion=completion,
        fallback_used=fallback_used,
        use_llm=context.use_llm,
        summary=f"Structured {day_count} day(s) with {slot_count} meal slot(s).",
    )
    return output, trace


# ---------------------------------------------------------------------------
# Step 3: recipe_grounding
# ---------------------------------------------------------------------------

def build_recipe_grounding_user_prompt(
    structure: dict[str, Any],
    retrieved_recipes: list[dict[str, Any]],
    preference_history_summary: str = "",
) -> str:
    """Build the dynamic prompt carrying slot skeletons, preference history, and RAG candidate recipes."""
    recipe_summaries = [
        {
            "id": recipe.get("id"),
            "title": recipe.get("title"),
            "meal": recipe.get("meal"),
            "dietary_tags": recipe.get("dietary_tags"),
            "allergens": recipe.get("allergens"),
        }
        for recipe in retrieved_recipes
    ]
    history_text = preference_history_summary.strip() or "none"
    return (
        "Slot skeletons (prior step output):\n"
        f"{json.dumps(structure, sort_keys=True, separators=(',', ':'))}\n"
        f"User preference history (scrubbed): {history_text}\n"
        "RAG candidate recipes:\n"
        f"{json.dumps(recipe_summaries, sort_keys=True, separators=(',', ':'))}"
    )


def build_deterministic_recipe_grounding(
    context: MealPlanPipelineContext,
    structure: dict[str, Any],
) -> dict[str, Any]:
    """Select safe recipes per slot deterministically, with weekly variation."""
    safe_recipes = collect_safe_candidate_recipes(context)
    used_recipe_ids: set[str] = set()
    days: list[dict[str, Any]] = []
    for day_index, day in enumerate(structure.get("days", [])):
        meals: list[dict[str, Any]] = []
        for slot in day.get("slots", []):
            meal_type = slot.get("meal_type", "")
            primary, alternatives = select_primary_and_alternative_recipes(
                context=context,
                safe_recipes=safe_recipes,
                meal_type=meal_type,
                day_index=day_index,
                used_recipe_ids=used_recipe_ids,
            )
            if primary is None:
                continue
            used_recipe_ids.add(primary.get("id"))
            meals.append(
                {
                    "slot_index": slot.get("slot_index", 0),
                    "meal_type": meal_type,
                    "recipe_id": primary.get("id"),
                    "title": primary.get("title", ""),
                    "servings": 1.0,
                    "alternatives": [
                        {
                            "recipe_id": alt.get("id"),
                            "title": alt.get("title", ""),
                            "servings": 1.0,
                        }
                        for alt in alternatives
                    ],
                }
            )
        days.append({"day_date": day.get("day_date", ""), "meals": meals})
    return {"days": days}


def normalize_recipe_grounding_output(
    parsed: dict[str, Any],
    context: MealPlanPipelineContext,
    structure: dict[str, Any],
) -> dict[str, Any]:
    """Validate/default an LLM grounding output; keep it if well-formed."""
    if not isinstance(parsed, dict):
        return build_deterministic_recipe_grounding(context, structure)
    raw_days = parsed.get("days")
    if not isinstance(raw_days, list) or not raw_days:
        return build_deterministic_recipe_grounding(context, structure)
    normalized_days: list[dict[str, Any]] = []
    for raw_day in raw_days:
        if not isinstance(raw_day, dict):
            continue
        raw_meals = raw_day.get("meals")
        if not isinstance(raw_meals, list):
            continue
        meals: list[dict[str, Any]] = []
        for raw_meal in raw_meals:
            if not isinstance(raw_meal, dict):
                continue
            recipe_id = raw_meal.get("recipe_id")
            if not isinstance(recipe_id, str) or not recipe_id.strip():
                continue
            servings = raw_meal.get("servings", 1.0)
            if not isinstance(servings, (int, float)) or servings <= 0:
                servings = 1.0
            raw_alternatives = raw_meal.get("alternatives", [])
            alternatives: list[dict[str, Any]] = []
            if isinstance(raw_alternatives, list):
                for raw_alt in raw_alternatives:
                    if not isinstance(raw_alt, dict):
                        continue
                    alt_recipe_id = raw_alt.get("recipe_id")
                    if not isinstance(alt_recipe_id, str) or not alt_recipe_id.strip():
                        continue
                    alt_servings = raw_alt.get("servings", 1.0)
                    if not isinstance(alt_servings, (int, float)) or alt_servings <= 0:
                        alt_servings = 1.0
                    alternatives.append(
                        {"recipe_id": alt_recipe_id, "servings": float(alt_servings)}
                    )
            meals.append(
                {
                    "slot_index": raw_meal.get("slot_index", 0)
                    if isinstance(raw_meal.get("slot_index"), int)
                    else 0,
                    "meal_type": raw_meal.get("meal_type", "")
                    if isinstance(raw_meal.get("meal_type"), str)
                    else "",
                    "recipe_id": recipe_id,
                    "servings": float(servings),
                    "alternatives": alternatives,
                }
            )
        normalized_days.append(
            {"day_date": raw_day.get("day_date", ""), "meals": meals}
        )
    if not normalized_days:
        return build_deterministic_recipe_grounding(context, structure)
    return {"days": normalized_days}


def run_recipe_grounding_step(
    context: MealPlanPipelineContext,
    structure: dict[str, Any],
) -> tuple[dict[str, Any], PipelineStepTrace]:
    """Step 3: ground slots into recipes consuming slots + RAG recipes."""
    step_name, slot_name, temperature, top_p = STEP_DEFINITIONS[2]
    slot = build_step_model_slot(context.llm_configuration, slot_name, temperature, top_p)
    messages = [
        {"role": "system", "content": STATIC_RECIPE_GROUNDING_SYSTEM_PROMPT},
        {
            "role": "user",
            "content": build_recipe_grounding_user_prompt(
                structure,
                context.retrieved_recipe_dicts,
                context.scrubbing.scrubbed_preference_history_summary,
            ),
        },
    ]
    parsed, completion, fallback_used, _reason = invoke_sequential_step_llm(
        slot, messages, context.use_llm
    )
    output = normalize_recipe_grounding_output(parsed or {}, context, structure)
    meal_count = sum(len(day.get("meals", [])) for day in output.get("days", []))
    trace = build_pipeline_step_trace(
        step_number=3,
        step_name=step_name,
        slot=slot,
        temperature=temperature,
        top_p=top_p,
        completion=completion,
        fallback_used=fallback_used,
        use_llm=context.use_llm,
        summary=f"Grounded {meal_count} meal(s) across {len(output.get('days', []))} day(s).",
    )
    return output, trace


# ---------------------------------------------------------------------------
# Materialization and Layer 3 guardrail
# ---------------------------------------------------------------------------

def build_meal_alternative_dict_from_recipe(
    recipe: dict[str, Any],
    servings: float,
) -> dict[str, Any]:
    """Build a grounded alternative meal dict backed by a real recipe entry."""
    return {
        "recipe_id": recipe.get("id", ""),
        "title": recipe.get("title", ""),
        "servings": float(servings or 1.0),
        "img": recipe.get("img", ""),
        "allergens": list(recipe.get("allergens", [])),
        "nutrition": {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
    }


def top_up_safe_alternatives_for_meal(
    recipe_id: str,
    meal_type: str,
    recipe_by_id: dict[str, dict[str, Any]],
    alternatives: list[dict[str, Any]],
    forbidden_terms: list[str],
) -> list[dict[str, Any]]:
    """Ensure up to MAX_ALTERNATIVES_PER_SLOT real, safe, distinct alternatives exist."""
    existing_alternative_ids = {
        alternative.get("recipe_id", "") for alternative in alternatives
    }
    excluded_ids = existing_alternative_ids | {recipe_id}
    safe_recipes = [
        recipe
        for recipe in recipe_by_id.values()
        if retrieved_recipe_is_safe(recipe, forbidden_terms)
    ]
    matching_meal_type_recipes = (
        prefer_recipes_matching_meal_type(safe_recipes, meal_type)
        if meal_type
        else safe_recipes
    )
    for candidate in matching_meal_type_recipes:
        if len(alternatives) >= MAX_ALTERNATIVES_PER_SLOT:
            break
        candidate_id = candidate.get("id", "")
        if not candidate_id or candidate_id in excluded_ids:
            continue
        if not str(candidate.get("title", "")).strip():
            continue
        alternatives.append(build_meal_alternative_dict_from_recipe(candidate, 1.0))
        excluded_ids.add(candidate_id)
    return alternatives


def build_full_meal_dict(
    meal_reference: dict[str, Any],
    recipe_by_id: dict[str, dict[str, Any]],
    scheduled_time: str,
    forbidden_terms: list[str] | None = None,
) -> dict[str, Any]:
    """Expand a grounding meal reference into a full meal dict from its recipe."""
    recipe_id = meal_reference.get("recipe_id", "")
    recipe = recipe_by_id.get(recipe_id)
    servings = float(meal_reference.get("servings", 1.0) or 1.0)
    meal_type = meal_reference.get("meal_type", recipe.get("meal", "") if recipe else "")

    alternatives: list[dict[str, Any]] = []
    included_alternative_ids: set[str] = set()
    for raw_alt in meal_reference.get("alternatives", []):
        alt_recipe_id = raw_alt.get("recipe_id", "")
        if not isinstance(alt_recipe_id, str) or not alt_recipe_id.strip():
            continue
        if alt_recipe_id == recipe_id or alt_recipe_id in included_alternative_ids:
            continue
        alt_recipe = recipe_by_id.get(alt_recipe_id)
        if alt_recipe is None:
            continue
        alt_title = alt_recipe.get("title", "")
        if not isinstance(alt_title, str) or not alt_title.strip():
            continue
        alternatives.append(
            build_meal_alternative_dict_from_recipe(
                alt_recipe,
                float(raw_alt.get("servings", 1.0) or 1.0),
            )
        )
        included_alternative_ids.add(alt_recipe_id)
    alternatives = top_up_safe_alternatives_for_meal(
        recipe_id=recipe_id,
        meal_type=meal_type,
        recipe_by_id=recipe_by_id,
        alternatives=alternatives,
        forbidden_terms=list(forbidden_terms or []),
    )

    if recipe is None:
        return {
            "slot_index": meal_reference.get("slot_index", 0),
            "meal_type": meal_reference.get("meal_type", ""),
            "scheduled_time": scheduled_time,
            "recipe_id": recipe_id,
            "title": meal_reference.get("title", recipe_id),
            "cuisine": "",
            "servings": servings,
            "time": 0,
            "difficulty_level": "",
            "summary": "",
            "dietary_tags": [],
            "allergens": [],
            "img": "",
            "ingredients": [],
            "preparation": [],
            "nutrition": {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
            "micronutrients": {},
            "alternatives": alternatives,
        }

    return {
        "slot_index": meal_reference.get("slot_index", 0),
        "meal_type": meal_reference.get("meal_type", recipe.get("meal", "")),
        "scheduled_time": scheduled_time,
        "recipe_id": recipe_id,
        "title": recipe.get("title", ""),
        "cuisine": recipe.get("cuisine", ""),
        "servings": servings,
        "time": recipe.get("time", 0),
        "difficulty_level": recipe.get("difficulty_level", ""),
        "summary": recipe.get("summary", ""),
        "dietary_tags": list(recipe.get("dietary_tags", [])),
        "allergens": list(recipe.get("allergens", [])),
        "img": recipe.get("img", ""),
        "ingredients": list(recipe.get("ingredients", [])),
        "preparation": list(recipe.get("preparation", [])),
        "nutrition": {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
        "micronutrients": {},
        "alternatives": alternatives,
    }


def select_unused_safe_replacement_recipe(
    safe_recipes: list[dict[str, Any]],
    meal_type: str,
    used_recipe_ids: set[str],
) -> dict[str, Any] | None:
    """Pick an unused safe recipe matching meal_type, falling back to any safe recipe."""
    meal_type_candidates = prefer_recipes_matching_meal_type(safe_recipes, meal_type)
    for recipe in meal_type_candidates:
        if recipe.get("id") not in used_recipe_ids:
            return recipe
    for recipe in safe_recipes:
        if recipe.get("id") not in used_recipe_ids:
            return recipe
    if meal_type_candidates:
        return meal_type_candidates[0]
    return safe_recipes[0] if safe_recipes else None


def materialize_grounded_meals_from_recipes(
    context: MealPlanPipelineContext,
    grounding: dict[str, Any],
    structure: dict[str, Any],
) -> list[dict[str, Any]]:
    """Expand grounding meal references into full meal dicts with scheduled times."""
    scheduled_time_by_key: dict[tuple[str, int], str] = {}
    for day in structure.get("days", []):
        for slot in day.get("slots", []):
            scheduled_time_by_key[(day.get("day_date", ""), slot.get("slot_index", 0))] = slot.get(
                "scheduled_time", ""
            )
    safe_recipes = collect_safe_candidate_recipes(context)
    used_recipe_ids: set[str] = set()
    days: list[dict[str, Any]] = []
    for day in grounding.get("days", []):
        day_date = day.get("day_date", "")
        meals: list[dict[str, Any]] = []
        for meal in day.get("meals", []):
            recipe_id = meal.get("recipe_id", "")
            effective_meal_reference = meal
            if recipe_id not in context.recipe_by_id:
                replacement = select_unused_safe_replacement_recipe(
                    safe_recipes=safe_recipes,
                    meal_type=meal.get("meal_type", ""),
                    used_recipe_ids=used_recipe_ids,
                )
                if replacement is None:
                    continue
                effective_meal_reference = {**meal, "recipe_id": replacement.get("id", "")}
                context.guardrail_replacements += 1
            primary_recipe_id = effective_meal_reference.get("recipe_id", "")
            if primary_recipe_id:
                used_recipe_ids.add(primary_recipe_id)
            meals.append(
                build_full_meal_dict(
                    effective_meal_reference,
                    context.recipe_by_id,
                    scheduled_time_by_key.get((day_date, meal.get("slot_index", 0)), ""),
                    forbidden_terms=context.scrubbing.forbidden_terms,
                )
            )
        days.append({"day_date": day_date, "meals": meals})
    return days


def rebuild_meal_from_replacement(
    meal: dict[str, Any],
    replacement: dict[str, Any],
) -> None:
    """Replace a forbidden meal's recipe fields with a safe replacement recipe."""
    meal["recipe_id"] = replacement["id"]
    meal["title"] = replacement.get("title", "")
    meal["cuisine"] = replacement.get("cuisine", "")
    meal["time"] = replacement.get("time", 0)
    meal["difficulty_level"] = replacement.get("difficulty_level", "")
    meal["summary"] = replacement.get("summary", "")
    meal["dietary_tags"] = list(replacement.get("dietary_tags", []))
    meal["allergens"] = list(replacement.get("allergens", []))
    meal["img"] = replacement.get("img", "")
    meal["ingredients"] = list(replacement.get("ingredients", []))
    meal["preparation"] = list(replacement.get("preparation", []))
    meal["nutrition"] = {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0}
    meal["micronutrients"] = {}


def select_safe_replacement_recipe(
    meal: dict[str, Any],
    safe_recipes: list[dict[str, Any]],
) -> dict[str, Any] | None:
    """Pick a safe replacement recipe matching the meal type, different from current."""
    if not safe_recipes:
        return None
    candidates = prefer_recipes_matching_meal_type(safe_recipes, meal.get("meal_type", ""))
    current_recipe_id = meal.get("recipe_id", "")
    for recipe in candidates:
        if recipe.get("id") != current_recipe_id:
            return recipe
    return candidates[0]


def filter_distinct_meal_alternatives(
    alternatives: list[dict[str, Any]],
    primary_recipe_id: str,
    primary_title: str,
) -> list[dict[str, Any]]:
    """Remove alternatives matching the primary meal and deduplicate by recipe_id."""
    normalized_primary_title = (primary_title or "").strip().lower()
    filtered_alternatives: list[dict[str, Any]] = []
    seen_recipe_ids: set[str] = set()
    for alternative in alternatives:
        alternative_recipe_id = alternative.get("recipe_id", "")
        if alternative_recipe_id == primary_recipe_id:
            continue
        if alternative_recipe_id in seen_recipe_ids:
            continue
        alternative_title = str(alternative.get("title", "")).strip().lower()
        if normalized_primary_title and alternative_title == normalized_primary_title:
            continue
        filtered_alternatives.append(alternative)
        seen_recipe_ids.add(alternative_recipe_id)
    return filtered_alternatives


def top_up_safe_alternatives_for_guardrailed_meal(
    meal: dict[str, Any],
    context: MealPlanPipelineContext,
    alternatives: list[dict[str, Any]],
) -> list[dict[str, Any]]:
    """Top up a guardrailed meal's alternatives from safe same-meal-type recipes."""
    meal_type = meal.get("meal_type", "")
    primary_recipe_id = meal.get("recipe_id", "")
    excluded_recipe_ids = {primary_recipe_id}
    excluded_titles: set[str] = set()
    primary_title = str(meal.get("title", "")).strip().lower()
    if primary_title:
        excluded_titles.add(primary_title)
    for alternative in alternatives:
        excluded_recipe_ids.add(alternative.get("recipe_id", ""))
        alternative_title = str(alternative.get("title", "")).strip().lower()
        if alternative_title:
            excluded_titles.add(alternative_title)
    safe_matching_recipes = [
        recipe
        for recipe in context.recipe_by_id.values()
        if (not meal_type or recipe.get("meal") == meal_type)
        and retrieved_recipe_is_safe(recipe, context.scrubbing.forbidden_terms)
    ]
    topped_up_alternatives = list(alternatives)
    for candidate in safe_matching_recipes:
        if len(topped_up_alternatives) >= MAX_ALTERNATIVES_PER_SLOT:
            break
        candidate_id = candidate.get("id", "")
        candidate_title = str(candidate.get("title", "")).strip()
        if not candidate_id or candidate_id in excluded_recipe_ids:
            continue
        if not candidate_title or candidate_title.lower() in excluded_titles:
            continue
        topped_up_alternatives.append(
            build_meal_alternative_dict_from_recipe(candidate, 1.0)
        )
        excluded_recipe_ids.add(candidate_id)
        excluded_titles.add(candidate_title.lower())
    return topped_up_alternatives


def apply_layer3_guardrail_to_days(
    days: list[dict[str, Any]],
    context: MealPlanPipelineContext,
) -> tuple[list[dict[str, Any]], int]:
    """Deterministically replace forbidden meals and filter unsafe alternatives."""
    safe_recipes = collect_safe_candidate_recipes(context)
    allergen_only_terms = collect_allergen_forbidden_terms(
        list(context.request.user_preferences.allergies or [])
    )
    allergen_safe_recipes = select_safe_candidate_recipe_dicts(
        list(context.recipe_by_id.values()),
        allergen_only_terms,
    )
    replacements = 0
    for day in days:
        for meal in day.get("meals", []):
            if meal_is_forbidden_by_guardrail(meal, context.scrubbing.forbidden_terms) is not None:
                replacement = select_safe_replacement_recipe(meal, safe_recipes)
                if replacement is None:
                    replacement = select_safe_replacement_recipe(meal, allergen_safe_recipes)
                if replacement is not None:
                    rebuild_meal_from_replacement(meal, replacement)
                    replacements += 1
                elif meal_is_forbidden_by_guardrail(meal, allergen_only_terms) is not None:
                    raise ValueError(
                        "No allergen-safe recipes available matching your stated allergies."
                    )
            safe_alternatives = [
                alt
                for alt in meal.get("alternatives", [])
                if retrieved_recipe_is_safe(
                    context.recipe_by_id.get(alt.get("recipe_id", ""), {}),
                    context.scrubbing.forbidden_terms,
                )
            ]
            distinct_alternatives = filter_distinct_meal_alternatives(
                safe_alternatives,
                primary_recipe_id=meal.get("recipe_id", ""),
                primary_title=meal.get("title", ""),
            )
            meal["alternatives"] = top_up_safe_alternatives_for_guardrailed_meal(
                meal, context, distinct_alternatives
            )
    return days, replacements


# ---------------------------------------------------------------------------
# Step 4: nutritional_analysis (authoritative function calling)
# ---------------------------------------------------------------------------

def build_nutritional_analysis_user_prompt(days: list[dict[str, Any]]) -> str:
    """Build the dynamic prompt carrying grounded meals for the analysis step."""
    meal_summaries = []
    for day in days:
        for meal in day.get("meals", []):
            meal_summaries.append(
                {
                    "day_date": day.get("day_date", ""),
                    "slot_index": meal.get("slot_index"),
                    "meal_type": meal.get("meal_type"),
                    "recipe_id": meal.get("recipe_id"),
                    "title": meal.get("title"),
                    "servings": meal.get("servings"),
                }
            )
    return (
        "Grounded meals (prior step output):\n"
        f"{json.dumps(meal_summaries, sort_keys=True, separators=(',', ':'))}"
    )


def build_calculate_nutrition_request_for_recipe(
    recipe: dict[str, Any],
    meal_servings: float,
    ingredient_catalog: list[Any],
    allow_llm_orchestration: bool,
) -> CalculateNutritionRequest | None:
    """Build a calculate_nutrition request, scaling ingredient quantities to meal servings."""
    recipe_servings = float(recipe.get("servings", 1.0) or 1.0)
    scale_factor = (float(meal_servings) / recipe_servings) if recipe_servings > 0 else 1.0
    ingredients: list[NutritionIngredientInput] = []
    for raw_ingredient in recipe.get("ingredients", []):
        if not isinstance(raw_ingredient, dict):
            continue
        ingredient_name = raw_ingredient.get("name")
        ingredient_quantity = raw_ingredient.get("quantity")
        if not ingredient_name or not isinstance(ingredient_quantity, (int, float)):
            continue
        if float(ingredient_quantity) <= 0:
            continue
        try:
            canonical_unit = normalize_and_validate_canonical_nutrition_unit(
                raw_ingredient.get("unit", "gram")
            )
        except ValueError:
            continue
        ingredients.append(
            NutritionIngredientInput(
                id=raw_ingredient.get("id"),
                name=str(ingredient_name),
                quantity=float(ingredient_quantity) * scale_factor,
                unit=canonical_unit,
            )
        )
    if not ingredients:
        return None
    return CalculateNutritionRequest(
        ingredients=ingredients,
        servings=float(meal_servings),
        ingredient_catalog=list(ingredient_catalog),
        allow_llm_orchestration=allow_llm_orchestration,
    )


def build_empty_nutrition_result() -> dict[str, Any]:
    """Return a zeroed authoritative nutrition result for unmatched recipes."""
    return {
        "per_serving": {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
        "total": {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
        "micronutrients": {},
        "allergens": [],
    }


def compute_nutrition_from_recipe(
    context: MealPlanPipelineContext,
    recipe: dict[str, Any],
    meal_servings: float,
    allow_llm_orchestration: bool | None = None,
) -> dict[str, Any]:
    """Run calculate_nutrition for a recipe and return authoritative per-serving/total values."""
    effective_allow_llm_orchestration = (
        context.allow_nutrition_orchestration
        if allow_llm_orchestration is None
        else allow_llm_orchestration
    )
    calc_request = build_calculate_nutrition_request_for_recipe(
        recipe=recipe,
        meal_servings=meal_servings,
        ingredient_catalog=context.request.ingredient_catalog,
        allow_llm_orchestration=effective_allow_llm_orchestration,
    )
    if calc_request is None:
        return build_empty_nutrition_result()
    try:
        response = run_nutrition_function_calling(
            calc_request, config=context.llm_configuration
        )
    except NutritionToolError:
        return build_empty_nutrition_result()
    return {
        "per_serving": {
            "calories": response.per_serving.calories,
            "carbs": response.per_serving.carbs,
            "protein": response.per_serving.protein,
            "fats": response.per_serving.fats,
        },
        "total": {
            "calories": response.total.calories,
            "carbs": response.total.carbs,
            "protein": response.total.protein,
            "fats": response.total.fats,
        },
        "micronutrients": dict(response.per_serving_micronutrients),
        "allergens": list(response.allergens),
    }


def compute_nutrition_for_recipe_servings(
    context: MealPlanPipelineContext,
    recipe_id: str,
    meal_servings: float,
    allow_llm_orchestration: bool | None = None,
) -> dict[str, Any]:
    """Compute authoritative nutrition with in-memory (recipe_id, servings) deduplication."""
    cache_key = (recipe_id, round(float(meal_servings), 4))
    if cache_key in context.nutrition_dedup_cache:
        return context.nutrition_dedup_cache[cache_key]
    recipe = context.recipe_by_id.get(recipe_id)
    if recipe is None:
        result = build_empty_nutrition_result()
    else:
        result = compute_nutrition_from_recipe(
            context,
            recipe,
            meal_servings,
            allow_llm_orchestration=allow_llm_orchestration,
        )
    context.nutrition_dedup_cache[cache_key] = result
    return result


def apply_nutrition_to_meal(
    meal: dict[str, Any],
    nutrition_result: dict[str, Any],
) -> None:
    """Write authoritative nutrition onto a meal, preferring authoritative allergens."""
    meal["nutrition"] = nutrition_result["per_serving"]
    meal["micronutrients"] = nutrition_result["micronutrients"]
    authoritative_allergens = nutrition_result.get("allergens", [])
    meal["allergens"] = authoritative_allergens or meal.get("allergens", [])


def apply_nutrition_to_alternative(
    alternative: dict[str, Any],
    nutrition_result: dict[str, Any],
) -> None:
    """Write authoritative nutrition onto an alternative meal."""
    alternative["nutrition"] = nutrition_result["per_serving"]
    authoritative_allergens = nutrition_result.get("allergens", [])
    alternative["allergens"] = authoritative_allergens or alternative.get("allergens", [])


def aggregate_day_totals(day: dict[str, Any]) -> dict[str, float]:
    """Sum per-serving nutrition scaled by servings across a day's meals."""
    totals = {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0}
    for meal in day.get("meals", []):
        nutrition = meal.get("nutrition", {})
        servings = float(meal.get("servings", 1.0) or 1.0)
        for macro in totals:
            totals[macro] += float(nutrition.get(macro, 0.0)) * servings
    return totals


def compute_authoritative_nutrition_for_days(
    context: MealPlanPipelineContext,
    days: list[dict[str, Any]],
) -> list[dict[str, Any]]:
    """Run calculate_nutrition deterministically for every meal/alternative, then aggregate totals.

    Weekly plans can contain 35+ meals/alternatives; forcing the direct deterministic tool
    path avoids sequential LLM calls per item during Step 4.
    """
    for day in days:
        for meal in day.get("meals", []):
            meal_result = compute_nutrition_for_recipe_servings(
                context,
                meal.get("recipe_id", ""),
                meal.get("servings", 1.0),
                allow_llm_orchestration=False,
            )
            apply_nutrition_to_meal(meal, meal_result)
            for alternative in meal.get("alternatives", []):
                alt_result = compute_nutrition_for_recipe_servings(
                    context,
                    alternative.get("recipe_id", ""),
                    alternative.get("servings", 1.0),
                    allow_llm_orchestration=False,
                )
                apply_nutrition_to_alternative(alternative, alt_result)
        day["daily_totals"] = aggregate_day_totals(day)
    return days


def run_nutritional_analysis_step(
    context: MealPlanPipelineContext,
    grounded_days: list[dict[str, Any]],
) -> tuple[dict[str, Any], PipelineStepTrace]:
    """Step 4: summarize analysis via LLM and compute authoritative nutrition via tools."""
    step_name, slot_name, temperature, top_p = STEP_DEFINITIONS[3]
    slot = build_step_model_slot(context.llm_configuration, slot_name, temperature, top_p)
    messages = [
        {"role": "system", "content": STATIC_NUTRITIONAL_ANALYSIS_SYSTEM_PROMPT},
        {"role": "user", "content": build_nutritional_analysis_user_prompt(grounded_days)},
    ]
    _parsed, completion, fallback_used, _reason = invoke_sequential_step_llm(
        slot, messages, context.use_llm
    )
    analyzed_days = compute_authoritative_nutrition_for_days(context, grounded_days)
    meal_count = sum(len(day.get("meals", [])) for day in analyzed_days)
    trace = build_pipeline_step_trace(
        step_number=4,
        step_name=step_name,
        slot=slot,
        temperature=temperature,
        top_p=top_p,
        completion=completion,
        fallback_used=fallback_used,
        use_llm=context.use_llm,
        summary=f"Computed authoritative nutrition for {meal_count} meal(s).",
    )
    return {"days": analyzed_days}, trace


# ---------------------------------------------------------------------------
# Step 5: refinement
# ---------------------------------------------------------------------------

def build_refinement_user_prompt(
    days: list[dict[str, Any]],
    calorie_target: float,
) -> str:
    """Build the dynamic prompt carrying each day's totals and calorie deviation."""
    day_summaries = []
    for day in days:
        day_totals = day.get("daily_totals", {})
        day_calories = float(day_totals.get("calories", 0.0))
        deviation = compute_calorie_deviation_percentage(day_calories, calorie_target)
        day_summaries.append(
            {
                "day_date": day.get("day_date", ""),
                "total_calories": day_calories,
                "calorie_target": calorie_target,
                "calorie_deviation_pct": round(deviation, 1),
            }
        )
    return (
        "Daily totals vs calorie target (prior step output):\n"
        f"{json.dumps(day_summaries, sort_keys=True, separators=(',', ':'))}"
    )


def recompute_nutrition_for_day(
    context: MealPlanPipelineContext,
    day: dict[str, Any],
) -> None:
    """Re-run deterministic calculate_nutrition for a day after serving adjustments."""
    for meal in day.get("meals", []):
        meal_result = compute_nutrition_for_recipe_servings(
            context,
            meal.get("recipe_id", ""),
            meal.get("servings", 1.0),
            allow_llm_orchestration=False,
        )
        apply_nutrition_to_meal(meal, meal_result)
        for alternative in meal.get("alternatives", []):
            alt_result = compute_nutrition_for_recipe_servings(
                context,
                alternative.get("recipe_id", ""),
                alternative.get("servings", 1.0),
                allow_llm_orchestration=False,
            )
            apply_nutrition_to_alternative(alternative, alt_result)
    day["daily_totals"] = aggregate_day_totals(day)


def apply_deterministic_serving_refinement(
    context: MealPlanPipelineContext,
    days: list[dict[str, Any]],
) -> list[dict[str, Any]]:
    """Adjust servings toward the calorie target when a day deviates beyond 8%."""
    calorie_target = float(context.request.user_preferences.calorie_target)
    refined_days: list[dict[str, Any]] = []
    for day in days:
        day_calories = float(day.get("daily_totals", {}).get("calories", 0.0))
        deviation = compute_calorie_deviation_percentage(day_calories, calorie_target)
        was_refined = False
        if abs(deviation) > REFINEMENT_CALORIE_DEVIATION_TOLERANCE * 100.0 and day_calories > 0:
            scale = calorie_target / day_calories
            for meal in day.get("meals", []):
                meal["servings"] = round_servings_to_nearest_quarter(
                    clamp_servings(float(meal.get("servings", 1.0) or 1.0) * scale)
                )
            recompute_nutrition_for_day(context, day)
            day_calories = float(day.get("daily_totals", {}).get("calories", 0.0))
            deviation = compute_calorie_deviation_percentage(day_calories, calorie_target)
            was_refined = True
        day["calorie_deviation_pct"] = round(deviation, 1)
        day["was_refined"] = was_refined
        refined_days.append(day)
    return refined_days


def run_refinement_step(
    context: MealPlanPipelineContext,
    analyzed_days: list[dict[str, Any]],
) -> tuple[dict[str, Any], PipelineStepTrace]:
    """Step 5: compare totals vs target and deterministically refine servings."""
    step_name, slot_name, temperature, top_p = STEP_DEFINITIONS[4]
    slot = build_step_model_slot(context.llm_configuration, slot_name, temperature, top_p)
    calorie_target = float(context.request.user_preferences.calorie_target)
    messages = [
        {"role": "system", "content": STATIC_REFINEMENT_SYSTEM_PROMPT},
        {
            "role": "user",
            "content": build_refinement_user_prompt(analyzed_days, calorie_target),
        },
    ]
    _parsed, completion, fallback_used, _reason = invoke_sequential_step_llm(
        slot, messages, context.use_llm
    )
    refined_days = apply_deterministic_serving_refinement(context, analyzed_days)
    refined_count = sum(1 for day in refined_days if day.get("was_refined"))
    trace = build_pipeline_step_trace(
        step_number=5,
        step_name=step_name,
        slot=slot,
        temperature=temperature,
        top_p=top_p,
        completion=completion,
        fallback_used=fallback_used,
        use_llm=context.use_llm,
        summary=f"Refined {refined_count} day(s) to within 8% of the calorie target.",
    )
    return {"days": refined_days}, trace


# ---------------------------------------------------------------------------
# Response assembly
# ---------------------------------------------------------------------------

def build_generated_meal_alternative_model(
    alternative: dict[str, Any],
) -> GeneratedMealAlternative:
    """Convert an alternative meal dict into its camelCase response model."""
    return GeneratedMealAlternative(
        recipe_id=alternative.get("recipe_id", ""),
        title=alternative.get("title", ""),
        servings=float(alternative.get("servings", 1.0) or 1.0),
        nutrition=NutritionValues.model_validate(
            alternative.get(
                "nutrition",
                {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
            )
        ),
        allergens=list(alternative.get("allergens", [])),
        img=alternative.get("img", ""),
    )


def build_generated_meal_slot_model(meal: dict[str, Any]) -> GeneratedMealSlot:
    """Convert a meal dict into its camelCase response model."""
    distinct_alternatives = filter_distinct_meal_alternatives(
        list(meal.get("alternatives", [])),
        primary_recipe_id=meal.get("recipe_id", ""),
        primary_title=meal.get("title", ""),
    )
    return GeneratedMealSlot(
        slot_index=int(meal.get("slot_index", 0)),
        meal_type=meal.get("meal_type", ""),
        scheduled_time=meal.get("scheduled_time", ""),
        recipe_id=meal.get("recipe_id", ""),
        title=meal.get("title", ""),
        cuisine=meal.get("cuisine", ""),
        servings=float(meal.get("servings", 1.0) or 1.0),
        time=int(meal.get("time", 0)),
        difficulty_level=meal.get("difficulty_level", ""),
        summary=meal.get("summary", ""),
        dietary_tags=list(meal.get("dietary_tags", [])),
        allergens=list(meal.get("allergens", [])),
        img=meal.get("img", ""),
        ingredients=[
            GeneratedMealIngredient(**ingredient)
            for ingredient in meal.get("ingredients", [])
            if isinstance(ingredient, dict)
        ],
        preparation=[
            GeneratedMealPreparationStep(**step)
            for step in meal.get("preparation", [])
            if isinstance(step, dict)
        ],
        nutrition=NutritionValues.model_validate(
            meal.get(
                "nutrition",
                {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
            )
        ),
        micronutrients=dict(meal.get("micronutrients", {})),
        alternatives=[
            build_generated_meal_alternative_model(alternative)
            for alternative in distinct_alternatives
        ],
    )


def build_generated_meal_day_model(day: dict[str, Any]) -> GeneratedMealDay:
    """Convert a day dict into its camelCase response model."""
    return GeneratedMealDay(
        day_date=day.get("day_date", ""),
        meals=[build_generated_meal_slot_model(meal) for meal in day.get("meals", [])],
        daily_totals=NutritionValues.model_validate(
            day.get(
                "daily_totals",
                {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
            )
        ),
        calorie_deviation_pct=float(day.get("calorie_deviation_pct", 0.0)),
        was_refined=bool(day.get("was_refined", False)),
    )


def build_fallback_reason(
    context: MealPlanPipelineContext,
    any_step_fell_back: bool,
) -> str | None:
    """Build a sanitized top-level fallback reason without leaking secrets or PII."""
    if not context.use_llm:
        return "AI processing was disabled or no LLM provider was configured; used deterministic meal planning."
    if any_step_fell_back:
        return "One or more LLM steps fell back to deterministic planning."
    return None


def generate_sequential_meal_plan(
    request: GenerateMealPlanRequest,
    llm_configuration: DualModelNutritionLLMConfiguration | None = None,
) -> GenerateMealPlanResponse:
    """Run the 5-step sequential meal planner and return a complete camelCase response."""
    context = build_pipeline_context(request, llm_configuration)

    strategy_output, step1_trace = run_initial_assessment_step(context)
    structure_output, step2_trace = run_meal_structure_step(context, strategy_output)
    grounding_output, step3_trace = run_recipe_grounding_step(context, structure_output)

    materialized_days = materialize_grounded_meals_from_recipes(
        context, grounding_output, structure_output
    )
    materialized_days, guardrail_replacements = apply_layer3_guardrail_to_days(
        materialized_days, context
    )
    context.guardrail_replacements += guardrail_replacements

    analyzed_output, step4_trace = run_nutritional_analysis_step(context, materialized_days)
    refined_output, step5_trace = run_refinement_step(context, analyzed_output["days"])

    pipeline_steps = [step1_trace, step2_trace, step3_trace, step4_trace, step5_trace]
    any_step_fell_back = any(trace.fallback_used for trace in pipeline_steps)

    return GenerateMealPlanResponse(
        duration=request.duration,
        start_date=request.start_date,
        end_date=compute_plan_end_date(request.start_date, request.duration),
        strategy_summary=strategy_output.get("strategy_summary", ""),
        days=[build_generated_meal_day_model(day) for day in refined_output["days"]],
        pipeline_steps=pipeline_steps,
        guardrail_replacements=context.guardrail_replacements,
        fallback_used=(not context.use_llm) or any_step_fell_back,
        fallback_reason=build_fallback_reason(context, any_step_fell_back),
        enhanced_metrics=None,
    )


# ---------------------------------------------------------------------------
# Single-meal regeneration (steps 3 -> 4 -> 5 for one slot)
# ---------------------------------------------------------------------------

def build_regeneration_context(
    request: RegenerateMealRequest,
    llm_configuration: DualModelNutritionLLMConfiguration | None,
) -> MealPlanPipelineContext:
    """Build a minimal pipeline context for single-meal regeneration."""
    llm_config = resolve_llm_configuration(llm_configuration)
    scrubbing = scrub_meal_plan_free_text_fields(
        medical_conditions=request.user_profile.medical_conditions,
        disliked_ingredients=request.user_preferences.disliked_ingredients,
        preference_history_summary="",
        allergies=request.user_preferences.allergies,
        dietary_preferences=request.user_preferences.dietary_preferences,
    )
    use_llm = determine_llm_availability(request.user_profile.allow_ai_processing, llm_config)
    allow_nutrition_orchestration = (
        use_llm and llm_config.analysis_slot.is_ready_for_outbound_inference()
    )
    retrieved_recipe_dicts = [recipe.model_dump() for recipe in request.retrieved_recipes]
    return MealPlanPipelineContext(
        request=request,
        llm_configuration=llm_config,
        scrubbing=scrubbing,
        use_llm=use_llm,
        allow_nutrition_orchestration=allow_nutrition_orchestration,
        retrieved_recipe_dicts=retrieved_recipe_dicts,
        recipe_by_id={recipe["id"]: recipe for recipe in retrieved_recipe_dicts},
    )


def refine_single_meal_servings(
    context: MealPlanPipelineContext,
    meal: dict[str, Any],
    target_calories: float,
) -> dict[str, Any]:
    """Scale a single meal's servings toward target_calories and recalculate nutrition."""
    nutrition_result = compute_nutrition_for_recipe_servings(
        context, meal.get("recipe_id", ""), meal.get("servings", 1.0)
    )
    apply_nutrition_to_meal(meal, nutrition_result)
    per_serving_calories = float(meal.get("nutrition", {}).get("calories", 0.0))
    current_servings = float(meal.get("servings", 1.0) or 1.0)
    if per_serving_calories > 0 and target_calories > 0:
        deviation = compute_calorie_deviation_percentage(
            per_serving_calories * current_servings, target_calories
        )
        if abs(deviation) > REFINEMENT_CALORIE_DEVIATION_TOLERANCE * 100.0:
            scale = target_calories / (per_serving_calories * current_servings)
            meal["servings"] = round_servings_to_nearest_quarter(
                clamp_servings(current_servings * scale)
            )
            nutrition_result = compute_nutrition_for_recipe_servings(
                context, meal.get("recipe_id", ""), meal.get("servings", 1.0)
            )
            apply_nutrition_to_meal(meal, nutrition_result)
    return meal


def regenerate_single_meal_in_plan(
    request: RegenerateMealRequest,
    llm_configuration: DualModelNutritionLLMConfiguration | None = None,
) -> GeneratedMealSlot:
    """Regenerate one meal slot, excluding excluded_recipe_ids unless no safe candidate exists."""
    context = build_regeneration_context(request, llm_configuration)

    safe_recipes = collect_safe_candidate_recipes(
        context, excluded_recipe_ids=request.excluded_recipe_ids
    )
    if not safe_recipes:
        safe_recipes = collect_safe_candidate_recipes(context, excluded_recipe_ids=[])
    safe_recipes = prefer_recipes_matching_meal_type(safe_recipes, request.meal_type)
    if not safe_recipes:
        safe_recipes = context.retrieved_recipe_dicts[:1]

    primary = safe_recipes[0]
    meal = build_full_meal_dict(
        {
            "slot_index": request.slot_index,
            "meal_type": request.meal_type,
            "recipe_id": primary["id"],
            "servings": 1.0,
            "alternatives": [],
        },
        context.recipe_by_id,
        request.scheduled_time,
        forbidden_terms=context.scrubbing.forbidden_terms,
    )
    meal = refine_single_meal_servings(context, meal, float(request.target_calories))
    return build_generated_meal_slot_model(meal)
