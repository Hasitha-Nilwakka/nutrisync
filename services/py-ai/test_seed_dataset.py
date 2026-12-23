"""Integrity tests for the deterministic Part 2 Slice 1B seed dataset.

Loads services/go-api/database/seed/ingredients.json and recipes.json and enforces
every Section 4 acceptance criterion from docs/specs/part2/01b-rag-seed-and-embeddings.md.
"""

from __future__ import annotations

import importlib.util
import json
import math
import sys
from pathlib import Path
from typing import Any

import pytest

REPOSITORY_ROOT = Path(__file__).resolve().parents[2]
SEED_DIRECTORY = REPOSITORY_ROOT / "services" / "go-api" / "database" / "seed"
PUBLIC_RECIPE_IMAGE_DIRECTORY = REPOSITORY_ROOT / "public" / "images" / "recipes"
GENERATOR_SCRIPT_PATH = Path(__file__).resolve().parent / "scripts" / "generate_seed_dataset.py"

CANONICAL_CATEGORIES = {
    "produce",
    "dairy",
    "meat-seafood",
    "plant-protein",
    "grains-bakery",
    "pantry-spices",
    "oils-condiments",
    "frozen-other",
}
CANONICAL_ALLERGENS = {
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
REQUIRED_MACRO_KEYS = {"calories", "carbs", "protein", "fats"}
REQUIRED_MICRONUTRIENT_KEYS = {
    "vitamin_d_mcg",
    "vitamin_b12_mcg",
    "vitamin_c_mg",
    "iron_mg",
    "calcium_mg",
    "magnesium_mg",
    "potassium_mg",
    "sodium_mg",
    "fiber_g",
}
REQUIRED_INGREDIENT_KEYS = {
    "id",
    "label",
    "unit",
    "quantity",
    "category",
    "allergens",
    "nutrition",
    "micronutrients",
}
REQUIRED_RECIPE_KEYS = {
    "id",
    "title",
    "cuisine",
    "meal",
    "servings",
    "ingredients",
    "summary",
    "time",
    "difficulty_level",
    "dietary_tags",
    "allergens",
    "source",
    "img",
    "preparation",
    "nutrition",
    "enhanced_nutrition",
}
ENHANCED_NUTRITION_KEYS = {
    "glycemic_index",
    "antioxidant_profile",
    "nutrient_density_score",
    "processing_level",
    "environmental_impact",
    "satiety_index",
}
MEAL_TYPES = {"breakfast", "lunch", "dinner", "snack"}
DIFFICULTY_LEVELS = {"easy", "medium", "hard"}
ALLOWED_DIETARY_TAGS = {
    "vegan",
    "vegetarian",
    "pescatarian",
    "gluten-free",
    "dairy-free",
    "high-protein",
    "low-carb",
    "low-fat",
    "mediterranean",
    "omnivore",
}
SENSORY_LEVELS = {"low", "medium", "high"}
PROCESSING_LEVELS = {"minimally processed", "processed", "ultra-processed"}
ANIMAL_ALLERGENS = {"milk-dairy", "eggs", "fish", "shellfish"}
SEAFOOD_ALLERGENS = {"fish", "shellfish"}


def load_json_dataset(file_path: Path) -> list[dict[str, Any]]:
    """Load one generated seed JSON file and assert it is a non-empty list of objects."""
    assert file_path.is_file(), f"Missing generated dataset file: {file_path}"
    payload = json.loads(file_path.read_text(encoding="utf-8"))
    assert isinstance(payload, list), f"{file_path.name} must contain a JSON array"
    assert all(isinstance(entry, dict) for entry in payload), f"{file_path.name} entries must be objects"
    return payload


@pytest.fixture(scope="module")
def ingredients() -> list[dict[str, Any]]:
    return load_json_dataset(SEED_DIRECTORY / "ingredients.json")


@pytest.fixture(scope="module")
def recipes() -> list[dict[str, Any]]:
    return load_json_dataset(SEED_DIRECTORY / "recipes.json")


@pytest.fixture(scope="module")
def ingredient_by_id(ingredients: list[dict[str, Any]]) -> dict[str, dict[str, Any]]:
    return {ingredient["id"]: ingredient for ingredient in ingredients}


def test_ingredient_dataset_meets_count_uniqueness_and_category_coverage(ingredients: list[dict[str, Any]]) -> None:
    assert len(ingredients) >= 520
    ids = [ingredient["id"] for ingredient in ingredients]
    labels = [ingredient["label"] for ingredient in ingredients]
    assert len(ids) == len(set(ids)), "Duplicate ingredient IDs found"
    assert len(labels) == len(set(labels)), "Duplicate ingredient labels found"
    assert all(isinstance(label, str) and label.strip() == label and label for label in labels)
    categories = {ingredient["category"] for ingredient in ingredients}
    assert categories == CANONICAL_CATEGORIES


def test_ingredient_entries_match_canonical_schema_and_units(ingredients: list[dict[str, Any]]) -> None:
    for ingredient in ingredients:
        assert set(ingredient.keys()) == REQUIRED_INGREDIENT_KEYS, ingredient.get("id")
        assert ingredient["unit"] in {"gram", "milliliter"}, ingredient["id"]
        assert ingredient["quantity"] == 100, ingredient["id"]
        assert isinstance(ingredient["category"], str) and ingredient["category"] in CANONICAL_CATEGORIES
        allergens = ingredient["allergens"]
        assert isinstance(allergens, list) and len(allergens) == len(set(allergens))
        assert set(allergens).issubset(CANONICAL_ALLERGENS), ingredient["id"]
        nutrition = ingredient["nutrition"]
        assert set(nutrition.keys()) == REQUIRED_MACRO_KEYS, ingredient["id"]
        for key in REQUIRED_MACRO_KEYS:
            value = nutrition[key]
            assert isinstance(value, (int, float)) and not isinstance(value, bool), ingredient["id"]
            assert math.isfinite(value) and value >= 0, ingredient["id"]
        micronutrients = ingredient["micronutrients"]
        assert set(micronutrients.keys()) == REQUIRED_MICRONUTRIENT_KEYS, ingredient["id"]
        for key, value in micronutrients.items():
            assert isinstance(value, (int, float)) and not isinstance(value, bool), (ingredient["id"], key)
            assert math.isfinite(value) and value >= 0, (ingredient["id"], key)


def test_recipe_dataset_meets_count_uniqueness_cuisine_and_meal_coverage(recipes: list[dict[str, Any]]) -> None:
    assert len(recipes) >= 520
    ids = [recipe["id"] for recipe in recipes]
    titles = [recipe["title"] for recipe in recipes]
    assert len(ids) == len(set(ids)), "Duplicate recipe IDs found"
    assert len(titles) == len(set(titles)), "Duplicate recipe titles found"
    assert all(isinstance(title, str) and title.strip() for title in titles)
    cuisines = {recipe["cuisine"] for recipe in recipes}
    assert len(cuisines) >= 12
    meals = {recipe["meal"] for recipe in recipes}
    assert meals == MEAL_TYPES


def test_recipe_entries_match_canonical_schema_and_references(
    recipes: list[dict[str, Any]],
    ingredient_by_id: dict[str, dict[str, Any]],
) -> None:
    for recipe in recipes:
        assert set(recipe.keys()) == REQUIRED_RECIPE_KEYS, recipe.get("id")
        assert isinstance(recipe["servings"], int) and not isinstance(recipe["servings"], bool)
        assert recipe["servings"] >= 1
        assert isinstance(recipe["time"], int) and not isinstance(recipe["time"], bool) and recipe["time"] > 0
        assert recipe["difficulty_level"] in DIFFICULTY_LEVELS, recipe["id"]
        assert isinstance(recipe["summary"], str) and len(recipe["summary"].strip()) > 0
        assert recipe["source"] == "my-rag-database"
        assert isinstance(recipe["cuisine"], str) and recipe["cuisine"].strip()
        assert recipe["meal"] in MEAL_TYPES
        ingredient_lines = recipe["ingredients"]
        assert isinstance(ingredient_lines, list) and ingredient_lines
        recipe_ingredient_ids: set[str] = set()
        for line in ingredient_lines:
            assert set(line.keys()) == {"id", "name", "quantity"}, recipe["id"]
            ingredient_id = line["id"]
            assert ingredient_id in ingredient_by_id, (recipe["id"], ingredient_id)
            assert ingredient_id not in recipe_ingredient_ids, (recipe["id"], ingredient_id)
            recipe_ingredient_ids.add(ingredient_id)
            assert line["name"] == ingredient_by_id[ingredient_id]["label"], (recipe["id"], ingredient_id)
            quantity = line["quantity"]
            assert isinstance(quantity, (int, float)) and not isinstance(quantity, bool)
            assert math.isfinite(quantity) and quantity > 0, (recipe["id"], ingredient_id)
        preparation = recipe["preparation"]
        assert isinstance(preparation, list) and preparation
        referenced_in_preparation: set[str] = set()
        for step in preparation:
            assert set(step.keys()) == {"step", "description", "ingredients"}, recipe["id"]
            assert isinstance(step["step"], str) and step["step"].strip()
            assert isinstance(step["description"], str) and step["description"].strip()
            assert isinstance(step["ingredients"], list) and step["ingredients"]
            for preparation_ingredient_id in step["ingredients"]:
                assert preparation_ingredient_id in recipe_ingredient_ids, (recipe["id"], preparation_ingredient_id)
                referenced_in_preparation.add(preparation_ingredient_id)
        assert referenced_in_preparation == recipe_ingredient_ids, recipe["id"]
        tags = recipe["dietary_tags"]
        assert isinstance(tags, list) and len(tags) == len(set(tags)) and tags
        assert set(tags).issubset(ALLOWED_DIETARY_TAGS), (recipe["id"], tags)
        allergens = recipe["allergens"]
        assert isinstance(allergens, list) and len(allergens) == len(set(allergens))
        assert set(allergens).issubset(CANONICAL_ALLERGENS), (recipe["id"], allergens)
        nutrition = recipe["nutrition"]
        assert set(nutrition.keys()) == REQUIRED_MACRO_KEYS, recipe["id"]
        for key in REQUIRED_MACRO_KEYS:
            value = nutrition[key]
            assert isinstance(value, (int, float)) and not isinstance(value, bool)
            assert math.isfinite(value) and value >= 0, (recipe["id"], key)


def test_recipe_images_resolve_to_local_svg_files(recipes: list[dict[str, Any]]) -> None:
    resolved_directory = PUBLIC_RECIPE_IMAGE_DIRECTORY.resolve()
    for recipe in recipes:
        image_reference = recipe["img"]
        assert isinstance(image_reference, str) and image_reference.startswith("/images/recipes/")
        image_filename = image_reference.removeprefix("/images/recipes/")
        assert image_filename and "/" not in image_filename and "\\" not in image_filename and ".." not in image_filename
        image_path = (resolved_directory / image_filename).resolve()
        assert image_path.parent == resolved_directory, (recipe["id"], image_reference)
        assert image_path.is_file(), (recipe["id"], image_reference)
        assert image_path.suffix.lower() == ".svg", (recipe["id"], image_reference)


def test_recipe_allergens_equal_exact_ingredient_allergen_union(
    recipes: list[dict[str, Any]],
    ingredient_by_id: dict[str, dict[str, Any]],
) -> None:
    for recipe in recipes:
        expected_allergens: set[str] = set()
        for line in recipe["ingredients"]:
            expected_allergens.update(ingredient_by_id[line["id"]]["allergens"])
        assert set(recipe["allergens"]) == expected_allergens, recipe["id"]


def _recipe_contains_animal_flesh_or_dairy(
    recipe: dict[str, Any],
    ingredient_by_id: dict[str, dict[str, Any]],
) -> bool:
    """Return True when recipe contains animal flesh, dairy/eggs, honey, or seafood."""
    for line in recipe["ingredients"]:
        ingredient = ingredient_by_id[line["id"]]
        if ingredient["category"] == "meat-seafood":
            return True
        if ingredient["label"] == "honey":
            return True
        if set(ingredient["allergens"]).intersection(ANIMAL_ALLERGENS):
            return True
    return False


def _recipe_contains_land_meat(
    recipe: dict[str, Any],
    ingredient_by_id: dict[str, dict[str, Any]],
) -> bool:
    """Return True when recipe contains a meat ingredient (not fish or shellfish)."""
    for line in recipe["ingredients"]:
        ingredient = ingredient_by_id[line["id"]]
        if ingredient["category"] == "meat-seafood" and not set(ingredient["allergens"]).intersection(SEAFOOD_ALLERGENS):
            return True
    return False


def test_recipe_dietary_tags_have_no_contradictions(
    recipes: list[dict[str, Any]],
    ingredient_by_id: dict[str, dict[str, Any]],
) -> None:
    for recipe in recipes:
        tags = set(recipe["dietary_tags"])
        allergens = set(recipe["allergens"])
        ingredient_allergens: set[str] = set()
        for line in recipe["ingredients"]:
            ingredient_allergens.update(ingredient_by_id[line["id"]]["allergens"])
        assert allergens == ingredient_allergens, recipe["id"]
        if "vegan" in tags:
            assert not _recipe_contains_animal_flesh_or_dairy(recipe, ingredient_by_id), recipe["id"]
            assert "vegetarian" in tags, recipe["id"]
        if "vegetarian" in tags:
            assert not _recipe_contains_land_meat(recipe, ingredient_by_id), recipe["id"]
            for line in recipe["ingredients"]:
                ingredient = ingredient_by_id[line["id"]]
                assert ingredient["category"] != "meat-seafood", (recipe["id"], line["id"])
                assert not set(ingredient["allergens"]).intersection(SEAFOOD_ALLERGENS), (recipe["id"], line["id"])
                assert ingredient["label"] != "honey" or "vegan" not in tags, recipe["id"]
        if "pescatarian" in tags:
            assert not _recipe_contains_land_meat(recipe, ingredient_by_id), recipe["id"]
        if "gluten-free" in tags:
            assert "wheat-gluten" not in allergens, recipe["id"]
            assert "wheat-gluten" not in ingredient_allergens, recipe["id"]
        if "dairy-free" in tags:
            assert "milk-dairy" not in allergens, recipe["id"]
            assert "milk-dairy" not in ingredient_allergens, recipe["id"]


def test_recipe_nutrition_matches_ingredient_math_within_tolerance(
    recipes: list[dict[str, Any]],
    ingredient_by_id: dict[str, dict[str, Any]],
) -> None:
    for recipe in recipes:
        totals = {key: 0.0 for key in REQUIRED_MACRO_KEYS}
        for line in recipe["ingredients"]:
            ingredient_nutrition = ingredient_by_id[line["id"]]["nutrition"]
            quantity_factor = float(line["quantity"]) / 100.0
            for key in REQUIRED_MACRO_KEYS:
                totals[key] += float(ingredient_nutrition[key]) * quantity_factor
        servings = float(recipe["servings"])
        for key in REQUIRED_MACRO_KEYS:
            expected_per_serving = totals[key] / servings
            actual_per_serving = float(recipe["nutrition"][key])
            assert abs(actual_per_serving - expected_per_serving) <= 1.0, (
                recipe["id"],
                key,
                actual_per_serving,
                expected_per_serving,
            )


def test_recipe_enhanced_nutrition_matches_q5_schema(recipes: list[dict[str, Any]]) -> None:
    for recipe in recipes:
        enhanced = recipe["enhanced_nutrition"]
        assert set(enhanced.keys()) == ENHANCED_NUTRITION_KEYS, recipe["id"]
        glycemic_index = enhanced["glycemic_index"]
        assert isinstance(glycemic_index, (int, float)) and not isinstance(glycemic_index, bool)
        assert 0 <= glycemic_index <= 100, recipe["id"]
        antioxidant = enhanced["antioxidant_profile"]
        assert set(antioxidant.keys()) == {"polyphenols", "flavonoids", "carotenoids"}, recipe["id"]
        assert all(level in SENSORY_LEVELS for level in antioxidant.values()), recipe["id"]
        nutrient_density = enhanced["nutrient_density_score"]
        assert isinstance(nutrient_density, (int, float)) and not isinstance(nutrient_density, bool)
        assert 0 <= nutrient_density <= 10, recipe["id"]
        assert enhanced["processing_level"] in PROCESSING_LEVELS, recipe["id"]
        environmental = enhanced["environmental_impact"]
        assert set(environmental.keys()) == {"carbon_footprint", "water_usage"}, recipe["id"]
        assert all(level in SENSORY_LEVELS for level in environmental.values()), recipe["id"]
        satiety_index = enhanced["satiety_index"]
        assert isinstance(satiety_index, (int, float)) and not isinstance(satiety_index, bool)
        assert 0 <= satiety_index <= 100, recipe["id"]


def load_generator_module() -> Any:
    """Load the deterministic generator script as an importable module."""
    specification = importlib.util.spec_from_file_location("generate_seed_dataset", GENERATOR_SCRIPT_PATH)
    assert specification is not None and specification.loader is not None
    module = importlib.util.module_from_spec(specification)
    sys.modules[specification.name] = module
    specification.loader.exec_module(module)
    return module


def test_generator_is_deterministic_and_matches_written_dataset(
    ingredients: list[dict[str, Any]],
    recipes: list[dict[str, Any]],
) -> None:
    generator_module = load_generator_module()
    generated_ingredients, generated_recipes = generator_module.build_seed_dataset()
    assert generated_ingredients == ingredients
    assert generated_recipes == recipes
    repeated_ingredients, repeated_recipes = generator_module.build_seed_dataset()
    assert repeated_ingredients == generated_ingredients
    assert repeated_recipes == generated_recipes


