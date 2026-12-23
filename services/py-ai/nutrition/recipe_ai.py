"""Slice 2C Recipe AI: RAG-augmented custom recipe generation and ingredient substitution.

Both flows use static-first prompting (ADR-0008) on Slot 1 (`recipe_slot`), Layer 1 PII
scrubbing + forbidden-term extraction, a fail-closed Layer 3 allergen guardrail, and
authoritative nutrition math exclusively through Slice 2A's `run_nutrition_function_calling`
(`calculate_nutrition`). Deterministic offline fallbacks perform zero outbound HTTP calls.
"""

import json
import logging
import re
from concurrent.futures import ThreadPoolExecutor
from typing import Any

from pipeline.layer1_scispacy_extractor import scrub_residual_pii_from_free_text
from pipeline.layer3_llama_validator import find_matching_forbidden_term
from pydantic import BaseModel
from schemas.nutrition_schemas import (
    CalculateNutritionRequest,
    GeneratedMealIngredient,
    GeneratedMealPreparationStep,
    GeneratedRecipe,
    GenerateRecipeRequest,
    GenerateRecipeResponse,
    IngredientSubstitute,
    LLMCallUsage,
    NutritionDeltaValues,
    NutritionIngredientInput,
    NutritionValues,
    SubstituteIngredientRequest,
    SubstituteIngredientResponse,
    normalize_and_validate_canonical_nutrition_unit,
)

from nutrition.allergen_guardrails import (
    collect_allergen_forbidden_terms,
    meal_is_forbidden_by_guardrail,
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
from nutrition.tools import (
    NutritionToolError,
    find_matching_catalog_entry_for_ingredient,
    normalize_ingredient_label_for_matching,
)

DETERMINISTIC_RECIPE_GENERATOR_MODEL_NAME: str = "deterministic-recipe-generator"
DETERMINISTIC_INGREDIENT_SUBSTITUTER_MODEL_NAME: str = "deterministic-ingredient-substituter"

RECIPE_GENERATION_TEMPERATURE: float = 1.0
RECIPE_GENERATION_TOP_P: float = 0.95
INGREDIENT_SUBSTITUTION_TEMPERATURE: float = 0.6
INGREDIENT_SUBSTITUTION_TOP_P: float = 0.9
MAXIMUM_SUBSTITUTES_PER_REQUEST: int = 3

logger = logging.getLogger(__name__)

_CODE_FENCE_PATTERN = re.compile(r"^```(?:json)?\s*|\s*```$", re.IGNORECASE | re.MULTILINE)

STATIC_RECIPE_GENERATION_SYSTEM_PROMPT: str = (
    "You are NutriSync's custom recipe generator. Use the retrieved RAG recipes as "
    "inspiration, never copy forbidden ingredients, and return strict JSON only with keys "
    "\"recipe\" (one complete recipe object) and \"variations\" (array of variation recipe "
    "objects). Each recipe must contain: title, cuisine, meal, servings, ingredients (array "
    "of {id, name, quantity, unit} using gram or milliliter), summary, time, difficulty_level, "
    "dietary_tags, allergens, source set to \"ai-generated\", img, and preparation (array of "
    "{step, description, ingredients}). Never output PII, emails, phone numbers, or markdown. "
    "Few-shot example output: {\"recipe\": {\"title\": \"Lemon Herb Chickpea Bowl\", "
    "\"cuisine\": \"Mediterranean\", \"meal\": \"lunch\", \"servings\": 2, "
    "\"ingredients\": [{\"id\": \"ing-chickpea\", \"name\": \"chickpea\", \"quantity\": 200, "
    "\"unit\": \"gram\"}], \"summary\": \"Bright protein-rich bowl.\", \"time\": 25, "
    "\"difficulty_level\": \"easy\", \"dietary_tags\": [\"vegetarian\"], \"allergens\": [], "
    "\"source\": \"ai-generated\", \"img\": \"\", \"preparation\": [{\"step\": \"1\", "
    "\"description\": \"Toss and serve.\", \"ingredients\": [\"chickpea\"]}]}, "
    "\"variations\": []}."
)

STATIC_INGREDIENT_SUBSTITUTION_SYSTEM_PROMPT: str = (
    "You are NutriSync's ingredient substitution assistant. Propose 1 to 3 safe substitutes "
    "for the target ingredient, preferring available pantry ingredients and respecting all "
    "allergies, dietary preferences, and disliked ingredients. Return strict JSON only with "
    "key \"substitutes\": an array of {name, quantity, unit, reason} objects. Never output "
    "PII or markdown. Few-shot example output: {\"substitutes\": [{\"name\": \"olive oil\", "
    "\"quantity\": 15, \"unit\": \"milliliter\", \"reason\": \"Matches your pantry and the "
    "original unit.\"}]}."
)


# ---------------------------------------------------------------------------
# Shared small helpers
# ---------------------------------------------------------------------------

def resolve_recipe_llm_configuration(
    llm_configuration: DualModelNutritionLLMConfiguration | None,
) -> DualModelNutritionLLMConfiguration:
    """Return the supplied configuration or load one from the environment."""
    if llm_configuration is not None:
        return llm_configuration
    return DualModelNutritionLLMConfiguration.from_environment()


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


def log_unparseable_llm_json_warning(
    completion: LLMChatCompletionResult,
    slot: NutritionLLMModelSlot,
    flow_name: str,
) -> None:
    """Log a sanitized warning with only model, finish_reason, and content_length."""
    content_length = len(completion.content) if completion.content else 0
    model_name = completion.model or slot.model
    logger.warning(
        "Unparseable JSON from %s: model=%r finish_reason=%r content_length=%d",
        flow_name,
        model_name,
        completion.finish_reason,
        content_length,
    )


def build_recipe_model_slot(
    llm_configuration: DualModelNutritionLLMConfiguration,
    temperature: float,
    top_p: float,
) -> NutritionLLMModelSlot:
    """Build a Slot 1 (`recipe_slot`) copy with the requested sampling parameters."""
    return llm_configuration.recipe_slot.model_copy(
        update={"temperature": temperature, "top_p": top_p}
    )


def build_analysis_model_slot(
    llm_configuration: DualModelNutritionLLMConfiguration,
    temperature: float,
    top_p: float,
) -> NutritionLLMModelSlot:
    """Build a Slot 2 (`analysis_slot`) copy with the requested sampling parameters."""
    return llm_configuration.analysis_slot.model_copy(
        update={"temperature": temperature, "top_p": top_p}
    )


def normalize_ingredient_matching_key(raw_name: str) -> str:
    """Normalize an ingredient label for case-insensitive comparisons."""
    return normalize_ingredient_label_for_matching(raw_name or "")


def build_empty_nutrition_result() -> dict[str, Any]:
    """Return zeroed nutrition values when a recipe has no calculable ingredients."""
    return {
        "per_serving": {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0},
        "micronutrients": {},
        "allergens": [],
    }


def coerce_ingredient_catalog_entries_into_dictionaries(
    ingredient_catalog: list[Any],
) -> list[dict[str, Any]]:
    """Convert Pydantic catalog models or dicts into plain dictionaries for matching."""
    coerced_entries: list[dict[str, Any]] = []
    for entry in ingredient_catalog:
        if isinstance(entry, BaseModel):
            coerced_entries.append(entry.model_dump())
        elif isinstance(entry, dict):
            coerced_entries.append(entry)
    return coerced_entries


def align_ingredient_unit_and_id_with_matching_catalog_entry(
    ingredient_id: str | None,
    ingredient_name: str,
    canonical_unit: str,
    catalog_entry_dicts: list[dict[str, Any]],
) -> tuple[str | None, str]:
    """Align an ingredient's unit and id when its matched catalog entry uses another valid unit."""
    matching_catalog_entry = find_matching_catalog_entry_for_ingredient(
        {"id": ingredient_id, "name": ingredient_name}, catalog_entry_dicts
    )
    if matching_catalog_entry is None:
        return ingredient_id, canonical_unit
    try:
        catalog_canonical_unit = normalize_and_validate_canonical_nutrition_unit(
            str(matching_catalog_entry.get("unit", ""))
        )
    except ValueError:
        return ingredient_id, canonical_unit
    if catalog_canonical_unit == canonical_unit:
        return ingredient_id, canonical_unit
    raw_catalog_id = matching_catalog_entry.get("id")
    aligned_ingredient_id = (
        raw_catalog_id.strip()
        if isinstance(raw_catalog_id, str) and raw_catalog_id.strip()
        else ingredient_id
    )
    return aligned_ingredient_id, catalog_canonical_unit


def build_calculate_nutrition_request_for_ingredient_dicts(
    ingredients: list[dict[str, Any]],
    servings: float,
    ingredient_catalog: list[Any],
    allow_llm_orchestration: bool,
) -> CalculateNutritionRequest | None:
    """Build a Slice 2A CalculateNutritionRequest skipping invalid/non-canonical lines."""
    catalog_entry_dicts = coerce_ingredient_catalog_entries_into_dictionaries(
        ingredient_catalog
    )
    normalized_ingredients: list[NutritionIngredientInput] = []
    for raw_ingredient in ingredients:
        if not isinstance(raw_ingredient, dict):
            continue
        ingredient_name = str(raw_ingredient.get("name", "")).strip()
        raw_quantity = raw_ingredient.get("quantity")
        if not ingredient_name or isinstance(raw_quantity, bool):
            continue
        if not isinstance(raw_quantity, (int, float)) or float(raw_quantity) <= 0:
            continue
        try:
            canonical_unit = normalize_and_validate_canonical_nutrition_unit(
                str(raw_ingredient.get("unit", "gram"))
            )
        except ValueError:
            continue
        raw_id = raw_ingredient.get("id")
        ingredient_id = raw_id.strip() if isinstance(raw_id, str) and raw_id.strip() else None
        ingredient_id, canonical_unit = align_ingredient_unit_and_id_with_matching_catalog_entry(
            ingredient_id=ingredient_id,
            ingredient_name=ingredient_name,
            canonical_unit=canonical_unit,
            catalog_entry_dicts=catalog_entry_dicts,
        )
        normalized_ingredients.append(
            NutritionIngredientInput(
                id=ingredient_id,
                name=ingredient_name,
                quantity=float(raw_quantity),
                unit=canonical_unit,
            )
        )
    if not normalized_ingredients:
        return None
    return CalculateNutritionRequest(
        ingredients=normalized_ingredients,
        servings=float(servings),
        ingredient_catalog=list(ingredient_catalog),
        allow_llm_orchestration=allow_llm_orchestration,
    )


def compute_authoritative_nutrition_for_ingredient_dicts(
    ingredients: list[dict[str, Any]],
    servings: float,
    ingredient_catalog: list[Any],
    allow_llm_orchestration: bool,
    llm_configuration: DualModelNutritionLLMConfiguration,
    suppress_tool_errors: bool,
) -> dict[str, Any]:
    """Run `calculate_nutrition` via function calling and return per-serving values + micros."""
    calc_request = build_calculate_nutrition_request_for_ingredient_dicts(
        ingredients=ingredients,
        servings=servings,
        ingredient_catalog=ingredient_catalog,
        allow_llm_orchestration=allow_llm_orchestration,
    )
    if calc_request is None:
        return build_empty_nutrition_result()
    try:
        response = run_nutrition_function_calling(
            calc_request, config=llm_configuration
        )
    except NutritionToolError:
        if suppress_tool_errors:
            return build_empty_nutrition_result()
        raise
    return {
        "per_serving": {
            "calories": response.per_serving.calories,
            "carbs": response.per_serving.carbs,
            "protein": response.per_serving.protein,
            "fats": response.per_serving.fats,
        },
        "micronutrients": dict(response.per_serving_micronutrients),
        "allergens": list(response.allergens),
    }


def compute_authoritative_nutrition_with_graceful_tool_error_fallback(
    ingredients: list[dict[str, Any]],
    servings: float,
    ingredient_catalog: list[Any],
    allow_llm_orchestration: bool,
    llm_configuration: DualModelNutritionLLMConfiguration,
) -> dict[str, Any]:
    """Run authoritative nutrition, falling back to suppressed tool errors on failure."""
    try:
        return compute_authoritative_nutrition_for_ingredient_dicts(
            ingredients=ingredients,
            servings=servings,
            ingredient_catalog=ingredient_catalog,
            allow_llm_orchestration=allow_llm_orchestration,
            llm_configuration=llm_configuration,
            suppress_tool_errors=False,
        )
    except NutritionToolError:
        logger.warning(
            "calculate_nutrition failed during substitution recalculation; "
            "retrying with suppressed tool errors."
        )
        return compute_authoritative_nutrition_for_ingredient_dicts(
            ingredients=ingredients,
            servings=servings,
            ingredient_catalog=ingredient_catalog,
            allow_llm_orchestration=allow_llm_orchestration,
            llm_configuration=llm_configuration,
            suppress_tool_errors=True,
        )


# ---------------------------------------------------------------------------
# Recipe generation
# ---------------------------------------------------------------------------

def scrub_recipe_generation_inputs(
    request: GenerateRecipeRequest,
) -> tuple[Any, str]:
    """Layer 1 scrub medical/disliked fields and theme_prompt; return scrubbing + theme."""
    scrubbing = scrub_meal_plan_free_text_fields(
        medical_conditions=request.user_profile.medical_conditions,
        disliked_ingredients=list(request.user_preferences.disliked_ingredients or []),
        preference_history_summary="",
        allergies=list(request.user_preferences.allergies or []),
        dietary_preferences=list(request.user_preferences.dietary_preferences or []),
    )
    scrubbed_theme_prompt, _pii_categories = scrub_residual_pii_from_free_text(
        request.theme_prompt or ""
    )
    return scrubbing, scrubbed_theme_prompt


def build_recipe_generation_user_prompt(
    request: GenerateRecipeRequest,
    scrubbing: Any,
    scrubbed_theme_prompt: str,
) -> str:
    """Build dynamic user prompt with preferences, retrieved_recipes, and theme_prompt last."""
    preferences = request.user_preferences
    retrieved_recipe_payload = [
        recipe.model_dump(exclude_none=True) for recipe in request.retrieved_recipes
    ]
    profile = request.user_profile
    lines = [
        "User preferences:",
        f"- Meal: {request.meal}",
        f"- Cuisine: {request.cuisine or 'any'}",
        f"- Max time minutes: {request.max_time_minutes if request.max_time_minutes is not None else 'any'}",
        f"- Variation count: {request.variation_count}",
        f"- Dietary preferences: {', '.join(preferences.dietary_preferences) or 'omnivore'}",
        f"- Allergies: {', '.join(preferences.allergies) or 'none'}",
        f"- Disliked ingredients (scrubbed): {', '.join(scrubbing.scrubbed_disliked_ingredients) or 'none'}",
        f"- Medical conditions (scrubbed): {scrubbing.scrubbed_medical_conditions or 'none'}",
        f"- Primary goal: {profile.primary_goal}",
        f"- Calorie target: {preferences.calorie_target}",
        "retrieved_recipes:",
        json.dumps(retrieved_recipe_payload, sort_keys=True, separators=(",", ":")),
        "theme_prompt:",
        scrubbed_theme_prompt or "none",
    ]
    return "\n".join(lines)


def normalize_generated_recipe_dict(
    raw_recipe: dict[str, Any],
    request: GenerateRecipeRequest,
    fallback_title_suffix: str = "",
) -> dict[str, Any]:
    """Normalize an LLM/replacement recipe dict into all canonical required fields."""
    ingredients: list[dict[str, Any]] = []
    raw_ingredients = raw_recipe.get("ingredients")
    if isinstance(raw_ingredients, list):
        for raw_ingredient in raw_ingredients:
            if not isinstance(raw_ingredient, dict):
                continue
            ingredient_name = str(raw_ingredient.get("name", "")).strip()
            raw_quantity = raw_ingredient.get("quantity")
            if not ingredient_name or isinstance(raw_quantity, bool):
                continue
            if not isinstance(raw_quantity, (int, float)) or float(raw_quantity) <= 0:
                continue
            raw_unit = str(raw_ingredient.get("unit", "gram")).strip() or "gram"
            raw_id = raw_ingredient.get("id")
            ingredients.append(
                {
                    "id": raw_id.strip() if isinstance(raw_id, str) and raw_id.strip() else None,
                    "name": ingredient_name,
                    "quantity": float(raw_quantity),
                    "unit": raw_unit,
                }
            )

    preparation: list[dict[str, Any]] = []
    raw_preparation = raw_recipe.get("preparation")
    if isinstance(raw_preparation, list):
        for step_index, raw_step in enumerate(raw_preparation):
            if not isinstance(raw_step, dict):
                continue
            step_label = raw_step.get("step")
            if not isinstance(step_label, str) or not step_label.strip():
                step_label = str(step_index + 1)
            raw_step_ingredients = raw_step.get("ingredients")
            preparation.append(
                {
                    "step": step_label.strip(),
                    "description": str(raw_step.get("description", "")),
                    "ingredients": [
                        str(item)
                        for item in (raw_step_ingredients or [])
                        if isinstance(item, str) and item.strip()
                    ]
                    if isinstance(raw_step_ingredients, list)
                    else [],
                }
            )

    def _string_list(raw_value: Any) -> list[str]:
        if isinstance(raw_value, list):
            return [str(item).strip() for item in raw_value if str(item).strip()]
        if isinstance(raw_value, str) and raw_value.strip():
            return [raw_value.strip()]
        return []

    title = raw_recipe.get("title")
    if not isinstance(title, str) or not title.strip():
        title = f"Custom {request.meal.title()}"
    if fallback_title_suffix:
        title = f"{title} {fallback_title_suffix}"

    raw_servings = raw_recipe.get("servings", 1.0)
    if isinstance(raw_servings, bool) or not isinstance(raw_servings, (int, float)) or float(raw_servings) <= 0:
        raw_servings = 1.0
    raw_time = raw_recipe.get("time", 0)
    if isinstance(raw_time, bool) or not isinstance(raw_time, (int, float)) or raw_time < 0:
        raw_time = 0

    return {
        "title": title.strip(),
        "cuisine": str(raw_recipe.get("cuisine") or request.cuisine or "custom"),
        "meal": str(raw_recipe.get("meal") or request.meal),
        "servings": float(raw_servings),
        "ingredients": ingredients,
        "summary": str(raw_recipe.get("summary", "")),
        "time": int(raw_time),
        "difficulty_level": str(raw_recipe.get("difficulty_level", "easy") or "easy"),
        "dietary_tags": _string_list(raw_recipe.get("dietary_tags")),
        "allergens": _string_list(raw_recipe.get("allergens")),
        "source": "ai-generated",
        "img": str(raw_recipe.get("img", "")),
        "preparation": preparation,
    }


def convert_retrieved_recipe_to_generated_dict(
    retrieved_recipe: dict[str, Any],
    request: GenerateRecipeRequest,
) -> dict[str, Any]:
    """Convert a safe retrieved recipe dict into the canonical generated-recipe shape."""
    normalized = normalize_generated_recipe_dict(retrieved_recipe, request)
    normalized["source"] = "ai-generated"
    return normalized


def extract_raw_recipe_dicts_from_llm_payload(
    parsed_payload: dict[str, Any],
) -> list[dict[str, Any]]:
    """Extract primary + variation recipe dicts from the LLM JSON payload."""
    raw_recipes: list[dict[str, Any]] = []
    primary = parsed_payload.get("recipe")
    if isinstance(primary, dict):
        raw_recipes.append(primary)
        variations = parsed_payload.get("variations")
        if isinstance(variations, list):
            raw_recipes.extend(item for item in variations if isinstance(item, dict))
        return raw_recipes
    recipes = parsed_payload.get("recipes")
    if isinstance(recipes, list):
        raw_recipes.extend(item for item in recipes if isinstance(item, dict))
        return raw_recipes
    if "title" in parsed_payload and "ingredients" in parsed_payload:
        raw_recipes.append(parsed_payload)
    return raw_recipes


def select_safe_replacement_recipe_dict(
    safe_recipes: list[dict[str, Any]],
    meal_type: str,
    used_titles: set,
) -> dict[str, Any] | None:
    """Pick a safe retrieved recipe, preferring meal-type matches and unused titles."""
    if not safe_recipes:
        return None
    matching_meal = [
        recipe for recipe in safe_recipes
        if str(recipe.get("meal", "")).lower() == meal_type.lower()
    ]
    candidates = matching_meal or safe_recipes
    for recipe in candidates:
        if str(recipe.get("title", "")).lower() not in used_titles:
            return recipe
    return candidates[0]


def apply_layer3_recipe_guardrail(
    normalized_recipes: list[dict[str, Any]],
    safe_retrieved_recipes: list[dict[str, Any]],
    forbidden_terms: list[str],
    allergen_terms: list[str],
    request: GenerateRecipeRequest,
) -> tuple[list[dict[str, Any]], int]:
    """Fail-closed Layer 3 allergen guardrail: replace or raise on any violation."""
    replacements = 0
    safe_recipes: list[dict[str, Any]] = []
    used_titles: set = set()
    for recipe_dict in normalized_recipes:
        matched_forbidden = meal_is_forbidden_by_guardrail(recipe_dict, forbidden_terms)
        if matched_forbidden is None:
            safe_recipes.append(recipe_dict)
            used_titles.add(str(recipe_dict.get("title", "")).lower())
            continue
        replacement = select_safe_replacement_recipe_dict(
            safe_recipes=safe_retrieved_recipes,
            meal_type=request.meal,
            used_titles=used_titles,
        )
        if replacement is None:
            if find_matching_forbidden_term(matched_forbidden, allergen_terms) is not None or matched_forbidden in allergen_terms:
                raise ValueError(
                    "No allergen-safe recipe is available for the stated allergies."
                )
            raise ValueError(
                "No safe recipe is available that avoids the stated dietary restrictions."
            )
        converted = convert_retrieved_recipe_to_generated_dict(replacement, request)
        safe_recipes.append(converted)
        used_titles.add(str(converted.get("title", "")).lower())
        replacements += 1
    return safe_recipes, replacements


def fill_missing_recipe_variations(
    recipe_dicts: list[dict[str, Any]],
    variation_count: int,
    safe_retrieved_recipes: list[dict[str, Any]],
    request: GenerateRecipeRequest,
    forbidden_terms: list[str],
) -> list[dict[str, Any]]:
    """Ensure exactly 1 primary + variation_count safe variations exist."""
    desired_total = 1 + variation_count
    completed = list(recipe_dicts[:desired_total])
    used_titles = {str(recipe.get("title", "")).lower() for recipe in completed}
    for retrieved in safe_retrieved_recipes:
        if len(completed) >= desired_total:
            break
        converted = convert_retrieved_recipe_to_generated_dict(retrieved, request)
        title_key = str(converted.get("title", "")).lower()
        if title_key in used_titles:
            continue
        if meal_is_forbidden_by_guardrail(converted, forbidden_terms) is not None:
            continue
        completed.append(converted)
        used_titles.add(title_key)
    primary = completed[0] if completed else None
    variation_index = 1
    while len(completed) < desired_total and primary is not None:
        cloned = json.loads(json.dumps(primary))
        cloned["title"] = f"{primary.get('title', 'Recipe')} Variation {variation_index}"
        cloned["summary"] = (
            f"{primary.get('summary', '').strip()} Alternate variation {variation_index}."
        ).strip()
        completed.append(cloned)
        variation_index += 1
    return completed


def build_generated_recipe_model(
    recipe_dict: dict[str, Any],
    nutrition_result: dict[str, Any],
) -> GeneratedRecipe:
    """Assemble a camelCase GeneratedRecipe carrying authoritative per-serving nutrition."""
    nutrition_values = nutrition_result.get(
        "per_serving", {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0}
    )
    authoritative_allergens = list(nutrition_result.get("allergens", []))
    return GeneratedRecipe(
        title=recipe_dict.get("title", ""),
        cuisine=recipe_dict.get("cuisine", ""),
        meal=recipe_dict.get("meal", ""),
        servings=float(recipe_dict.get("servings", 1.0) or 1.0),
        ingredients=[
            GeneratedMealIngredient(
                id=ingredient.get("id"),
                name=ingredient.get("name", ""),
                quantity=float(ingredient.get("quantity", 0.0)),
                unit=ingredient.get("unit", "gram"),
            )
            for ingredient in recipe_dict.get("ingredients", [])
            if isinstance(ingredient, dict)
        ],
        summary=recipe_dict.get("summary", ""),
        time=int(recipe_dict.get("time", 0) or 0),
        difficulty_level=recipe_dict.get("difficulty_level", "easy"),
        dietary_tags=list(recipe_dict.get("dietary_tags", [])),
        allergens=authoritative_allergens or list(recipe_dict.get("allergens", [])),
        source="ai-generated",
        img=recipe_dict.get("img", ""),
        preparation=[
            GeneratedMealPreparationStep(
                step=step.get("step", str(index + 1)),
                description=step.get("description", ""),
                ingredients=list(step.get("ingredients", [])),
            )
            for index, step in enumerate(recipe_dict.get("preparation", []))
            if isinstance(step, dict)
        ],
        nutrition=NutritionValues.model_validate(nutrition_values),
        micronutrients=dict(nutrition_result.get("micronutrients", {})),
    )


def build_deterministic_offline_recipes(
    request: GenerateRecipeRequest,
    safe_retrieved_recipes: list[dict[str, Any]],
    forbidden_terms: list[str],
) -> list[dict[str, Any]]:
    """Select deterministic safe retrieved recipes for primary + variations offline."""
    if not safe_retrieved_recipes:
        raise ValueError(
            "No allergen-safe retrieved recipes are available for the stated allergies or restrictions."
        )
    ordered_retrieved = sorted(
        safe_retrieved_recipes,
        key=lambda recipe: (
            str(recipe.get("meal", "")).lower() != request.meal.lower(),
            -float(recipe.get("relevance_score", 0.0) or 0.0),
        ),
    )
    normalized = [
        convert_retrieved_recipe_to_generated_dict(recipe, request)
        for recipe in ordered_retrieved
    ]
    guarded, _replacements = apply_layer3_recipe_guardrail(
        normalized_recipes=normalized[: 1 + request.variation_count],
        safe_retrieved_recipes=safe_retrieved_recipes,
        forbidden_terms=forbidden_terms,
        allergen_terms=collect_allergen_forbidden_terms(
            list(request.user_preferences.allergies or [])
        ),
        request=request,
    )
    return fill_missing_recipe_variations(
        recipe_dicts=guarded,
        variation_count=request.variation_count,
        safe_retrieved_recipes=safe_retrieved_recipes,
        request=request,
        forbidden_terms=forbidden_terms,
    )


def generate_custom_recipe_with_rag(
    request: GenerateRecipeRequest,
    config: DualModelNutritionLLMConfiguration | None = None,
) -> GenerateRecipeResponse:
    """Generate a custom RAG-augmented recipe (+0..3 variations) with guardrails."""
    llm_configuration = resolve_recipe_llm_configuration(config)
    scrubbing, scrubbed_theme_prompt = scrub_recipe_generation_inputs(request)
    forbidden_terms = list(scrubbing.forbidden_terms)
    allergen_terms = collect_allergen_forbidden_terms(
        list(request.user_preferences.allergies or [])
    )
    retrieved_recipe_dicts = [
        recipe.model_dump() for recipe in request.retrieved_recipes
    ]
    safe_retrieved_recipes = select_safe_candidate_recipe_dicts(
        retrieved_recipe_dicts, forbidden_terms
    )
    if not safe_retrieved_recipes:
        raise ValueError(
            "No allergen-safe retrieved recipes are available for the stated allergies or restrictions."
        )

    use_llm = bool(
        request.user_profile.allow_ai_processing
        and request.allow_ai_processing
        and llm_configuration.recipe_slot.is_ready_for_outbound_inference()
    )
    fallback_used = False
    fallback_reason: str | None = None
    model_used = DETERMINISTIC_RECIPE_GENERATOR_MODEL_NAME
    usage = LLMCallUsage()
    llm_recipe_dicts: list[dict[str, Any]] = []
    llm_succeeded = False

    if use_llm:
        slot = build_recipe_model_slot(
            llm_configuration,
            temperature=RECIPE_GENERATION_TEMPERATURE,
            top_p=RECIPE_GENERATION_TOP_P,
        )
        messages = [
            {"role": "system", "content": STATIC_RECIPE_GENERATION_SYSTEM_PROMPT},
            {
                "role": "user",
                "content": build_recipe_generation_user_prompt(
                    request, scrubbing, scrubbed_theme_prompt
                ),
            },
        ]
        try:
            completion: LLMChatCompletionResult = call_openai_compatible_chat_completion(
                slot=slot,
                messages=messages,
                response_format={"type": "json_object"},
            )
            usage = completion.usage
            model_used = completion.model or slot.model
            parsed_payload = parse_llm_json_object(completion.content)
            if parsed_payload is not None:
                raw_recipe_dicts = extract_raw_recipe_dicts_from_llm_payload(parsed_payload)
                if raw_recipe_dicts:
                    llm_recipe_dicts = [
                        normalize_generated_recipe_dict(raw_recipe, request)
                        for raw_recipe in raw_recipe_dicts
                    ]
                    llm_succeeded = True
                else:
                    fallback_reason = "LLM returned no usable recipe JSON; using deterministic fallback."
            else:
                log_unparseable_llm_json_warning(
                    completion=completion,
                    slot=slot,
                    flow_name="recipe generation",
                )
                fallback_reason = "LLM returned unparseable JSON; using deterministic fallback."
        except LLMClientError as exc:
            fallback_reason = exc.user_facing_message
            model_used = DETERMINISTIC_RECIPE_GENERATOR_MODEL_NAME
            usage = LLMCallUsage()

    guardrail_replacements = 0
    if llm_succeeded and llm_recipe_dicts:
        guarded_recipes, guardrail_replacements = apply_layer3_recipe_guardrail(
            normalized_recipes=llm_recipe_dicts[: 1 + request.variation_count],
            safe_retrieved_recipes=safe_retrieved_recipes,
            forbidden_terms=forbidden_terms,
            allergen_terms=allergen_terms,
            request=request,
        )
        final_recipe_dicts = fill_missing_recipe_variations(
            recipe_dicts=guarded_recipes,
            variation_count=request.variation_count,
            safe_retrieved_recipes=safe_retrieved_recipes,
            request=request,
            forbidden_terms=forbidden_terms,
        )
    else:
        fallback_used = True
        if fallback_reason is None:
            fallback_reason = (
                "AI processing was disabled or no LLM provider was configured; "
                "used deterministic recipe generation."
            )
        model_used = DETERMINISTIC_RECIPE_GENERATOR_MODEL_NAME
        usage = LLMCallUsage()
        final_recipe_dicts = build_deterministic_offline_recipes(
            request=request,
            safe_retrieved_recipes=safe_retrieved_recipes,
            forbidden_terms=forbidden_terms,
        )

    allow_nutrition_orchestration = bool(
        use_llm
        and llm_configuration.analysis_slot.is_ready_for_outbound_inference()
    )
    generated_models: list[GeneratedRecipe] = []
    for recipe_dict in final_recipe_dicts:
        nutrition_result = compute_authoritative_nutrition_for_ingredient_dicts(
            ingredients=recipe_dict.get("ingredients", []),
            servings=float(recipe_dict.get("servings", 1.0) or 1.0),
            ingredient_catalog=list(request.ingredient_catalog),
            allow_llm_orchestration=allow_nutrition_orchestration,
            llm_configuration=llm_configuration,
            suppress_tool_errors=True,
        )
        generated_models.append(
            build_generated_recipe_model(recipe_dict, nutrition_result)
        )

    primary_recipe = generated_models[0]
    variations = generated_models[1 : 1 + request.variation_count]
    return GenerateRecipeResponse(
        recipe=primary_recipe,
        variations=variations,
        guardrail_replacements=guardrail_replacements,
        model_used=model_used,
        usage=usage,
        fallback_used=fallback_used,
        fallback_reason=fallback_reason,
    )


# ---------------------------------------------------------------------------
# Ingredient substitution
# ---------------------------------------------------------------------------

def resolve_target_ingredient_in_recipe(
    request: SubstituteIngredientRequest,
) -> tuple[int, dict[str, Any]]:
    """Locate the target ingredient (case-insensitive) or raise a clear ValueError."""
    target_key = normalize_ingredient_matching_key(request.target_ingredient_name)
    if not target_key:
        raise ValueError("target_ingredient_name must not be blank")
    for index, ingredient in enumerate(request.ingredients):
        if normalize_ingredient_matching_key(ingredient.name) == target_key:
            return index, ingredient.model_dump()
    raise ValueError(
        f"Target ingredient {request.target_ingredient_name!r} was not found in the recipe ingredients."
    )


def build_substitution_user_prompt(
    request: SubstituteIngredientRequest,
    target_ingredient: dict[str, Any],
) -> str:
    """Build dynamic user prompt for ingredient substitution (static system prompt first)."""
    catalog_summaries = [
        {
            "id": entry.id,
            "label": entry.label,
            "unit": entry.unit,
            "allergens": list(entry.allergens),
        }
        for entry in request.ingredient_catalog
    ]
    payload = {
        "recipe_title": request.recipe_title,
        "servings": request.servings,
        "target_ingredient": {
            "name": target_ingredient.get("name"),
            "quantity": target_ingredient.get("quantity"),
            "unit": target_ingredient.get("unit"),
        },
        "ingredients": [
            {
                "id": ingredient.id,
                "name": ingredient.name,
                "quantity": ingredient.quantity,
                "unit": ingredient.unit,
            }
            for ingredient in request.ingredients
        ],
        "available_ingredients": list(request.available_ingredients or []),
        "allergies": list(request.allergies),
        "dietary_preferences": list(request.dietary_preferences),
        "disliked_ingredients": list(request.disliked_ingredients),
        "ingredient_catalog": catalog_summaries,
    }
    return json.dumps(payload, sort_keys=True, separators=(",", ":"))


def substitute_name_violates_restrictions(
    substitute_name: str,
    catalog_entry: dict[str, Any] | None,
    forbidden_terms: list[str],
    normalized_allergy_slugs: set,
) -> bool:
    """Return True if the substitute name/tags violate any forbidden/allergen term."""
    searchable_parts = [substitute_name or ""]
    if isinstance(catalog_entry, dict):
        searchable_parts.append(str(catalog_entry.get("label", "")))
        raw_allergens = catalog_entry.get("allergens", [])
        if isinstance(raw_allergens, list):
            searchable_parts.append(" ".join(str(item) for item in raw_allergens))
            entry_allergen_slugs = {
                str(item).strip().lower() for item in raw_allergens
            }
            if entry_allergen_slugs & normalized_allergy_slugs:
                return True
    searchable_text = " ".join(searchable_parts)
    return find_matching_forbidden_term(searchable_text, forbidden_terms) is not None


def extract_raw_substitute_suggestions(
    parsed_payload: dict[str, Any],
) -> list[dict[str, Any]]:
    """Extract normalized substitute suggestion dicts from LLM JSON."""
    raw_substitutes = parsed_payload.get("substitutes")
    if not isinstance(raw_substitutes, list):
        return []
    suggestions: list[dict[str, Any]] = []
    for raw_item in raw_substitutes:
        if not isinstance(raw_item, dict):
            continue
        raw_name = (
            raw_item.get("name")
            or raw_item.get("ingredient_name")
            or raw_item.get("ingredientName")
        )
        if not isinstance(raw_name, str) or not raw_name.strip():
            continue
        suggestions.append(
            {
                "id": raw_item.get("id") if isinstance(raw_item.get("id"), str) else None,
                "name": raw_name.strip(),
                "quantity": raw_item.get("quantity"),
                "unit": raw_item.get("unit"),
                "reason": str(raw_item.get("reason", "") or "").strip(),
            }
        )
    return suggestions


def match_catalog_entry_by_ingredient_name(
    ingredient_name: str,
    ingredient_catalog: list[Any],
) -> dict[str, Any] | None:
    """Find a catalog entry dict matching an ingredient name/label."""
    catalog_dicts = [
        entry.model_dump() if isinstance(entry, BaseModel) else dict(entry)
        for entry in ingredient_catalog
    ]
    matched = find_matching_catalog_entry_for_ingredient(
        {"name": ingredient_name}, catalog_dicts
    )
    return matched


def is_ingredient_in_available_list(
    ingredient_name: str,
    available_ingredients: list[str],
) -> bool:
    """Return True when ingredient_name matches an available pantry ingredient."""
    target = normalize_ingredient_matching_key(ingredient_name)
    if not target:
        return False
    for available in available_ingredients:
        candidate = normalize_ingredient_matching_key(available)
        if not candidate:
            continue
        if candidate == target or candidate in target or target in candidate:
            return True
    return False


def build_safe_substitute_candidates_from_llm(
    raw_suggestions: list[dict[str, Any]],
    request: SubstituteIngredientRequest,
    target_ingredient: dict[str, Any],
    forbidden_terms: list[str],
    allergen_terms: list[str],
    allergy_slugs: set,
) -> list[dict[str, Any]]:
    """Filter LLM substitute suggestions fail-closed and resolve catalog entries."""
    target_key = normalize_ingredient_matching_key(target_ingredient.get("name", ""))
    try:
        canonical_target_unit = normalize_and_validate_canonical_nutrition_unit(
            str(target_ingredient.get("unit", "gram"))
        )
    except ValueError:
        canonical_target_unit = str(target_ingredient.get("unit", "gram")).strip().lower()

    safe_candidates: list[dict[str, Any]] = []
    seen_names: set = set()
    for suggestion in raw_suggestions:
        suggested_name = suggestion["name"]
        suggested_key = normalize_ingredient_matching_key(suggested_name)
        if not suggested_key or suggested_key == target_key or suggested_key in seen_names:
            continue
        catalog_entry = match_catalog_entry_by_ingredient_name(
            suggested_name, request.ingredient_catalog
        )
        if substitute_name_violates_restrictions(
            suggested_name, catalog_entry, forbidden_terms, allergy_slugs
        ):
            continue
        if catalog_entry is None:
            continue
        if substitute_name_violates_restrictions(
            str(catalog_entry.get("label", "")), catalog_entry, allergen_terms, allergy_slugs
        ):
            continue
        candidate_name = str(catalog_entry.get("label", suggested_name))
        candidate_unit = str(catalog_entry.get("unit", canonical_target_unit))
        try:
            candidate_quantity = float(suggestion.get("quantity") or 0)
        except (TypeError, ValueError):
            candidate_quantity = 0.0
        if candidate_quantity <= 0 or candidate_unit != canonical_target_unit:
            candidate_quantity = float(target_ingredient.get("quantity", 0))
        safe_candidates.append(
            {
                "id": catalog_entry.get("id") or suggestion.get("id"),
                "name": candidate_name,
                "quantity": float(candidate_quantity),
                "unit": candidate_unit,
                "reason": suggestion.get("reason")
                or "Suggested by AI based on your preferences.",
                "uses_available_ingredient": is_ingredient_in_available_list(
                    candidate_name, list(request.available_ingredients or [])
                ),
            }
        )
        seen_names.add(suggested_key)
    safe_candidates.sort(key=lambda item: not item["uses_available_ingredient"])
    return safe_candidates[:MAXIMUM_SUBSTITUTES_PER_REQUEST]


def build_recipe_ingredient_identity_keys(
    recipe_ingredients: list[Any],
) -> tuple[set, set]:
    """Collect normalized names and catalog ids already present in the recipe."""
    recipe_name_keys: set = set()
    recipe_ingredient_ids: set = set()
    for ingredient in recipe_ingredients:
        if isinstance(ingredient, BaseModel):
            ingredient_dict = ingredient.model_dump()
        elif isinstance(ingredient, dict):
            ingredient_dict = ingredient
        else:
            continue
        raw_name = ingredient_dict.get("name")
        name_key = normalize_ingredient_matching_key(str(raw_name or ""))
        if name_key:
            recipe_name_keys.add(name_key)
        raw_id = ingredient_dict.get("id")
        if isinstance(raw_id, str) and raw_id.strip():
            recipe_ingredient_ids.add(raw_id.strip())
    return recipe_name_keys, recipe_ingredient_ids


def build_deterministic_offline_substitute_candidates(
    request: SubstituteIngredientRequest,
    target_ingredient: dict[str, Any],
    forbidden_terms: list[str],
    allergy_slugs: set,
) -> list[dict[str, Any]]:
    """Match pantry/candidate/catalog ingredients with the same unit, allergen-safe."""
    target_key = normalize_ingredient_matching_key(target_ingredient.get("name", ""))
    recipe_name_keys, recipe_ingredient_ids = build_recipe_ingredient_identity_keys(
        list(request.ingredients)
    )
    try:
        canonical_target_unit = normalize_and_validate_canonical_nutrition_unit(
            str(target_ingredient.get("unit", "gram"))
        )
    except ValueError:
        canonical_target_unit = str(target_ingredient.get("unit", "gram")).strip().lower()

    available_names = list(request.available_ingredients or [])
    candidate_names = list(request.candidate_ingredients or [])
    ordered_names: list[str] = []
    for raw_name in available_names + candidate_names + [
        entry.label for entry in request.ingredient_catalog
    ]:
        cleaned = str(raw_name).strip()
        if cleaned and cleaned not in ordered_names:
            ordered_names.append(cleaned)

    not_in_recipe_candidates: list[dict[str, Any]] = []
    in_recipe_candidates: list[dict[str, Any]] = []
    seen_ids: set = set()
    seen_names: set = set()
    for raw_name in ordered_names:
        name_key = normalize_ingredient_matching_key(raw_name)
        if not name_key or name_key == target_key or name_key in seen_names:
            continue
        catalog_entry = match_catalog_entry_by_ingredient_name(
            raw_name, request.ingredient_catalog
        )
        if catalog_entry is None:
            continue
        entry_id = str(catalog_entry.get("id", ""))
        if entry_id and entry_id in seen_ids:
            continue
        entry_unit = str(catalog_entry.get("unit", "")).strip().lower()
        if entry_unit != canonical_target_unit:
            continue
        if substitute_name_violates_restrictions(
            str(catalog_entry.get("label", raw_name)),
            catalog_entry,
            forbidden_terms,
            allergy_slugs,
        ):
            continue
        candidate_name = str(catalog_entry.get("label", raw_name))
        candidate_name_key = normalize_ingredient_matching_key(candidate_name)
        candidate_id = catalog_entry.get("id")
        candidate_is_in_recipe = bool(
            (candidate_name_key and candidate_name_key in recipe_name_keys)
            or (isinstance(candidate_id, str) and candidate_id in recipe_ingredient_ids)
        )
        uses_available = is_ingredient_in_available_list(
            candidate_name, available_names
        )
        reason = (
            "Matches one of your available ingredients."
            if uses_available
            else "Matches an ingredient in the catalog with the same unit."
        )
        candidate = {
            "id": candidate_id,
            "name": candidate_name,
            "quantity": float(target_ingredient.get("quantity", 0)),
            "unit": canonical_target_unit,
            "reason": reason,
            "uses_available_ingredient": uses_available,
        }
        if candidate_is_in_recipe:
            in_recipe_candidates.append(candidate)
        else:
            not_in_recipe_candidates.append(candidate)
        if entry_id:
            seen_ids.add(entry_id)
        seen_names.add(name_key)

    not_in_recipe_candidates.sort(key=lambda item: not item["uses_available_ingredient"])
    in_recipe_candidates.sort(key=lambda item: not item["uses_available_ingredient"])
    selected_candidates = (
        not_in_recipe_candidates if not_in_recipe_candidates else in_recipe_candidates
    )
    return selected_candidates[:MAXIMUM_SUBSTITUTES_PER_REQUEST]


def compute_nutrition_delta_values(
    original_per_serving: dict[str, float],
    updated_per_serving: dict[str, float],
) -> dict[str, float]:
    """Compute rounded updated-minus-original differences for all four nutrients."""
    return {
        nutrient_name: round(
            float(updated_per_serving.get(nutrient_name, 0.0))
            - float(original_per_serving.get(nutrient_name, 0.0)),
            2,
        )
        for nutrient_name in ("calories", "carbs", "protein", "fats")
    }


def substitute_recipe_ingredient_with_ai(
    request: SubstituteIngredientRequest,
    config: DualModelNutritionLLMConfiguration | None = None,
) -> SubstituteIngredientResponse:
    """Propose 1-3 safe substitutes with recalculated per-serving nutrition and delta."""
    llm_configuration = resolve_recipe_llm_configuration(config)
    target_index, target_ingredient = resolve_target_ingredient_in_recipe(request)

    scrubbing = scrub_meal_plan_free_text_fields(
        medical_conditions="",
        disliked_ingredients=list(request.disliked_ingredients or []),
        preference_history_summary="",
        allergies=list(request.allergies or []),
        dietary_preferences=list(request.dietary_preferences or []),
    )
    forbidden_terms = list(scrubbing.forbidden_terms)
    allergen_terms = collect_allergen_forbidden_terms(list(request.allergies or []))
    allergy_slugs = {slug.strip().lower() for slug in request.allergies if slug.strip()}

    use_llm = bool(
        request.allow_ai_processing
        and llm_configuration.analysis_slot.is_ready_for_outbound_inference()
    )
    fallback_used = False
    fallback_reason: str | None = None
    model_used = DETERMINISTIC_INGREDIENT_SUBSTITUTER_MODEL_NAME
    llm_succeeded = False
    candidate_suggestions: list[dict[str, Any]] = []

    if use_llm:
        slot = build_analysis_model_slot(
            llm_configuration,
            temperature=INGREDIENT_SUBSTITUTION_TEMPERATURE,
            top_p=INGREDIENT_SUBSTITUTION_TOP_P,
        )
        messages = [
            {"role": "system", "content": STATIC_INGREDIENT_SUBSTITUTION_SYSTEM_PROMPT},
            {
                "role": "user",
                "content": build_substitution_user_prompt(request, target_ingredient),
            },
        ]
        try:
            completion = call_openai_compatible_chat_completion(
                slot=slot,
                messages=messages,
                response_format={"type": "json_object"},
            )
            parsed_payload = parse_llm_json_object(completion.content)
            if parsed_payload is not None:
                raw_suggestions = extract_raw_substitute_suggestions(parsed_payload)
                if raw_suggestions:
                    candidate_suggestions = build_safe_substitute_candidates_from_llm(
                        raw_suggestions=raw_suggestions,
                        request=request,
                        target_ingredient=target_ingredient,
                        forbidden_terms=forbidden_terms,
                        allergen_terms=allergen_terms,
                        allergy_slugs=allergy_slugs,
                    )
                    if candidate_suggestions:
                        llm_succeeded = True
                        model_used = completion.model or slot.model
                    else:
                        fallback_reason = (
                            "All AI-proposed substitutes were filtered by the allergen guardrail; "
                            "used deterministic substitution."
                        )
                else:
                    fallback_reason = (
                        "LLM returned no usable substitutes; used deterministic substitution."
                    )
            else:
                log_unparseable_llm_json_warning(
                    completion=completion,
                    slot=slot,
                    flow_name="ingredient substitution",
                )
                fallback_reason = (
                    "LLM returned unparseable JSON; used deterministic substitution."
                )
        except LLMClientError as exc:
            fallback_reason = exc.user_facing_message

    if not llm_succeeded:
        candidate_suggestions = build_deterministic_offline_substitute_candidates(
            request=request,
            target_ingredient=target_ingredient,
            forbidden_terms=forbidden_terms,
            allergy_slugs=allergy_slugs,
        )
        fallback_used = True
        model_used = DETERMINISTIC_INGREDIENT_SUBSTITUTER_MODEL_NAME
        if not candidate_suggestions:
            raise ValueError(
                f"No safe substitute is available for {request.target_ingredient_name!r}."
            )
        if fallback_reason is None:
            fallback_reason = (
                "AI processing was disabled or no LLM provider was configured; "
                "used deterministic substitution."
            )

    allow_nutrition_orchestration = bool(
        use_llm
        and llm_succeeded
        and llm_configuration.analysis_slot.is_ready_for_outbound_inference()
    )
    original_ingredient_dicts = [
        ingredient.model_dump() for ingredient in request.ingredients
    ]
    selected_candidates = candidate_suggestions[:MAXIMUM_SUBSTITUTES_PER_REQUEST]
    updated_ingredient_dicts_per_candidate: list[list[dict[str, Any]]] = []
    for candidate in selected_candidates:
        updated_ingredient_dicts = [
            dict(ingredient_dict) for ingredient_dict in original_ingredient_dicts
        ]
        updated_ingredient_dicts[target_index] = {
            "id": candidate.get("id"),
            "name": candidate["name"],
            "quantity": float(candidate["quantity"]),
            "unit": candidate["unit"],
        }
        updated_ingredient_dicts_per_candidate.append(updated_ingredient_dicts)

    with ThreadPoolExecutor(max_workers=4) as executor:
        original_future = executor.submit(
            compute_authoritative_nutrition_with_graceful_tool_error_fallback,
            ingredients=original_ingredient_dicts,
            servings=float(request.servings),
            ingredient_catalog=list(request.ingredient_catalog),
            allow_llm_orchestration=allow_nutrition_orchestration,
            llm_configuration=llm_configuration,
        )
        updated_futures = [
            executor.submit(
                compute_authoritative_nutrition_with_graceful_tool_error_fallback,
                ingredients=updated_ingredient_dicts,
                servings=float(request.servings),
                ingredient_catalog=list(request.ingredient_catalog),
                allow_llm_orchestration=allow_nutrition_orchestration,
                llm_configuration=llm_configuration,
            )
            for updated_ingredient_dicts in updated_ingredient_dicts_per_candidate
        ]
        original_result = original_future.result()
        updated_results = [future.result() for future in updated_futures]

    original_per_serving = original_result["per_serving"]
    original_nutrition_model = NutritionValues.model_validate(original_per_serving)

    built_substitutes: list[IngredientSubstitute] = []
    for candidate, updated_result in zip(selected_candidates, updated_results):
        updated_per_serving = updated_result["per_serving"]
        delta_values = compute_nutrition_delta_values(
            original_per_serving, updated_per_serving
        )
        built_substitutes.append(
            IngredientSubstitute(
                ingredient_id=candidate.get("id"),
                name=candidate["name"],
                quantity=float(candidate["quantity"]),
                unit=candidate["unit"],
                reason=candidate.get("reason", ""),
                uses_available_ingredient=bool(
                    candidate.get("uses_available_ingredient", False)
                ),
                updated_nutrition=NutritionValues.model_validate(updated_per_serving),
                nutrition_delta=NutritionDeltaValues(**delta_values),
            )
        )

    return SubstituteIngredientResponse(
        target_ingredient=request.target_ingredient_name,
        original_nutrition=original_nutrition_model,
        substitutes=built_substitutes,
        model_used=model_used,
        fallback_used=fallback_used,
        fallback_reason=fallback_reason,
    )
