"""Deterministic `calculate_nutrition` tool definition and executor (Slice 2A).

The tool is fully stateless: the ingredient catalog arrives in the request payload,
and all arithmetic is computed deterministically here so the LLM can never alter
authoritative calorie/macronutrient numbers.
"""

import json
import math
from typing import Any

from pydantic import BaseModel
from schemas.nutrition_schemas import (
    CANONICAL_UNIT_ALIASES,
    FunctionCallingErrorCode,
)

CALCULATE_NUTRITION_TOOL_NAME: str = "calculate_nutrition"

CALCULATE_NUTRITION_TOOL_DEFINITION: dict[str, Any] = {
    "type": "function",
    "function": {
        "name": "calculate_nutrition",
        "description": (
            "Calculates exact per-serving and total nutritional information "
            "(calories, carbs, protein, fats, and optional micronutrients) for a "
            "recipe or ingredient list using standardized units (gram, milliliter)."
        ),
        "parameters": {
            "type": "object",
            "properties": {
                "ingredients": {
                    "type": "array",
                    "description": "List of ingredients with quantities",
                    "items": {
                        "type": "object",
                        "properties": {
                            "id": {
                                "type": "string",
                                "description": "Optional canonical ingredient ID",
                            },
                            "name": {
                                "type": "string",
                                "description": "Ingredient label/name",
                            },
                            "quantity": {
                                "type": "number",
                                "description": "Positive numeric quantity",
                            },
                            "unit": {
                                "type": "string",
                                "description": "gram or milliliter",
                            },
                        },
                        "required": ["name", "quantity", "unit"],
                    },
                },
                "servings": {
                    "type": "number",
                    "description": "Positive number of servings in the recipe",
                },
            },
            "required": ["ingredients", "servings"],
        },
    },
}


class NutritionToolError(Exception):
    """Base structured error raised by the deterministic nutrition tool executor."""

    def __init__(
        self,
        error_code: FunctionCallingErrorCode,
        message: str,
        parameter_name: str | None = None,
    ) -> None:
        super().__init__(message)
        self.error_code = error_code
        self.message = message
        self.parameter_name = parameter_name


class ToolValidationError(NutritionToolError):
    """Tool argument validation failure (parsing, missing parameter, or invalid value)."""


class ToolExecutionError(NutritionToolError):
    """Tool execution failure (catalog empty/malformed or no ingredient matched)."""

    def __init__(self, message: str, parameter_name: str | None = None) -> None:
        super().__init__(
            error_code=FunctionCallingErrorCode.EXECUTION_ERROR,
            message=message,
            parameter_name=parameter_name,
        )


def normalize_ingredient_label_for_matching(raw_label: str) -> str:
    """Lowercase, trim, and collapse whitespace for ingredient label matching."""
    return " ".join((raw_label or "").strip().lower().split())


def parse_tool_arguments_payload(
    raw_arguments: str | dict[str, Any],
) -> dict[str, Any]:
    """Parse raw JSON tool arguments (or accept an already-parsed dict)."""
    if isinstance(raw_arguments, dict):
        return raw_arguments
    if not isinstance(raw_arguments, str):
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.INVALID_VALUE,
            message="Tool arguments must be a JSON object string.",
        )
    try:
        parsed_arguments = json.loads(raw_arguments)
    except (ValueError, TypeError) as exc:
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.PARSING_ERROR,
            message="Tool arguments contained invalid JSON.",
        ) from exc
    if not isinstance(parsed_arguments, dict):
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.INVALID_VALUE,
            message="Tool arguments must decode to a JSON object.",
        )
    return parsed_arguments


def validate_positive_finite_tool_number(
    raw_value: Any,
    parameter_name: str,
) -> float:
    """Validate a finite numeric tool argument strictly greater than zero."""
    if isinstance(raw_value, bool) or not isinstance(raw_value, (int, float)):
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.INVALID_VALUE,
            message=f"Parameter {parameter_name!r} must be a finite number.",
            parameter_name=parameter_name,
        )
    numeric_value = float(raw_value)
    if not math.isfinite(numeric_value) or numeric_value <= 0:
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.INVALID_VALUE,
            message=f"Parameter {parameter_name!r} must be finite and greater than zero.",
            parameter_name=parameter_name,
        )
    return numeric_value


def normalize_tool_unit_argument(raw_unit: Any, parameter_name: str) -> str:
    """Normalize gram/milliliter aliases and reject non-canonical units."""
    if not isinstance(raw_unit, str):
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.INVALID_VALUE,
            message=f"Parameter {parameter_name!r} must be a string unit.",
            parameter_name=parameter_name,
        )
    canonical_unit = CANONICAL_UNIT_ALIASES.get(raw_unit.strip().lower())
    if canonical_unit is None:
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.INVALID_VALUE,
            message=(
                f"Parameter {parameter_name!r} must be one of "
                "'gram', 'g', 'milliliter', or 'ml'."
            ),
            parameter_name=parameter_name,
        )
    return canonical_unit


def validate_and_normalize_tool_ingredients(raw_ingredients: Any) -> list[dict[str, Any]]:
    """Validate each ingredient object and normalize its unit to gram/milliliter."""
    if not isinstance(raw_ingredients, list):
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.INVALID_VALUE,
            message="Parameter 'ingredients' must be an array.",
            parameter_name="ingredients",
        )
    if len(raw_ingredients) < 1:
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.INVALID_VALUE,
            message="Parameter 'ingredients' must contain at least one ingredient.",
            parameter_name="ingredients",
        )

    normalized_ingredients: list[dict[str, Any]] = []
    for index, raw_ingredient in enumerate(raw_ingredients):
        if not isinstance(raw_ingredient, dict):
            raise ToolValidationError(
                error_code=FunctionCallingErrorCode.INVALID_VALUE,
                message=f"Ingredient at index {index} must be a JSON object.",
                parameter_name="ingredients",
            )
        for required_field in ("name", "quantity", "unit"):
            if required_field not in raw_ingredient or raw_ingredient[required_field] is None:
                raise ToolValidationError(
                    error_code=FunctionCallingErrorCode.MISSING_PARAMETER,
                    message=(
                        f"Ingredient at index {index} is missing required parameter "
                        f"{required_field!r}."
                    ),
                    parameter_name=required_field,
                )

        raw_name = raw_ingredient.get("name")
        if not isinstance(raw_name, str) or not raw_name.strip():
            raise ToolValidationError(
                error_code=FunctionCallingErrorCode.INVALID_VALUE,
                message=f"Ingredient at index {index} must have a non-empty 'name'.",
                parameter_name="name",
            )
        quantity = validate_positive_finite_tool_number(
            raw_ingredient.get("quantity"),
            parameter_name="quantity",
        )
        unit = normalize_tool_unit_argument(raw_ingredient.get("unit"), parameter_name="unit")
        raw_id = raw_ingredient.get("id")
        ingredient_id = raw_id.strip() if isinstance(raw_id, str) and raw_id.strip() else None

        normalized_ingredients.append(
            {
                "id": ingredient_id,
                "name": raw_name.strip(),
                "quantity": quantity,
                "unit": unit,
            }
        )
    return normalized_ingredients


def coerce_catalog_entries_into_dictionaries(
    ingredient_catalog: Any,
) -> list[dict[str, Any]]:
    """Convert Pydantic catalog models (or dicts) into plain dictionaries."""
    if not isinstance(ingredient_catalog, list):
        raise ToolExecutionError("Ingredient catalog must be a list.")
    coerced_entries: list[dict[str, Any]] = []
    for raw_entry in ingredient_catalog:
        if isinstance(raw_entry, BaseModel):
            coerced_entries.append(raw_entry.model_dump())
        elif isinstance(raw_entry, dict):
            coerced_entries.append(raw_entry)
        else:
            raise ToolExecutionError("Ingredient catalog contains a malformed entry.")
    return coerced_entries


def find_matching_catalog_entry_for_ingredient(
    ingredient: dict[str, Any],
    catalog_entries: list[dict[str, Any]],
) -> dict[str, Any] | None:
    """Match by exact ID first, then case-insensitive exact label, then normalized substring."""
    ingredient_id = ingredient.get("id")
    if ingredient_id:
        for entry in catalog_entries:
            if entry.get("id") == ingredient_id:
                return entry

    normalized_name = normalize_ingredient_label_for_matching(ingredient["name"])
    for entry in catalog_entries:
        raw_label = entry.get("label")
        if isinstance(raw_label, str) and normalize_ingredient_label_for_matching(raw_label) == normalized_name:
            return entry

    if normalized_name:
        for entry in catalog_entries:
            raw_label = entry.get("label")
            if not isinstance(raw_label, str):
                continue
            normalized_label = normalize_ingredient_label_for_matching(raw_label)
            if (
                normalized_label
                and (
                    normalized_name in normalized_label
                    or normalized_label in normalized_name
                )
            ):
                return entry
    return None


def read_catalog_nutrition_values(entry: dict[str, Any]) -> dict[str, float]:
    """Read the four macronutrient/energy fields from a catalog entry safely."""
    raw_nutrition = entry.get("nutrition")
    if not isinstance(raw_nutrition, dict):
        raise ToolExecutionError("Ingredient catalog entry is missing nutrition data.")
    nutrition_values: dict[str, float] = {}
    for nutrient_name in ("calories", "carbs", "protein", "fats"):
        raw_value = raw_nutrition.get(nutrient_name, 0)
        if isinstance(raw_value, bool) or not isinstance(raw_value, (int, float)):
            raise ToolExecutionError("Ingredient catalog nutrition values are malformed.")
        numeric_value = float(raw_value)
        if not math.isfinite(numeric_value) or numeric_value < 0:
            raise ToolExecutionError("Ingredient catalog nutrition values are malformed.")
        nutrition_values[nutrient_name] = numeric_value
    return nutrition_values


def read_catalog_micronutrient_values(entry: dict[str, Any]) -> dict[str, float]:
    """Read optional micronutrient amounts from a catalog entry safely."""
    raw_micronutrients = entry.get("micronutrients")
    if raw_micronutrients is None:
        return {}
    if not isinstance(raw_micronutrients, dict):
        raise ToolExecutionError("Ingredient catalog micronutrients are malformed.")
    micronutrient_values: dict[str, float] = {}
    for nutrient_name, raw_value in raw_micronutrients.items():
        if isinstance(raw_value, bool) or not isinstance(raw_value, (int, float)):
            raise ToolExecutionError("Ingredient catalog micronutrients are malformed.")
        numeric_value = float(raw_value)
        if not math.isfinite(numeric_value) or numeric_value < 0:
            raise ToolExecutionError("Ingredient catalog micronutrients are malformed.")
        micronutrient_values[str(nutrient_name)] = numeric_value
    return micronutrient_values


def resolve_scale_ratio_between_ingredient_and_entry(
    ingredient: dict[str, Any],
    entry: dict[str, Any],
) -> float:
    """Compute ingredient_quantity / catalog_reference_quantity, validating units."""
    raw_entry_quantity = entry.get("quantity")
    if (
        isinstance(raw_entry_quantity, bool)
        or not isinstance(raw_entry_quantity, (int, float))
        or not math.isfinite(float(raw_entry_quantity))
        or float(raw_entry_quantity) <= 0
    ):
        raise ToolExecutionError("Ingredient catalog entry has an invalid reference quantity.")

    raw_entry_unit = entry.get("unit")
    if isinstance(raw_entry_unit, str):
        normalized_entry_unit = CANONICAL_UNIT_ALIASES.get(raw_entry_unit.strip().lower())
    else:
        normalized_entry_unit = None
    if normalized_entry_unit is None:
        raise ToolExecutionError("Ingredient catalog entry has an invalid reference unit.")
    if normalized_entry_unit != ingredient["unit"]:
        raise ToolExecutionError(
            "Ingredient unit does not match the matched catalog entry unit."
        )
    return ingredient["quantity"] / float(raw_entry_quantity)


def round_nutritional_values_to_two_decimals(
    raw_values: dict[str, float],
) -> dict[str, float]:
    """Round each nutritional value to two decimal places for stable JSON output."""
    return {key: round(value, 2) for key, value in raw_values.items()}


def execute_calculate_nutrition_tool(
    raw_arguments: str | dict[str, Any],
    ingredient_catalog: list[Any],
) -> dict[str, Any]:
    """Validate tool arguments, scale catalog nutrition, and return authoritative totals.

    Raises `ToolValidationError` for parsing/missing/invalid arguments and
    `ToolExecutionError` for empty/malformed/unmatched catalogs.
    """
    arguments = parse_tool_arguments_payload(raw_arguments)

    if "ingredients" not in arguments or arguments.get("ingredients") is None:
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.MISSING_PARAMETER,
            message="Missing required parameter 'ingredients'.",
            parameter_name="ingredients",
        )
    if "servings" not in arguments or arguments.get("servings") is None:
        raise ToolValidationError(
            error_code=FunctionCallingErrorCode.MISSING_PARAMETER,
            message="Missing required parameter 'servings'.",
            parameter_name="servings",
        )

    ingredients = validate_and_normalize_tool_ingredients(arguments.get("ingredients"))
    servings = validate_positive_finite_tool_number(
        arguments.get("servings"),
        parameter_name="servings",
    )

    catalog_entries = coerce_catalog_entries_into_dictionaries(ingredient_catalog)
    if not catalog_entries:
        raise ToolExecutionError("Ingredient catalog is empty; cannot calculate nutrition.")

    total_macronutrients: dict[str, float] = {
        "calories": 0.0,
        "carbs": 0.0,
        "protein": 0.0,
        "fats": 0.0,
    }
    total_micronutrients: dict[str, float] = {}
    allergen_set = set()
    unmatched_ingredient_names: list[str] = []
    matched_ingredient_count = 0

    for ingredient in ingredients:
        entry = find_matching_catalog_entry_for_ingredient(ingredient, catalog_entries)
        if entry is None:
            unmatched_ingredient_names.append(ingredient["name"])
            continue

        scale_ratio = resolve_scale_ratio_between_ingredient_and_entry(ingredient, entry)
        entry_macronutrients = read_catalog_nutrition_values(entry)
        for nutrient_name, entry_value in entry_macronutrients.items():
            total_macronutrients[nutrient_name] += entry_value * scale_ratio

        entry_micronutrients = read_catalog_micronutrient_values(entry)
        for nutrient_name, entry_value in entry_micronutrients.items():
            total_micronutrients[nutrient_name] = (
                total_micronutrients.get(nutrient_name, 0.0) + entry_value * scale_ratio
            )

        entry_allergens = entry.get("allergens", [])
        if isinstance(entry_allergens, list):
            for allergen in entry_allergens:
                if isinstance(allergen, str) and allergen.strip():
                    allergen_set.add(allergen.strip().lower())
        matched_ingredient_count += 1

    if matched_ingredient_count == 0:
        raise ToolExecutionError(
            "No ingredients matched the provided ingredient catalog."
        )

    per_serving_macronutrients = {
        nutrient_name: total_value / servings
        for nutrient_name, total_value in total_macronutrients.items()
    }
    per_serving_micronutrients = {
        nutrient_name: total_value / servings
        for nutrient_name, total_value in total_micronutrients.items()
    }

    return {
        "servings": servings,
        "perServing": round_nutritional_values_to_two_decimals(per_serving_macronutrients),
        "total": round_nutritional_values_to_two_decimals(total_macronutrients),
        "perServingMicronutrients": round_nutritional_values_to_two_decimals(
            per_serving_micronutrients
        ),
        "totalMicronutrients": round_nutritional_values_to_two_decimals(
            total_micronutrients
        ),
        "allergens": sorted(allergen_set),
        "unmatchedIngredients": unmatched_ingredient_names,
    }


def build_tool_arguments_from_request_payload(
    ingredients_input: list[Any],
    servings: float,
) -> dict[str, Any]:
    """Build canonical tool arguments from validated request ingredients and servings."""
    serialized_ingredients: list[dict[str, Any]] = []
    for raw_ingredient in ingredients_input:
        if isinstance(raw_ingredient, BaseModel):
            ingredient_dict = raw_ingredient.model_dump()
        elif isinstance(raw_ingredient, dict):
            ingredient_dict = raw_ingredient
        else:
            raise ToolValidationError(
                error_code=FunctionCallingErrorCode.INVALID_VALUE,
                message="Ingredient entry is malformed.",
                parameter_name="ingredients",
            )
        serialized_ingredients.append(ingredient_dict)
    return {"ingredients": serialized_ingredients, "servings": servings}
