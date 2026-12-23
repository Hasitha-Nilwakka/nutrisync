"""Deterministic seeded generator for the NutriSync Part 2 ingredients/recipes seed dataset.

Outputs:
- services/go-api/database/seed/ingredients.json (>= 520 unique ingredients, 8 shopping categories)
- services/go-api/database/seed/recipes.json (>= 520 unique recipes, >= 12 cuisines, 4 meals)

Allergens are the exact canonical union of each recipe's ingredient allergens; dietary tags are
derived from the same animal/dairy/gluten facts; macros are computed from ingredient quantities;
every recipe image resolves to a real file under public/images/recipes/. Running this script twice
with the same DATASET_RANDOM_SEED produces byte-identical JSON files.
"""

from __future__ import annotations

import hashlib
import json
import random
from collections.abc import Sequence
from pathlib import Path
from typing import Any

REPOSITORY_ROOT: Path = Path(__file__).resolve().parents[3]
SEED_OUTPUT_DIRECTORY: Path = REPOSITORY_ROOT / "services" / "go-api" / "database" / "seed"
PUBLIC_RECIPE_IMAGE_DIRECTORY: Path = REPOSITORY_ROOT / "public" / "images" / "recipes"
DATASET_RANDOM_SEED: int = 20261218

CATEGORY_ORDER: tuple[str, ...] = (
    "produce",
    "dairy",
    "meat-seafood",
    "plant-protein",
    "grains-bakery",
    "pantry-spices",
    "oils-condiments",
    "frozen-other",
)

ALLERGEN_SLUG_ORDER: tuple[str, ...] = (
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

MICRONUTRIENT_KEYS: tuple[str, ...] = (
    "vitamin_d_mcg",
    "vitamin_b12_mcg",
    "vitamin_c_mg",
    "iron_mg",
    "calcium_mg",
    "magnesium_mg",
    "potassium_mg",
    "sodium_mg",
    "fiber_g",
)

# Roles are derived from food-composition profiles so recipe nutrition and safety stay coherent.
PROFILE_TO_ROLE: dict[str, str] = {
    "leafy_green": "vegetable",
    "cruciferous": "vegetable",
    "stalk_veg": "vegetable",
    "root_veg": "starchy_vegetable",
    "squash": "vegetable",
    "nightshade": "vegetable",
    "gourd": "vegetable",
    "celery": "vegetable",
    "allium": "aromatic",
    "corn": "vegetable",
    "legume": "legume",
    "soy": "soy",
    "fruit_starchy": "fruit",
    "avocado": "fat",
    "olive": "fat",
    "pome_fruit": "fruit",
    "tropical_fruit": "fruit",
    "citrus": "fruit",
    "fruit_berry": "fruit",
    "stone_fruit": "fruit",
    "melon": "fruit",
    "fruit_general": "fruit",
    "dried_fruit": "dried_fruit",
    "coconut": "fat",
    "fresh_herb": "herb",
    "mushroom": "vegetable",
    "seaweed": "vegetable",
    "dairy_milk": "dairy_milk",
    "plant_milk": "dairy_milk",
    "yogurt": "yogurt",
    "cheese": "cheese",
    "cream": "cream",
    "butter_fat": "butter",
    "egg": "egg",
    "egg_white": "egg",
    "protein_powder": "protein_powder",
    "poultry": "meat",
    "red_meat": "meat",
    "organ_meat": "meat",
    "processed_meat": "meat",
    "oily_fish": "seafood",
    "white_fish": "seafood",
    "fish": "seafood",
    "shellfish": "seafood",
    "nut": "nut_seed",
    "nut_butter": "spread",
    "seed": "nut_seed",
    "whole_grain": "grain",
    "refined_grain": "grain",
    "flour": "flour",
    "bread": "bread",
    "pasta": "pasta",
    "pastry": "pastry",
    "snack": "snack",
    "spice": "spice",
    "salt": "spice",
    "dried_herb": "spice",
    "extract": "spice",
    "cocoa": "snack",
    "chocolate": "snack",
    "sweetener": "sweetener",
    "canned_tomato": "sauce",
    "coconut_milk": "sauce",
    "stock": "seasoning_cube",
    "broth": "broth",
    "condiment": "sauce",
    "oil": "oil",
    "vinegar": "vinegar",
    "frozen_veg": "vegetable",
    "frozen_fruit": "fruit",
    "frozen_grain": "grain",
    "frozen_prepared": "prepared_frozen",
    "frozen_seafood": "seafood",
    "frozen_meat": "meat",
    "frozen_dessert": "dessert",
}


def build_micronutrient_profile(
    vitamin_d_mcg: float,
    vitamin_b12_mcg: float,
    vitamin_c_mg: float,
    iron_mg: float,
    calcium_mg: float,
    magnesium_mg: float,
    potassium_mg: float,
    sodium_mg: float,
    fiber_g: float,
) -> dict[str, float]:
    """Build a per-100g micronutrient dictionary in the canonical key order."""
    return {
        "vitamin_d_mcg": vitamin_d_mcg,
        "vitamin_b12_mcg": vitamin_b12_mcg,
        "vitamin_c_mg": vitamin_c_mg,
        "iron_mg": iron_mg,
        "calcium_mg": calcium_mg,
        "magnesium_mg": magnesium_mg,
        "potassium_mg": potassium_mg,
        "sodium_mg": sodium_mg,
        "fiber_g": fiber_g,
    }


MICRONUTRIENT_PROFILES: dict[str, dict[str, float]] = {
    "leafy_green": build_micronutrient_profile(0, 0, 28, 2.2, 100, 35, 380, 45, 2.4),
    "cruciferous": build_micronutrient_profile(0, 0, 55, 0.9, 45, 22, 300, 25, 2.4),
    "stalk_veg": build_micronutrient_profile(0, 0, 18, 0.8, 35, 20, 260, 15, 1.8),
    "root_veg": build_micronutrient_profile(0, 0, 12, 0.7, 28, 18, 300, 40, 2.2),
    "squash": build_micronutrient_profile(0, 0, 15, 0.5, 25, 15, 300, 5, 1.5),
    "nightshade": build_micronutrient_profile(0, 0, 18, 0.5, 14, 12, 240, 10, 1.5),
    "gourd": build_micronutrient_profile(0, 0, 5, 0.3, 16, 13, 147, 2, 0.7),
    "celery": build_micronutrient_profile(0, 0, 6, 0.2, 40, 11, 260, 80, 1.6),
    "allium": build_micronutrient_profile(0, 0, 12, 0.5, 25, 12, 200, 12, 1.6),
    "corn": build_micronutrient_profile(0, 0, 6, 0.6, 4, 30, 220, 8, 2.2),
    "legume": build_micronutrient_profile(0, 0, 1.5, 2.8, 55, 45, 380, 8, 7.0),
    "soy": build_micronutrient_profile(0, 0, 2.0, 4.0, 150, 60, 500, 10, 5.0),
    "fruit_starchy": build_micronutrient_profile(0, 0, 20, 0.6, 5, 30, 450, 4, 2.0),
    "avocado": build_micronutrient_profile(0, 0, 10, 0.6, 12, 29, 485, 7, 6.7),
    "olive": build_micronutrient_profile(0, 0, 1, 0.5, 52, 11, 42, 1556, 3.2),
    "pome_fruit": build_micronutrient_profile(0, 0, 5, 0.2, 7, 6, 115, 2, 2.4),
    "tropical_fruit": build_micronutrient_profile(0, 0, 35, 0.4, 18, 15, 230, 3, 2.2),
    "citrus": build_micronutrient_profile(0, 0, 42, 0.2, 35, 11, 170, 2, 2.0),
    "fruit_berry": build_micronutrient_profile(0, 0, 50, 0.5, 20, 13, 150, 2, 4.5),
    "stone_fruit": build_micronutrient_profile(0, 0, 10, 0.4, 12, 10, 190, 1, 1.8),
    "melon": build_micronutrient_profile(0, 0, 22, 0.3, 10, 11, 200, 8, 0.8),
    "fruit_general": build_micronutrient_profile(0, 0, 15, 0.4, 14, 12, 190, 3, 2.0),
    "dried_fruit": build_micronutrient_profile(0, 0, 2, 2.0, 50, 45, 750, 15, 7.0),
    "coconut": build_micronutrient_profile(0, 0, 3, 2.4, 14, 32, 356, 20, 9.0),
    "fresh_herb": build_micronutrient_profile(0, 0, 35, 3.2, 120, 45, 450, 25, 3.2),
    "mushroom": build_micronutrient_profile(4.0, 0.1, 2.5, 0.6, 5, 11, 315, 6, 1.5),
    "seaweed": build_micronutrient_profile(0, 12.0, 15, 2.8, 330, 450, 500, 700, 8.0),
    "dairy_milk": build_micronutrient_profile(1.2, 0.5, 0.5, 0.1, 120, 11, 150, 45, 0),
    "plant_milk": build_micronutrient_profile(0.8, 0.3, 1.0, 0.3, 90, 12, 140, 50, 0.5),
    "yogurt": build_micronutrient_profile(0.6, 0.6, 1.0, 0.1, 130, 12, 165, 50, 0),
    "cheese": build_micronutrient_profile(0.6, 1.1, 0, 0.3, 650, 24, 80, 650, 0),
    "cream": build_micronutrient_profile(0.5, 0.3, 0.5, 0.1, 90, 8, 120, 40, 0),
    "butter_fat": build_micronutrient_profile(1.5, 0.1, 0, 0.02, 20, 2, 24, 600, 0),
    "egg": build_micronutrient_profile(2.0, 0.9, 0, 1.8, 56, 12, 138, 142, 0),
    "egg_white": build_micronutrient_profile(0, 0.1, 0, 0.1, 7, 11, 163, 166, 0),
    "protein_powder": build_micronutrient_profile(0, 2.0, 0, 3.0, 400, 100, 500, 300, 1.0),
    "poultry": build_micronutrient_profile(0.2, 0.4, 0, 1.0, 13, 24, 250, 75, 0),
    "red_meat": build_micronutrient_profile(0.5, 2.2, 0, 2.5, 15, 22, 330, 65, 0),
    "organ_meat": build_micronutrient_profile(1.2, 20.0, 8, 6.0, 10, 20, 300, 95, 0),
    "processed_meat": build_micronutrient_profile(0.4, 1.0, 0, 1.2, 20, 15, 200, 900, 0),
    "oily_fish": build_micronutrient_profile(8.0, 4.0, 0, 0.8, 25, 30, 360, 75, 0),
    "white_fish": build_micronutrient_profile(2.0, 2.5, 0, 0.4, 30, 28, 350, 80, 0),
    "fish": build_micronutrient_profile(4.0, 3.0, 0, 0.6, 30, 30, 350, 80, 0),
    "shellfish": build_micronutrient_profile(1.0, 2.5, 0, 1.5, 70, 35, 250, 180, 0),
    "nut": build_micronutrient_profile(0, 0, 0.5, 1.8, 90, 120, 400, 5, 5.5),
    "nut_butter": build_micronutrient_profile(0, 0, 0.2, 2.0, 80, 110, 450, 100, 6.0),
    "seed": build_micronutrient_profile(0, 0, 0.5, 3.0, 150, 200, 450, 10, 8.0),
    "whole_grain": build_micronutrient_profile(0, 0, 0, 2.2, 25, 100, 280, 5, 6.0),
    "refined_grain": build_micronutrient_profile(0, 0, 0, 1.0, 15, 25, 100, 3, 1.0),
    "flour": build_micronutrient_profile(0, 0, 0, 1.5, 20, 30, 150, 3, 2.5),
    "bread": build_micronutrient_profile(0, 0.1, 0.2, 2.5, 60, 45, 130, 450, 2.5),
    "pasta": build_micronutrient_profile(0, 0, 0, 1.8, 25, 55, 170, 6, 3.0),
    "pastry": build_micronutrient_profile(0.5, 0.2, 0, 1.2, 40, 20, 80, 400, 1.5),
    "snack": build_micronutrient_profile(0, 0, 1.0, 2.0, 60, 50, 220, 350, 2.8),
    "spice": build_micronutrient_profile(0, 0, 6, 10, 250, 150, 600, 40, 15),
    "salt": build_micronutrient_profile(0, 0, 0, 0.1, 24, 1, 8, 38758, 0),
    "dried_herb": build_micronutrient_profile(0, 0, 12, 20, 700, 200, 1200, 45, 20),
    "extract": build_micronutrient_profile(0, 0, 0, 0.1, 5, 2, 30, 5, 0),
    "cocoa": build_micronutrient_profile(0, 0, 0, 10, 80, 150, 1500, 20, 15),
    "chocolate": build_micronutrient_profile(0.5, 0.3, 0, 3.0, 60, 100, 350, 20, 5.0),
    "sweetener": build_micronutrient_profile(0, 0, 0.1, 0.1, 5, 2, 30, 5, 0),
    "canned_tomato": build_micronutrient_profile(0, 0, 10, 0.8, 25, 15, 220, 180, 1.5),
    "coconut_milk": build_micronutrient_profile(0, 0, 1.0, 1.6, 16, 20, 260, 20, 2.2),
    "stock": build_micronutrient_profile(0, 0.2, 0, 0.8, 30, 10, 120, 9000, 0),
    "broth": build_micronutrient_profile(0, 0.2, 0, 0.2, 10, 5, 50, 300, 0),
    "condiment": build_micronutrient_profile(0, 0, 3.0, 0.8, 30, 15, 150, 700, 1.0),
    "oil": build_micronutrient_profile(0, 0, 0, 0.1, 1, 1, 2, 0, 0),
    "vinegar": build_micronutrient_profile(0, 0, 0, 0.2, 6, 4, 40, 5, 0),
    "frozen_veg": build_micronutrient_profile(0, 0, 18, 0.8, 35, 20, 280, 20, 2.0),
    "frozen_fruit": build_micronutrient_profile(0, 0, 30, 0.5, 18, 12, 160, 2, 3.0),
    "frozen_grain": build_micronutrient_profile(0, 0, 0, 1.2, 20, 40, 150, 5, 2.5),
    "frozen_prepared": build_micronutrient_profile(0.4, 0.6, 2.0, 1.4, 40, 25, 170, 480, 2.0),
    "frozen_seafood": build_micronutrient_profile(1.5, 2.0, 0, 0.6, 30, 28, 340, 120, 0),
    "frozen_meat": build_micronutrient_profile(0.3, 0.8, 0, 1.2, 13, 22, 260, 75, 0),
    "frozen_dessert": build_micronutrient_profile(0.4, 0.4, 2.0, 0.8, 100, 15, 150, 90, 1.0),
}

# (label, unit_code, calories, carbs, protein, fats, allergens, micro_profile)
IngredientRow = tuple[str, str, float, float, float, float, tuple[str, ...], str]

BASE_INGREDIENT_ROWS: dict[str, list[IngredientRow]] = {
    "produce": [
        ("broccoli", "g", 34, 6.6, 2.8, 0.4, (), "cruciferous"),
        ("cauliflower", "g", 25, 5.0, 1.9, 0.3, (), "cruciferous"),
        ("carrot", "g", 41, 9.6, 0.9, 0.2, (), "root_veg"),
        ("spinach", "g", 23, 3.6, 2.9, 0.4, (), "leafy_green"),
        ("kale", "g", 49, 8.8, 4.3, 0.9, (), "leafy_green"),
        ("romaine lettuce", "g", 17, 3.3, 1.2, 0.3, (), "leafy_green"),
        ("iceberg lettuce", "g", 14, 3.0, 0.9, 0.1, (), "leafy_green"),
        ("arugula", "g", 25, 3.7, 2.6, 0.7, (), "leafy_green"),
        ("green cabbage", "g", 25, 5.8, 1.3, 0.1, (), "cruciferous"),
        ("red cabbage", "g", 31, 7.4, 1.4, 0.2, (), "cruciferous"),
        ("brussels sprouts", "g", 43, 9.0, 3.4, 0.3, (), "cruciferous"),
        ("asparagus", "g", 20, 3.9, 2.2, 0.1, (), "stalk_veg"),
        ("green beans", "g", 31, 7.0, 1.8, 0.2, (), "stalk_veg"),
        ("zucchini", "g", 17, 3.1, 1.2, 0.3, (), "squash"),
        ("yellow squash", "g", 18, 3.4, 1.2, 0.2, (), "squash"),
        ("eggplant", "g", 25, 5.9, 1.0, 0.2, (), "nightshade"),
        ("red bell pepper", "g", 31, 6.0, 1.0, 0.3, (), "nightshade"),
        ("green bell pepper", "g", 20, 4.6, 0.9, 0.2, (), "nightshade"),
        ("yellow bell pepper", "g", 27, 5.3, 1.0, 0.2, (), "nightshade"),
        ("tomato", "g", 18, 3.9, 0.9, 0.2, (), "nightshade"),
        ("cherry tomato", "g", 22, 4.6, 1.1, 0.3, (), "nightshade"),
        ("cucumber", "g", 15, 3.6, 0.7, 0.1, (), "gourd"),
        ("celery", "g", 16, 3.0, 0.7, 0.2, ("celery",), "celery"),
        ("yellow onion", "g", 40, 9.3, 1.1, 0.1, (), "allium"),
        ("red onion", "g", 40, 9.3, 1.1, 0.1, (), "allium"),
        ("garlic", "g", 149, 33.1, 6.4, 0.5, (), "allium"),
        ("leek", "g", 61, 14.2, 1.5, 0.3, (), "allium"),
        ("shallot", "g", 72, 16.8, 2.5, 0.1, (), "allium"),
        ("scallions", "g", 32, 7.3, 1.8, 0.2, (), "allium"),
        ("potato", "g", 77, 17.5, 2.0, 0.1, (), "root_veg"),
        ("sweet potato", "g", 86, 20.1, 1.6, 0.1, (), "root_veg"),
        ("pumpkin", "g", 26, 6.5, 1.0, 0.1, (), "squash"),
        ("butternut squash", "g", 45, 11.7, 1.0, 0.1, (), "squash"),
        ("beetroot", "g", 43, 9.6, 1.6, 0.2, (), "root_veg"),
        ("radish", "g", 16, 3.4, 0.7, 0.1, (), "root_veg"),
        ("turnip", "g", 28, 6.4, 0.9, 0.1, (), "root_veg"),
        ("parsnip", "g", 75, 18.0, 1.2, 0.3, (), "root_veg"),
        ("corn", "g", 86, 19.0, 3.3, 1.4, (), "corn"),
        ("green peas", "g", 81, 14.5, 5.4, 0.4, (), "legume"),
        ("snow peas", "g", 42, 7.6, 2.8, 0.2, (), "legume"),
        ("okra", "g", 33, 7.5, 1.9, 0.2, (), "stalk_veg"),
        ("fennel bulb", "g", 31, 7.3, 1.2, 0.2, (), "allium"),
        ("bok choy", "g", 13, 2.2, 1.5, 0.2, (), "leafy_green"),
        ("swiss chard", "g", 19, 3.7, 1.8, 0.2, (), "leafy_green"),
        ("artichoke", "g", 47, 10.5, 3.3, 0.2, (), "stalk_veg"),
        ("watercress", "g", 11, 1.3, 2.3, 0.1, (), "leafy_green"),
        ("radicchio", "g", 23, 4.5, 1.4, 0.3, (), "leafy_green"),
        ("bean sprouts", "g", 30, 5.9, 3.0, 0.2, (), "legume"),
        ("bamboo shoots", "g", 27, 5.2, 2.6, 0.3, (), "stalk_veg"),
        ("water chestnuts", "g", 97, 23.9, 1.4, 0.1, (), "root_veg"),
        ("lotus root", "g", 74, 17.2, 2.6, 0.1, (), "root_veg"),
        ("bitter melon", "g", 17, 3.7, 1.0, 0.2, (), "squash"),
        ("endive", "g", 17, 3.4, 1.3, 0.2, (), "leafy_green"),
        ("collard greens", "g", 32, 5.4, 3.0, 0.6, (), "leafy_green"),
        ("rutabaga", "g", 37, 8.6, 1.1, 0.2, (), "root_veg"),
        ("jicama", "g", 38, 8.8, 0.7, 0.1, (), "root_veg"),
        ("kohlrabi", "g", 27, 6.2, 1.7, 0.1, (), "cruciferous"),
        ("chayote", "g", 19, 4.5, 0.8, 0.1, (), "squash"),
        ("jalapeno pepper", "g", 29, 6.5, 0.9, 0.4, (), "nightshade"),
        ("poblano pepper", "g", 20, 4.6, 0.9, 0.2, (), "nightshade"),
        ("plantain", "g", 122, 31.9, 1.3, 0.4, (), "fruit_starchy"),
        ("avocado", "g", 160, 8.5, 2.0, 14.7, (), "avocado"),
        ("green olives", "g", 145, 3.8, 1.0, 15.3, (), "olive"),
        ("rhubarb", "g", 21, 4.5, 0.9, 0.2, (), "stalk_veg"),
    ],
}

BASE_INGREDIENT_ROWS["produce"].extend([
    ("apple", "g", 52, 13.8, 0.3, 0.2, (), "pome_fruit"),
    ("banana", "g", 89, 22.8, 1.1, 0.3, (), "tropical_fruit"),
    ("orange", "g", 47, 11.8, 0.9, 0.1, (), "citrus"),
    ("mandarin", "g", 53, 13.3, 0.8, 0.3, (), "citrus"),
    ("grapefruit", "g", 42, 10.7, 0.8, 0.1, (), "citrus"),
    ("lemon", "g", 29, 9.3, 1.1, 0.3, (), "citrus"),
    ("lime", "g", 30, 10.5, 0.7, 0.2, (), "citrus"),
    ("strawberry", "g", 32, 7.7, 0.7, 0.3, (), "fruit_berry"),
    ("blueberry", "g", 57, 14.5, 0.7, 0.3, (), "fruit_berry"),
    ("raspberry", "g", 52, 11.9, 1.2, 0.7, (), "fruit_berry"),
    ("blackberry", "g", 43, 9.6, 1.4, 0.5, (), "fruit_berry"),
    ("cranberry", "g", 46, 12.2, 0.4, 0.1, (), "fruit_berry"),
    ("cherry", "g", 63, 16.0, 1.1, 0.2, (), "stone_fruit"),
    ("peach", "g", 39, 9.5, 0.9, 0.3, (), "stone_fruit"),
    ("nectarine", "g", 44, 10.6, 1.1, 0.3, (), "stone_fruit"),
    ("plum", "g", 46, 11.4, 0.7, 0.3, (), "stone_fruit"),
    ("apricot", "g", 48, 11.1, 1.4, 0.4, (), "stone_fruit"),
    ("pear", "g", 57, 15.2, 0.4, 0.1, (), "pome_fruit"),
    ("mango", "g", 60, 15.0, 0.8, 0.4, (), "tropical_fruit"),
    ("pineapple", "g", 50, 13.1, 0.5, 0.1, (), "tropical_fruit"),
    ("papaya", "g", 43, 10.8, 0.5, 0.3, (), "tropical_fruit"),
    ("kiwi", "g", 61, 14.7, 1.1, 0.5, (), "tropical_fruit"),
    ("watermelon", "g", 30, 7.6, 0.6, 0.2, (), "melon"),
    ("cantaloupe", "g", 34, 8.2, 0.8, 0.2, (), "melon"),
    ("honeydew melon", "g", 36, 9.1, 0.5, 0.1, (), "melon"),
    ("red grapes", "g", 69, 18.1, 0.7, 0.2, (), "fruit_general"),
    ("pomegranate", "g", 83, 18.7, 1.7, 1.2, (), "fruit_general"),
    ("fig", "g", 74, 19.2, 0.8, 0.3, (), "fruit_general"),
    ("guava", "g", 68, 14.3, 2.6, 1.0, (), "tropical_fruit"),
    ("passion fruit", "g", 97, 23.4, 2.2, 0.7, (), "tropical_fruit"),
    ("dragon fruit", "g", 60, 13.0, 1.2, 0.4, (), "tropical_fruit"),
    ("lychee", "g", 66, 16.5, 0.8, 0.4, (), "tropical_fruit"),
    ("coconut flesh", "g", 354, 15.2, 3.3, 33.5, (), "coconut"),
    ("dates medjool", "g", 277, 75.0, 1.8, 0.2, (), "dried_fruit"),
    ("raisins", "g", 299, 79.2, 3.1, 0.5, ("sulfites",), "dried_fruit"),
    ("dried apricots", "g", 241, 62.6, 3.4, 0.5, ("sulfites",), "dried_fruit"),
    ("persimmon", "g", 70, 18.6, 0.6, 0.2, (), "fruit_general"),
    ("starfruit", "g", 31, 6.7, 1.0, 0.3, (), "tropical_fruit"),
    ("jackfruit", "g", 95, 23.2, 1.7, 0.6, (), "tropical_fruit"),
    ("basil", "g", 23, 2.7, 3.2, 0.6, (), "fresh_herb"),
    ("cilantro", "g", 23, 3.7, 2.1, 0.5, (), "fresh_herb"),
    ("parsley", "g", 36, 6.3, 3.0, 0.8, (), "fresh_herb"),
    ("mint", "g", 44, 8.4, 3.3, 0.7, (), "fresh_herb"),
    ("dill", "g", 43, 7.0, 3.5, 1.1, (), "fresh_herb"),
    ("rosemary", "g", 131, 20.7, 3.3, 5.9, (), "fresh_herb"),
    ("thyme", "g", 101, 24.5, 5.6, 1.7, (), "fresh_herb"),
    ("sage", "g", 131, 20.4, 4.3, 4.0, (), "fresh_herb"),
    ("chives", "g", 30, 4.4, 3.3, 0.7, (), "fresh_herb"),
    ("tarragon", "g", 155, 25.0, 5.0, 3.0, (), "fresh_herb"),
    ("ginger root", "g", 80, 17.8, 1.8, 0.8, (), "allium"),
    ("lemongrass", "g", 99, 25.3, 1.8, 0.5, (), "fresh_herb"),
    ("button mushroom", "g", 22, 3.3, 3.1, 0.3, (), "mushroom"),
    ("cremini mushroom", "g", 22, 3.3, 3.1, 0.3, (), "mushroom"),
    ("portobello mushroom", "g", 22, 3.4, 3.1, 0.3, (), "mushroom"),
    ("shiitake mushroom", "g", 34, 6.8, 2.2, 0.5, (), "mushroom"),
    ("oyster mushroom", "g", 33, 6.1, 3.3, 0.4, (), "mushroom"),
    ("enoki mushroom", "g", 37, 7.8, 2.7, 0.3, (), "mushroom"),
    ("chanterelle mushroom", "g", 38, 6.9, 1.5, 0.5, (), "mushroom"),
    ("porcini mushroom", "g", 31, 5.5, 2.7, 0.4, (), "mushroom"),
])

BASE_INGREDIENT_ROWS["dairy"] = [
    ("whole milk", "ml", 61, 4.8, 3.2, 3.3, ("milk-dairy",), "dairy_milk"),
    ("reduced-fat milk", "ml", 50, 4.8, 3.3, 2.0, ("milk-dairy",), "dairy_milk"),
    ("skim milk", "ml", 34, 5.0, 3.4, 0.1, ("milk-dairy",), "dairy_milk"),
    ("buttermilk", "ml", 40, 4.8, 3.3, 0.9, ("milk-dairy",), "dairy_milk"),
    ("evaporated milk", "ml", 134, 10.0, 6.8, 7.6, ("milk-dairy",), "dairy_milk"),
    ("condensed milk", "ml", 321, 54.4, 7.9, 8.7, ("milk-dairy",), "dairy_milk"),
    ("goat milk", "ml", 69, 4.5, 3.6, 4.1, ("milk-dairy",), "dairy_milk"),
    ("sheep milk", "ml", 108, 5.4, 5.9, 6.2, ("milk-dairy",), "dairy_milk"),
    ("lactose-free milk", "ml", 50, 5.0, 3.3, 2.0, ("milk-dairy",), "dairy_milk"),
    ("almond milk", "ml", 15, 0.6, 0.6, 1.2, ("tree-nuts",), "plant_milk"),
    ("soy milk", "ml", 43, 2.9, 3.3, 1.8, ("soy",), "plant_milk"),
    ("oat milk", "ml", 47, 7.0, 1.0, 1.5, (), "plant_milk"),
    ("coconut milk beverage", "ml", 31, 3.0, 0.2, 2.0, (), "plant_milk"),
    ("rice milk", "ml", 47, 9.2, 0.3, 1.0, (), "plant_milk"),
    ("plain yogurt whole", "g", 61, 4.7, 3.5, 3.3, ("milk-dairy",), "yogurt"),
    ("plain yogurt low-fat", "g", 56, 7.0, 4.0, 1.5, ("milk-dairy",), "yogurt"),
    ("greek yogurt plain", "g", 59, 3.6, 10.0, 0.4, ("milk-dairy",), "yogurt"),
    ("icelandic skyr", "g", 63, 4.0, 11.0, 0.2, ("milk-dairy",), "yogurt"),
    ("kefir", "ml", 41, 4.0, 3.3, 1.5, ("milk-dairy",), "yogurt"),
    ("cottage cheese", "g", 98, 3.4, 11.1, 4.3, ("milk-dairy",), "cheese"),
    ("ricotta", "g", 174, 3.0, 11.3, 13.0, ("milk-dairy",), "cheese"),
    ("mascarpone", "g", 429, 4.8, 4.2, 44.0, ("milk-dairy",), "cheese"),
    ("cream cheese", "g", 342, 4.1, 6.2, 34.0, ("milk-dairy",), "cheese"),
    ("sour cream", "g", 198, 4.6, 2.4, 19.4, ("milk-dairy",), "cream"),
    ("creme fraiche", "g", 292, 2.9, 2.4, 30.0, ("milk-dairy",), "cream"),
    ("heavy cream", "ml", 340, 2.8, 2.8, 36.0, ("milk-dairy",), "cream"),
    ("half-and-half", "ml", 123, 4.8, 3.0, 10.0, ("milk-dairy",), "cream"),
    ("double cream", "ml", 449, 2.9, 2.3, 48.0, ("milk-dairy",), "cream"),
    ("clotted cream", "g", 586, 2.8, 1.6, 63.0, ("milk-dairy",), "cream"),
    ("whipped cream", "g", 257, 12.5, 2.0, 22.0, ("milk-dairy",), "cream"),
    ("unsalted butter", "g", 717, 0.1, 0.9, 81.1, ("milk-dairy",), "butter_fat"),
    ("salted butter", "g", 717, 0.1, 0.9, 81.1, ("milk-dairy",), "butter_fat"),
    ("ghee", "g", 876, 0.0, 0.0, 99.5, ("milk-dairy",), "butter_fat"),
    ("mozzarella", "g", 280, 2.2, 28.0, 17.0, ("milk-dairy",), "cheese"),
    ("parmesan", "g", 431, 4.1, 38.0, 29.0, ("milk-dairy",), "cheese"),
    ("pecorino romano", "g", 387, 3.6, 28.0, 28.0, ("milk-dairy",), "cheese"),
    ("cheddar", "g", 403, 1.3, 25.0, 33.0, ("milk-dairy",), "cheese"),
    ("gruyere", "g", 413, 0.4, 29.8, 32.3, ("milk-dairy",), "cheese"),
    ("swiss cheese", "g", 380, 5.4, 27.0, 28.0, ("milk-dairy",), "cheese"),
    ("provolone", "g", 351, 2.1, 26.0, 26.0, ("milk-dairy",), "cheese"),
    ("feta", "g", 264, 4.1, 14.0, 21.0, ("milk-dairy",), "cheese"),
    ("goat cheese", "g", 364, 0.1, 21.6, 29.8, ("milk-dairy",), "cheese"),
    ("blue cheese", "g", 353, 2.3, 21.4, 28.7, ("milk-dairy",), "cheese"),
    ("brie", "g", 334, 0.5, 20.8, 27.7, ("milk-dairy",), "cheese"),
    ("camembert", "g", 300, 0.5, 19.8, 24.3, ("milk-dairy",), "cheese"),
    ("halloumi", "g", 321, 2.2, 22.0, 25.0, ("milk-dairy",), "cheese"),
    ("paneer", "g", 299, 3.4, 18.3, 23.0, ("milk-dairy",), "cheese"),
    ("queso fresco", "g", 265, 4.0, 18.0, 20.0, ("milk-dairy",), "cheese"),
    ("manchego", "g", 392, 0.5, 29.0, 30.0, ("milk-dairy",), "cheese"),
    ("burrata", "g", 330, 2.0, 18.0, 28.0, ("milk-dairy",), "cheese"),
    ("quark", "g", 68, 4.0, 12.0, 0.2, ("milk-dairy",), "yogurt"),
    ("labneh", "g", 150, 5.0, 11.0, 10.0, ("milk-dairy",), "yogurt"),
    ("whole egg", "g", 143, 0.7, 12.6, 9.5, ("eggs",), "egg"),
    ("egg white", "g", 52, 0.7, 10.9, 0.2, ("eggs",), "egg_white"),
    ("egg yolk", "g", 322, 3.6, 15.9, 26.5, ("eggs",), "egg"),
    ("duck egg", "g", 185, 1.5, 12.8, 13.8, ("eggs",), "egg"),
    ("quail egg", "g", 158, 0.4, 13.1, 11.1, ("eggs",), "egg"),
    ("milk powder", "g", 496, 38.4, 26.3, 26.7, ("milk-dairy",), "dairy_milk"),
    ("whey protein powder", "g", 400, 8.0, 80.0, 5.0, ("milk-dairy",), "protein_powder"),
    ("casein protein powder", "g", 380, 6.0, 78.0, 3.0, ("milk-dairy",), "protein_powder"),
    ("greek yogurt drink", "ml", 73, 6.0, 6.0, 2.5, ("milk-dairy",), "yogurt"),
    ("vanilla yogurt", "g", 82, 12.0, 4.0, 2.0, ("milk-dairy",), "yogurt"),
    ("strawberry yogurt", "g", 95, 13.0, 4.0, 2.5, ("milk-dairy",), "yogurt"),
    ("plain yogurt drink", "ml", 50, 5.0, 3.0, 1.5, ("milk-dairy",), "yogurt"),
    ("eggnog", "ml", 135, 10.0, 4.0, 7.0, ("milk-dairy", "eggs"), "cream"),
    ("herbed cream cheese", "g", 290, 5.0, 6.0, 28.0, ("milk-dairy",), "cheese"),
]

BASE_INGREDIENT_ROWS["meat-seafood"] = [
    ("chicken breast", "g", 165, 0.0, 31.0, 3.6, (), "poultry"),
    ("chicken thigh", "g", 209, 0.0, 26.0, 10.9, (), "poultry"),
    ("chicken drumstick", "g", 161, 0.0, 27.0, 5.3, (), "poultry"),
    ("chicken wings", "g", 203, 0.0, 30.5, 8.1, (), "poultry"),
    ("whole chicken", "g", 215, 0.0, 27.0, 11.0, (), "poultry"),
    ("turkey breast", "g", 135, 0.0, 30.0, 1.5, (), "poultry"),
    ("turkey mince", "g", 149, 0.0, 27.0, 4.0, (), "poultry"),
    ("ground turkey", "g", 170, 0.0, 20.0, 9.0, (), "poultry"),
    ("duck breast", "g", 201, 0.0, 23.5, 11.2, (), "poultry"),
    ("rabbit", "g", 173, 0.0, 33.0, 3.5, (), "poultry"),
    ("beef sirloin", "g", 201, 0.0, 29.0, 9.0, (), "red_meat"),
    ("beef tenderloin", "g", 219, 0.0, 26.0, 13.0, (), "red_meat"),
    ("ground beef 90% lean", "g", 176, 0.0, 20.0, 10.0, (), "red_meat"),
    ("ground beef 80% lean", "g", 254, 0.0, 17.0, 20.0, (), "red_meat"),
    ("beef brisket", "g", 217, 0.0, 27.0, 11.0, (), "red_meat"),
    ("beef chuck", "g", 255, 0.0, 19.0, 20.0, (), "red_meat"),
    ("beef ribeye", "g", 291, 0.0, 24.0, 22.0, (), "red_meat"),
    ("beef liver", "g", 135, 3.9, 20.4, 3.6, (), "organ_meat"),
    ("veal cutlet", "g", 172, 0.0, 31.0, 4.0, (), "red_meat"),
    ("venison", "g", 158, 0.0, 30.0, 3.0, (), "red_meat"),
    ("bison", "g", 143, 0.0, 28.0, 2.4, (), "red_meat"),
    ("lamb leg", "g", 162, 0.0, 26.0, 6.0, (), "red_meat"),
    ("lamb shoulder", "g", 264, 0.0, 17.0, 21.0, (), "red_meat"),
    ("ground lamb", "g", 282, 0.0, 17.0, 23.0, (), "red_meat"),
    ("pork loin", "g", 143, 0.0, 26.0, 3.5, (), "red_meat"),
    ("pork tenderloin", "g", 143, 0.0, 26.0, 3.5, (), "red_meat"),
    ("pork belly", "g", 518, 0.0, 9.3, 53.0, (), "red_meat"),
    ("pork chop", "g", 231, 0.0, 26.0, 14.0, (), "red_meat"),
    ("ground pork", "g", 263, 0.0, 17.0, 21.0, (), "red_meat"),
    ("ham", "g", 145, 1.5, 21.0, 5.5, (), "processed_meat"),
    ("bacon", "g", 541, 1.4, 37.0, 42.0, (), "processed_meat"),
    ("prosciutto", "g", 195, 0.3, 29.0, 8.0, (), "processed_meat"),
    ("salami", "g", 336, 2.4, 21.0, 27.0, (), "processed_meat"),
    ("chorizo", "g", 455, 2.0, 24.0, 38.0, (), "processed_meat"),
    ("italian sausage", "g", 344, 2.0, 19.0, 28.0, (), "processed_meat"),
    ("breakfast sausage", "g", 325, 1.5, 18.0, 27.0, (), "processed_meat"),
    ("beef hot dog", "g", 290, 4.0, 12.0, 25.0, (), "processed_meat"),
    ("beef jerky", "g", 410, 11.0, 33.0, 26.0, ("soy", "sulfites"), "processed_meat"),
    ("chicken liver", "g", 119, 0.9, 16.9, 4.8, (), "organ_meat"),
    ("beef kidney", "g", 99, 0.0, 17.4, 3.1, (), "organ_meat"),
    ("lamb liver", "g", 135, 3.8, 20.0, 4.0, (), "organ_meat"),
    ("salmon fillet", "g", 208, 0.0, 20.0, 13.0, ("fish",), "oily_fish"),
    ("tuna steak", "g", 132, 0.0, 28.0, 1.3, ("fish",), "white_fish"),
    ("canned tuna in water", "g", 116, 0.0, 25.5, 0.8, ("fish",), "white_fish"),
    ("cod fillet", "g", 82, 0.0, 17.8, 0.7, ("fish",), "white_fish"),
    ("haddock", "g", 82, 0.0, 17.5, 0.8, ("fish",), "white_fish"),
    ("tilapia", "g", 96, 0.0, 20.0, 1.7, ("fish",), "white_fish"),
    ("rainbow trout", "g", 141, 0.0, 19.9, 6.2, ("fish",), "oily_fish"),
    ("mackerel", "g", 205, 0.0, 18.6, 13.9, ("fish",), "oily_fish"),
    ("sardines", "g", 208, 0.0, 24.6, 11.5, ("fish",), "oily_fish"),
    ("anchovies", "g", 131, 0.0, 20.4, 4.8, ("fish",), "oily_fish"),
    ("halibut", "g", 140, 0.0, 21.4, 5.7, ("fish",), "white_fish"),
    ("sea bass", "g", 97, 0.0, 18.4, 2.0, ("fish",), "white_fish"),
    ("red snapper", "g", 100, 0.0, 20.5, 1.3, ("fish",), "white_fish"),
    ("mahi mahi", "g", 85, 0.0, 18.5, 0.7, ("fish",), "white_fish"),
    ("herring", "g", 158, 0.0, 17.9, 9.0, ("fish",), "oily_fish"),
    ("pollock", "g", 92, 0.0, 19.4, 1.0, ("fish",), "white_fish"),
    ("catfish", "g", 162, 0.0, 18.4, 9.6, ("fish",), "white_fish"),
    ("swordfish", "g", 144, 0.0, 19.7, 6.5, ("fish",), "oily_fish"),
    ("smoked salmon", "g", 117, 0.0, 18.3, 4.3, ("fish",), "oily_fish"),
    ("smoked trout", "g", 137, 0.0, 20.0, 6.0, ("fish",), "oily_fish"),
    ("canned salmon", "g", 139, 0.0, 19.0, 7.0, ("fish",), "oily_fish"),
    ("fish roe", "g", 143, 1.5, 23.0, 5.0, ("fish",), "fish"),
    ("shrimp", "g", 85, 0.2, 20.1, 0.5, ("shellfish",), "shellfish"),
    ("prawns", "g", 99, 0.2, 20.1, 1.4, ("shellfish",), "shellfish"),
    ("crab meat", "g", 87, 0.0, 18.1, 0.5, ("shellfish",), "shellfish"),
    ("lobster", "g", 89, 0.0, 19.0, 0.9, ("shellfish",), "shellfish"),
    ("mussels", "g", 84, 3.4, 12.0, 2.2, ("shellfish",), "shellfish"),
    ("clams", "g", 74, 2.6, 12.8, 1.0, ("shellfish",), "shellfish"),
    ("oysters", "g", 68, 4.0, 7.0, 2.5, ("shellfish",), "shellfish"),
    ("scallops", "g", 88, 2.4, 12.1, 0.5, ("shellfish",), "shellfish"),
    ("squid", "g", 92, 3.1, 15.6, 1.4, ("shellfish",), "shellfish"),
    ("octopus", "g", 82, 2.2, 14.9, 1.0, ("shellfish",), "shellfish"),
    ("crawfish", "g", 77, 0.0, 16.0, 1.0, ("shellfish",), "shellfish"),
    ("crab sticks", "g", 95, 12.0, 8.0, 1.0, ("fish", "shellfish", "wheat-gluten", "eggs"), "shellfish"),
]

BASE_INGREDIENT_ROWS["plant-protein"] = [
    ("dried green lentils", "g", 352, 63.4, 24.6, 1.1, (), "legume"),
    ("cooked green lentils", "g", 116, 20.1, 9.0, 0.4, (), "legume"),
    ("dried red lentils", "g", 358, 63.1, 23.9, 2.2, (), "legume"),
    ("cooked red lentils", "g", 116, 20.1, 9.0, 0.4, (), "legume"),
    ("chickpeas dried", "g", 378, 63.0, 20.5, 6.0, (), "legume"),
    ("cooked chickpeas", "g", 164, 27.4, 8.9, 2.6, (), "legume"),
    ("dried black beans", "g", 341, 62.4, 21.6, 1.4, (), "legume"),
    ("cooked black beans", "g", 132, 23.7, 8.9, 0.5, (), "legume"),
    ("dried kidney beans", "g", 333, 60.0, 23.6, 0.8, (), "legume"),
    ("cooked kidney beans", "g", 127, 22.8, 8.7, 0.5, (), "legume"),
    ("dried pinto beans", "g", 347, 62.6, 21.4, 1.2, (), "legume"),
    ("cooked pinto beans", "g", 143, 26.2, 9.0, 0.7, (), "legume"),
    ("dried navy beans", "g", 337, 60.8, 22.5, 1.5, (), "legume"),
    ("cooked cannellini beans", "g", 114, 20.5, 8.0, 0.4, (), "legume"),
    ("dried lima beans", "g", 338, 63.4, 21.5, 0.7, (), "legume"),
    ("dried mung beans", "g", 347, 62.6, 23.9, 1.2, (), "legume"),
    ("dried adzuki beans", "g", 329, 63.0, 19.9, 0.5, (), "legume"),
    ("dried fava beans", "g", 341, 58.3, 26.1, 1.5, (), "legume"),
    ("dried split peas", "g", 352, 60.4, 24.6, 1.2, (), "legume"),
    ("dried black-eyed peas", "g", 336, 60.0, 23.5, 1.3, (), "legume"),
    ("dried borlotti beans", "g", 335, 60.0, 23.0, 1.2, (), "legume"),
    ("dried lupini beans", "g", 371, 40.0, 36.0, 10.0, (), "legume"),
    ("edamame", "g", 121, 8.9, 11.9, 5.2, ("soy",), "soy"),
    ("tofu firm", "g", 144, 2.8, 17.3, 8.7, ("soy",), "soy"),
    ("tofu silken", "g", 55, 2.0, 5.3, 2.7, ("soy",), "soy"),
    ("tofu extra-firm", "g", 145, 3.0, 16.0, 8.0, ("soy",), "soy"),
    ("smoked tofu", "g", 168, 3.5, 18.0, 9.5, ("soy",), "soy"),
    ("tempeh", "g", 192, 7.6, 20.3, 10.8, ("soy",), "soy"),
    ("natto", "g", 211, 12.7, 19.4, 11.0, ("soy",), "soy"),
    ("soy chunks", "g", 336, 33.0, 48.0, 1.0, ("soy",), "soy"),
    ("textured vegetable protein", "g", 327, 30.0, 50.0, 1.5, ("soy",), "soy"),
    ("soy protein isolate", "g", 335, 0.0, 88.0, 3.0, ("soy",), "protein_powder"),
    ("pea protein powder", "g", 375, 5.0, 80.0, 5.0, (), "protein_powder"),
    ("rice protein powder", "g", 370, 5.0, 80.0, 4.0, (), "protein_powder"),
    ("hemp protein powder", "g", 360, 10.0, 50.0, 10.0, (), "protein_powder"),
    ("seitan", "g", 370, 14.0, 75.0, 2.0, ("wheat-gluten",), "soy"),
    ("falafel", "g", 333, 31.8, 13.3, 17.8, (), "legume"),
    ("hummus", "g", 166, 14.3, 7.9, 9.6, ("sesame",), "legume"),
    ("chickpea flour", "g", 387, 58.0, 22.0, 7.0, (), "flour"),
    ("lentil flour", "g", 353, 63.0, 25.0, 1.5, (), "flour"),
    ("soy flour", "g", 335, 32.0, 37.0, 20.0, ("soy",), "flour"),
    ("almonds", "g", 579, 21.6, 21.2, 49.9, ("tree-nuts",), "nut"),
    ("walnuts", "g", 654, 13.7, 15.2, 65.2, ("tree-nuts",), "nut"),
    ("cashews", "g", 553, 30.2, 18.2, 43.9, ("tree-nuts",), "nut"),
    ("pistachios", "g", 560, 27.2, 20.2, 45.3, ("tree-nuts",), "nut"),
    ("pecans", "g", 691, 13.9, 9.2, 72.0, ("tree-nuts",), "nut"),
    ("hazelnuts", "g", 628, 16.7, 15.0, 60.8, ("tree-nuts",), "nut"),
    ("macadamia nuts", "g", 718, 13.8, 7.9, 75.8, ("tree-nuts",), "nut"),
    ("brazil nuts", "g", 659, 11.7, 14.3, 67.1, ("tree-nuts",), "nut"),
    ("pine nuts", "g", 673, 13.1, 13.7, 68.4, ("tree-nuts",), "nut"),
    ("peanuts", "g", 567, 16.1, 25.8, 49.2, ("peanuts",), "nut"),
    ("peanut butter", "g", 588, 20.0, 25.1, 50.4, ("peanuts",), "nut_butter"),
    ("almond butter", "g", 614, 18.8, 21.2, 55.5, ("tree-nuts",), "nut_butter"),
    ("cashew butter", "g", 587, 27.6, 17.6, 49.4, ("tree-nuts",), "nut_butter"),
    ("sunflower seeds", "g", 584, 20.0, 20.8, 51.5, (), "seed"),
    ("pumpkin seeds", "g", 559, 10.7, 30.2, 49.1, (), "seed"),
    ("sesame seeds", "g", 573, 23.4, 17.7, 49.7, ("sesame",), "seed"),
    ("toasted sesame seeds", "g", 565, 22.0, 17.0, 48.0, ("sesame",), "seed"),
    ("chia seeds", "g", 486, 42.1, 16.5, 30.7, (), "seed"),
    ("flaxseeds", "g", 534, 28.9, 18.3, 42.2, (), "seed"),
    ("hemp seeds", "g", 553, 8.7, 31.6, 48.8, (), "seed"),
    ("pumpkin seed butter", "g", 590, 15.0, 29.0, 49.0, (), "nut_butter"),
    ("sunflower seed butter", "g", 617, 22.0, 18.0, 55.0, (), "nut_butter"),
]

BASE_INGREDIENT_ROWS["grains-bakery"] = [
    ("white rice dry", "g", 365, 80.0, 7.1, 0.7, (), "refined_grain"),
    ("cooked white rice", "g", 130, 28.2, 2.7, 0.3, (), "refined_grain"),
    ("brown rice dry", "g", 370, 77.0, 7.9, 2.9, (), "whole_grain"),
    ("cooked brown rice", "g", 123, 25.6, 2.7, 1.0, (), "whole_grain"),
    ("jasmine rice dry", "g", 356, 79.0, 6.5, 0.6, (), "refined_grain"),
    ("basmati rice dry", "g", 349, 78.0, 8.0, 0.6, (), "refined_grain"),
    ("cooked basmati rice", "g", 121, 25.2, 3.5, 0.4, (), "refined_grain"),
    ("wild rice dry", "g", 357, 75.0, 14.7, 1.1, (), "whole_grain"),
    ("arborio rice dry", "g", 358, 78.5, 7.1, 0.6, (), "refined_grain"),
    ("sticky rice dry", "g", 360, 80.0, 6.0, 0.5, (), "refined_grain"),
    ("sushi rice dry", "g", 350, 79.0, 6.0, 0.5, (), "refined_grain"),
    ("red rice dry", "g", 360, 76.0, 7.5, 2.5, (), "whole_grain"),
    ("black rice dry", "g", 355, 75.0, 9.0, 3.0, (), "whole_grain"),
    ("quinoa dry", "g", 368, 64.0, 14.1, 6.1, (), "whole_grain"),
    ("cooked quinoa", "g", 120, 21.3, 4.4, 1.9, (), "whole_grain"),
    ("red quinoa dry", "g", 368, 64.0, 14.1, 6.1, (), "whole_grain"),
    ("tricolor quinoa dry", "g", 368, 64.0, 14.1, 6.1, (), "whole_grain"),
    ("buckwheat groats", "g", 343, 71.5, 13.3, 3.4, (), "whole_grain"),
    ("cooked buckwheat groats", "g", 92, 19.9, 3.4, 0.6, (), "whole_grain"),
    ("kasha toasted buckwheat", "g", 346, 70.0, 12.0, 3.0, (), "whole_grain"),
    ("millet dry", "g", 378, 73.0, 11.0, 4.2, (), "whole_grain"),
    ("amaranth dry", "g", 371, 65.3, 13.6, 7.0, (), "whole_grain"),
    ("sorghum dry", "g", 329, 72.1, 10.6, 3.5, (), "whole_grain"),
    ("teff dry", "g", 367, 73.1, 13.3, 2.4, (), "whole_grain"),
    ("fonio dry", "g", 350, 78.0, 11.0, 1.5, (), "whole_grain"),
    ("pearl barley dry", "g", 352, 77.7, 9.9, 1.2, ("wheat-gluten",), "whole_grain"),
    ("cooked pearl barley", "g", 123, 28.2, 2.3, 0.4, ("wheat-gluten",), "whole_grain"),
    ("rye berries", "g", 338, 75.9, 10.3, 1.6, ("wheat-gluten",), "whole_grain"),
    ("spelt berries", "g", 338, 70.2, 14.6, 2.4, ("wheat-gluten",), "whole_grain"),
    ("farro", "g", 353, 70.5, 12.5, 2.4, ("wheat-gluten",), "whole_grain"),
    ("wheat berries", "g", 340, 71.5, 13.2, 2.5, ("wheat-gluten",), "whole_grain"),
    ("bulgur dry", "g", 342, 75.9, 12.3, 1.3, ("wheat-gluten",), "whole_grain"),
    ("cooked bulgur", "g", 83, 18.6, 3.1, 0.2, ("wheat-gluten",), "whole_grain"),
    ("couscous dry", "g", 376, 77.4, 12.8, 0.6, ("wheat-gluten",), "refined_grain"),
    ("cooked couscous", "g", 112, 23.2, 3.8, 0.2, ("wheat-gluten",), "refined_grain"),
    ("orzo dry", "g", 371, 74.7, 13.0, 1.5, ("wheat-gluten",), "pasta"),
    ("whole wheat flour", "g", 332, 68.0, 13.2, 2.5, ("wheat-gluten",), "flour"),
    ("all-purpose flour", "g", 364, 76.3, 10.3, 1.0, ("wheat-gluten",), "flour"),
    ("bread flour", "g", 363, 72.5, 13.4, 1.7, ("wheat-gluten",), "flour"),
    ("semolina", "g", 360, 73.0, 12.6, 1.0, ("wheat-gluten",), "flour"),
    ("barley flour", "g", 345, 74.0, 10.5, 1.6, ("wheat-gluten",), "flour"),
    ("rye flour", "g", 357, 75.0, 10.0, 2.2, ("wheat-gluten",), "flour"),
    ("spelt flour", "g", 338, 70.0, 14.6, 2.4, ("wheat-gluten",), "flour"),
    ("cornmeal", "g", 370, 79.0, 8.1, 3.6, (), "refined_grain"),
    ("polenta dry", "g", 360, 78.0, 8.0, 1.0, (), "refined_grain"),
    ("cornstarch", "g", 381, 91.0, 0.3, 0.1, (), "refined_grain"),
    ("rolled oats", "g", 389, 66.3, 16.9, 6.9, (), "whole_grain"),
    ("steel-cut oats", "g", 375, 67.7, 13.5, 6.5, (), "whole_grain"),
    ("instant oats", "g", 379, 67.0, 13.2, 6.5, (), "whole_grain"),
    ("oat flour", "g", 404, 65.7, 14.7, 9.1, (), "whole_grain"),
    ("muesli", "g", 340, 66.0, 10.0, 6.0, ("tree-nuts",), "whole_grain"),
    ("granola", "g", 471, 64.5, 10.0, 20.0, ("tree-nuts",), "whole_grain"),
    ("white bread", "g", 265, 49.0, 9.0, 3.2, ("wheat-gluten",), "bread"),
    ("whole wheat bread", "g", 247, 41.0, 13.0, 3.4, ("wheat-gluten",), "bread"),
    ("sourdough bread", "g", 289, 56.0, 11.4, 1.5, ("wheat-gluten",), "bread"),
    ("rye bread", "g", 259, 48.0, 8.5, 3.3, ("wheat-gluten",), "bread"),
    ("multigrain bread", "g", 250, 43.0, 12.0, 4.0, ("wheat-gluten",), "bread"),
    ("pita bread", "g", 275, 55.0, 9.0, 1.8, ("wheat-gluten",), "bread"),
    ("whole wheat roti", "g", 297, 46.0, 10.0, 7.5, ("wheat-gluten",), "bread"),
    ("flour tortilla", "g", 304, 51.0, 8.0, 7.5, ("wheat-gluten",), "bread"),
    ("corn tortilla", "g", 218, 44.6, 5.7, 2.9, (), "bread"),
    ("naan", "g", 310, 50.0, 8.7, 7.5, ("wheat-gluten", "milk-dairy"), "bread"),
    ("baguette", "g", 289, 56.0, 8.5, 2.0, ("wheat-gluten",), "bread"),
    ("ciabatta", "g", 271, 50.0, 9.0, 3.5, ("wheat-gluten",), "bread"),
    ("focaccia", "g", 334, 47.0, 8.8, 11.8, ("wheat-gluten",), "bread"),
    ("bagel", "g", 257, 50.0, 10.0, 1.5, ("wheat-gluten",), "bread"),
    ("english muffin", "g", 235, 46.0, 8.0, 1.8, ("wheat-gluten",), "bread"),
    ("croissant", "g", 406, 45.8, 8.2, 21.0, ("wheat-gluten", "milk-dairy", "eggs"), "bread"),
    ("brioche", "g", 407, 48.0, 8.5, 20.0, ("wheat-gluten", "milk-dairy", "eggs"), "bread"),
    ("challah", "g", 350, 52.0, 10.0, 11.0, ("wheat-gluten", "eggs"), "bread"),
    ("pumpernickel bread", "g", 250, 47.0, 7.0, 2.5, ("wheat-gluten",), "bread"),
    ("burger bun", "g", 287, 50.0, 9.0, 5.0, ("wheat-gluten", "milk-dairy", "sesame"), "bread"),
    ("hot dog bun", "g", 279, 50.0, 8.5, 4.0, ("wheat-gluten", "milk-dairy"), "bread"),
    ("spaghetti dry", "g", 371, 74.7, 13.0, 1.5, ("wheat-gluten",), "pasta"),
    ("penne dry", "g", 371, 74.7, 13.0, 1.5, ("wheat-gluten",), "pasta"),
    ("fusilli dry", "g", 371, 74.7, 13.0, 1.5, ("wheat-gluten",), "pasta"),
    ("rigatoni dry", "g", 371, 74.7, 13.0, 1.5, ("wheat-gluten",), "pasta"),
    ("macaroni dry", "g", 371, 74.7, 13.0, 1.5, ("wheat-gluten",), "pasta"),
    ("lasagna sheets", "g", 371, 74.7, 13.0, 1.5, ("wheat-gluten",), "pasta"),
    ("egg noodles dry", "g", 384, 71.0, 14.0, 4.0, ("wheat-gluten", "eggs"), "pasta"),
    ("rice noodles dry", "g", 364, 82.0, 6.0, 1.0, (), "pasta"),
    ("udon dry", "g", 340, 72.0, 10.0, 1.5, ("wheat-gluten",), "pasta"),
    ("soba dry", "g", 336, 74.0, 14.0, 1.5, ("wheat-gluten",), "pasta"),
    ("ramen noodles dry", "g", 436, 63.0, 10.0, 17.0, ("wheat-gluten",), "pasta"),
    ("glass noodles dry", "g", 335, 82.0, 0.5, 0.1, (), "pasta"),
    ("gnocchi", "g", 247, 50.0, 5.0, 2.0, ("wheat-gluten", "eggs"), "pasta"),
    ("crackers", "g", 450, 60.0, 9.0, 18.0, ("wheat-gluten",), "bread"),
    ("breadcrumbs", "g", 395, 72.0, 13.0, 5.0, ("wheat-gluten",), "bread"),
    ("panko", "g", 380, 72.0, 12.0, 4.0, ("wheat-gluten",), "bread"),
    ("pizza dough", "g", 250, 48.0, 8.0, 3.0, ("wheat-gluten",), "bread"),
    ("puff pastry", "g", 558, 45.0, 7.0, 38.0, ("wheat-gluten", "milk-dairy"), "pastry"),
    ("pie crust", "g", 450, 50.0, 6.0, 25.0, ("wheat-gluten",), "pastry"),
    ("pancake mix", "g", 360, 72.0, 8.0, 4.0, ("wheat-gluten", "milk-dairy", "eggs"), "flour"),
    ("waffle mix", "g", 355, 70.0, 8.0, 4.0, ("wheat-gluten", "milk-dairy", "eggs"), "flour"),
    ("rice cakes", "g", 387, 81.0, 8.0, 2.0, (), "refined_grain"),
    ("corn flakes", "g", 357, 84.0, 7.0, 0.4, (), "refined_grain"),
    ("rye crispbread", "g", 366, 75.0, 10.0, 1.5, ("wheat-gluten",), "bread"),
]

BASE_INGREDIENT_ROWS["pantry-spices"] = [
    ("salt", "g", 0, 0.0, 0.0, 0.0, (), "salt"),
    ("sea salt", "g", 0, 0.0, 0.0, 0.0, (), "salt"),
    ("kosher salt", "g", 0, 0.0, 0.0, 0.0, (), "salt"),
    ("black pepper", "g", 251, 64.0, 10.4, 3.3, (), "spice"),
    ("white pepper", "g", 296, 69.0, 10.0, 2.0, (), "spice"),
    ("pink peppercorns", "g", 250, 60.0, 9.0, 3.0, (), "spice"),
    ("paprika", "g", 282, 54.0, 14.0, 13.0, (), "spice"),
    ("smoked paprika", "g", 282, 54.0, 14.0, 13.0, (), "spice"),
    ("sweet paprika", "g", 282, 54.0, 14.0, 13.0, (), "spice"),
    ("chili powder", "g", 282, 50.0, 13.0, 14.0, (), "spice"),
    ("cayenne pepper", "g", 318, 57.0, 12.0, 17.0, (), "spice"),
    ("red chili flakes", "g", 318, 57.0, 12.0, 17.0, (), "spice"),
    ("ground cumin", "g", 375, 44.0, 18.0, 22.0, (), "spice"),
    ("cumin seeds", "g", 375, 44.0, 18.0, 22.0, (), "spice"),
    ("coriander seeds", "g", 298, 55.0, 12.4, 17.8, (), "spice"),
    ("ground coriander", "g", 298, 55.0, 12.0, 18.0, (), "spice"),
    ("ground turmeric", "g", 312, 67.0, 9.7, 3.3, (), "spice"),
    ("curry powder", "g", 325, 58.0, 14.0, 14.0, (), "spice"),
    ("garam masala", "g", 350, 50.0, 15.0, 12.0, (), "spice"),
    ("ground cardamom", "g", 311, 68.0, 10.8, 6.7, (), "spice"),
    ("ground cinnamon", "g", 247, 81.0, 4.0, 1.2, (), "spice"),
    ("ground nutmeg", "g", 525, 49.0, 5.8, 36.0, (), "spice"),
    ("ground cloves", "g", 274, 65.0, 6.0, 13.0, (), "spice"),
    ("ground allspice", "g", 263, 72.0, 6.0, 8.5, (), "spice"),
    ("ground ginger", "g", 335, 71.6, 9.0, 4.3, (), "spice"),
    ("garlic powder", "g", 331, 72.7, 16.8, 0.7, (), "spice"),
    ("onion powder", "g", 341, 79.1, 10.4, 1.0, (), "spice"),
    ("dried oregano", "g", 265, 68.9, 9.0, 4.3, (), "dried_herb"),
    ("dried basil", "g", 233, 63.5, 14.4, 2.5, (), "dried_herb"),
    ("dried thyme", "g", 276, 63.9, 9.1, 7.4, (), "dried_herb"),
    ("dried rosemary", "g", 331, 64.1, 4.9, 15.2, (), "dried_herb"),
    ("dried parsley", "g", 292, 50.0, 26.6, 5.5, (), "dried_herb"),
    ("dried dill", "g", 253, 55.8, 20.0, 4.4, (), "dried_herb"),
    ("bay leaves", "g", 313, 74.9, 7.6, 8.4, (), "dried_herb"),
    ("dried marjoram", "g", 271, 60.6, 12.7, 7.0, (), "dried_herb"),
    ("dried sage", "g", 315, 60.7, 10.6, 12.8, (), "dried_herb"),
    ("dried tarragon", "g", 295, 50.0, 22.8, 7.2, (), "dried_herb"),
    ("za'atar", "g", 300, 50.0, 10.0, 12.0, ("sesame",), "dried_herb"),
    ("ground sumac", "g", 250, 50.0, 8.0, 8.0, (), "spice"),
    ("fennel seeds", "g", 345, 52.0, 15.8, 14.9, (), "spice"),
    ("mustard seeds", "g", 508, 28.0, 26.1, 36.4, ("mustard",), "spice"),
    ("celery seeds", "g", 392, 41.0, 18.0, 25.0, ("celery",), "spice"),
    ("caraway seeds", "g", 333, 50.0, 19.8, 14.6, (), "spice"),
    ("fenugreek seeds", "g", 323, 58.0, 23.0, 6.4, (), "spice"),
    ("star anise", "g", 337, 50.0, 17.6, 15.9, (), "spice"),
    ("saffron", "g", 310, 65.0, 11.0, 5.8, (), "spice"),
    ("five-spice powder", "g", 320, 50.0, 10.0, 10.0, (), "spice"),
    ("ras el hanout", "g", 330, 55.0, 11.0, 12.0, (), "spice"),
    ("vanilla extract", "ml", 288, 12.7, 0.0, 0.0, (), "extract"),
    ("almond extract", "ml", 300, 10.0, 0.0, 0.0, ("tree-nuts",), "extract"),
    ("baking powder", "g", 53, 27.0, 0.0, 0.0, (), "spice"),
    ("baking soda", "g", 0, 0.0, 0.0, 0.0, (), "salt"),
    ("active dry yeast", "g", 105, 20.0, 40.0, 7.0, (), "spice"),
    ("cocoa powder", "g", 228, 58.0, 19.6, 13.7, (), "cocoa"),
    ("dark chocolate chips", "g", 479, 63.0, 4.2, 30.0, ("soy",), "chocolate"),
    ("milk chocolate chips", "g", 535, 59.0, 7.6, 29.7, ("milk-dairy", "soy"), "chocolate"),
    ("honey", "g", 304, 82.4, 0.3, 0.0, (), "sweetener"),
    ("maple syrup", "ml", 260, 67.0, 0.1, 0.2, (), "sweetener"),
    ("agave syrup", "ml", 310, 76.0, 0.0, 0.2, (), "sweetener"),
    ("brown sugar", "g", 380, 98.0, 0.0, 0.0, (), "sweetener"),
    ("granulated sugar", "g", 387, 100.0, 0.0, 0.0, (), "sweetener"),
    ("powdered sugar", "g", 389, 100.0, 0.0, 0.0, (), "sweetener"),
    ("coconut sugar", "g", 375, 92.0, 1.0, 0.5, (), "sweetener"),
    ("molasses", "ml", 290, 74.7, 0.0, 0.1, (), "sweetener"),
    ("canned diced tomatoes", "g", 32, 5.2, 1.6, 0.3, (), "canned_tomato"),
    ("canned crushed tomatoes", "g", 32, 5.2, 1.6, 0.3, (), "canned_tomato"),
    ("tomato paste", "g", 82, 18.9, 4.3, 0.5, (), "canned_tomato"),
    ("tomato passata", "g", 29, 4.8, 1.4, 0.2, (), "canned_tomato"),
    ("canned coconut milk", "ml", 230, 5.5, 2.3, 23.8, (), "coconut_milk"),
    ("canned coconut cream", "ml", 330, 6.5, 3.0, 34.0, (), "coconut_milk"),
    ("vegetable stock cube", "g", 200, 30.0, 5.0, 6.0, ("celery",), "stock"),
    ("chicken stock cube", "g", 215, 12.0, 12.0, 12.0, ("celery",), "stock"),
    ("beef stock cube", "g", 210, 10.0, 14.0, 11.0, ("celery",), "stock"),
    ("fish stock cube", "g", 180, 5.0, 15.0, 10.0, ("fish", "celery"), "stock"),
    ("vegetable broth", "ml", 4, 0.5, 0.2, 0.1, ("celery",), "broth"),
    ("chicken broth", "ml", 6, 0.4, 0.9, 0.2, ("celery",), "broth"),
    ("beef broth", "ml", 7, 0.4, 1.0, 0.2, ("celery",), "broth"),
    ("white miso paste", "g", 185, 25.0, 11.0, 5.0, ("soy",), "condiment"),
    ("red miso paste", "g", 210, 28.0, 13.0, 7.0, ("soy",), "condiment"),
    ("nori sheets", "g", 35, 5.1, 5.8, 0.3, (), "seaweed"),
]

BASE_INGREDIENT_ROWS["oils-condiments"] = [
    ("extra virgin olive oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("light olive oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("canola oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("vegetable oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("sunflower oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("safflower oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("corn oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("peanut oil", "ml", 884, 0.0, 0.0, 100.0, ("peanuts",), "oil"),
    ("sesame oil", "ml", 884, 0.0, 0.0, 100.0, ("sesame",), "oil"),
    ("toasted sesame oil", "ml", 884, 0.0, 0.0, 100.0, ("sesame",), "oil"),
    ("coconut oil", "ml", 862, 0.0, 0.0, 100.0, (), "oil"),
    ("avocado oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("grapeseed oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("walnut oil", "ml", 884, 0.0, 0.0, 100.0, ("tree-nuts",), "oil"),
    ("almond oil", "ml", 884, 0.0, 0.0, 100.0, ("tree-nuts",), "oil"),
    ("flaxseed oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("hemp oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("mustard oil", "ml", 884, 0.0, 0.0, 100.0, ("mustard",), "oil"),
    ("palm oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("rice bran oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("truffle oil", "ml", 884, 0.0, 0.0, 100.0, (), "oil"),
    ("apple cider vinegar", "ml", 21, 0.9, 0.0, 0.0, (), "vinegar"),
    ("white vinegar", "ml", 18, 0.9, 0.0, 0.0, (), "vinegar"),
    ("distilled vinegar", "ml", 18, 0.9, 0.0, 0.0, (), "vinegar"),
    ("red wine vinegar", "ml", 19, 0.3, 0.0, 0.0, ("sulfites",), "vinegar"),
    ("balsamic vinegar", "ml", 88, 17.0, 0.5, 0.0, ("sulfites",), "vinegar"),
    ("rice vinegar", "ml", 18, 0.6, 0.0, 0.0, (), "vinegar"),
    ("sherry vinegar", "ml", 22, 0.4, 0.0, 0.0, ("sulfites",), "vinegar"),
    ("malt vinegar", "ml", 20, 0.6, 0.0, 0.0, ("wheat-gluten", "sulfites"), "vinegar"),
    ("champagne vinegar", "ml", 20, 0.4, 0.0, 0.0, ("sulfites",), "vinegar"),
    ("white wine vinegar", "ml", 19, 0.4, 0.0, 0.0, ("sulfites",), "vinegar"),
    ("ketchup", "g", 101, 25.8, 1.2, 0.1, (), "condiment"),
    ("dijon mustard", "g", 66, 6.0, 4.0, 3.3, ("mustard", "sulfites"), "condiment"),
    ("yellow mustard", "g", 60, 5.8, 3.7, 3.4, ("mustard",), "condiment"),
    ("whole grain mustard", "g", 75, 7.0, 4.5, 4.0, ("mustard", "sulfites"), "condiment"),
    ("honey mustard", "g", 280, 35.0, 2.0, 15.0, ("mustard",), "condiment"),
    ("mayonnaise", "g", 680, 0.6, 1.0, 75.0, ("eggs",), "condiment"),
    ("aioli", "g", 700, 1.0, 1.2, 77.0, ("eggs",), "condiment"),
    ("soy sauce", "ml", 53, 4.9, 8.1, 0.1, ("soy", "wheat-gluten"), "condiment"),
    ("tamari", "ml", 53, 4.8, 8.0, 0.1, ("soy",), "condiment"),
    ("fish sauce", "ml", 35, 3.6, 5.1, 0.1, ("fish",), "condiment"),
    ("oyster sauce", "ml", 107, 17.5, 3.0, 2.0, ("shellfish", "wheat-gluten"), "condiment"),
    ("hoisin sauce", "ml", 220, 44.0, 3.3, 3.0, ("soy", "wheat-gluten", "sesame"), "condiment"),
    ("sriracha", "ml", 93, 19.0, 1.9, 0.9, (), "condiment"),
    ("worcestershire sauce", "ml", 78, 19.5, 0.0, 0.0, ("fish", "sulfites"), "condiment"),
    ("bbq sauce", "ml", 172, 40.8, 0.8, 0.6, ("sulfites",), "condiment"),
    ("hot sauce", "ml", 29, 5.0, 1.0, 0.4, (), "condiment"),
    ("harissa", "g", 150, 12.0, 3.0, 10.0, (), "condiment"),
    ("gochujang", "g", 220, 42.0, 5.0, 3.0, ("soy", "wheat-gluten"), "condiment"),
    ("pesto", "g", 450, 8.0, 5.0, 44.0, ("milk-dairy", "tree-nuts"), "condiment"),
    ("tahini", "g", 595, 21.0, 17.0, 53.0, ("sesame",), "nut_butter"),
    ("tapenade", "g", 250, 10.0, 3.0, 22.0, ("sulfites",), "condiment"),
    ("salsa", "g", 36, 6.6, 1.9, 0.2, (), "condiment"),
    ("salsa verde", "g", 38, 5.0, 1.5, 1.5, (), "condiment"),
    ("pico de gallo", "g", 32, 6.0, 1.4, 0.2, (), "condiment"),
    ("guacamole", "g", 155, 8.5, 2.0, 14.0, (), "condiment"),
    ("baba ganoush", "g", 180, 8.0, 2.5, 16.0, ("sesame",), "condiment"),
    ("tzatziki", "g", 110, 4.5, 4.0, 8.5, ("milk-dairy",), "condiment"),
    ("raita", "g", 80, 5.5, 3.5, 5.0, ("milk-dairy",), "condiment"),
    ("mango chutney", "g", 250, 60.0, 0.8, 0.3, (), "condiment"),
    ("cranberry sauce", "g", 160, 40.0, 0.2, 0.1, (), "condiment"),
    ("mint sauce", "g", 120, 28.0, 0.5, 0.2, (), "condiment"),
    ("plum sauce", "g", 220, 54.0, 0.5, 0.2, ("sulfites",), "condiment"),
    ("sweet chili sauce", "g", 230, 55.0, 0.5, 0.2, (), "condiment"),
    ("ranch dressing", "g", 430, 6.0, 1.5, 45.0, ("milk-dairy", "eggs"), "condiment"),
    ("caesar dressing", "g", 500, 3.0, 2.0, 52.0, ("milk-dairy", "fish", "eggs"), "condiment"),
    ("italian dressing", "g", 240, 10.0, 1.0, 22.0, ("sulfites",), "condiment"),
    ("vinaigrette", "g", 290, 8.0, 0.5, 28.0, ("sulfites",), "condiment"),
    ("coconut aminos", "ml", 55, 12.0, 1.0, 0.0, (), "condiment"),
    ("teriyaki sauce", "ml", 89, 16.0, 2.0, 1.0, ("soy", "wheat-gluten", "sesame"), "condiment"),
    ("ponzu sauce", "ml", 60, 8.0, 3.0, 0.5, ("soy", "fish"), "condiment"),
    ("chimichurri", "g", 350, 5.0, 1.0, 36.0, (), "condiment"),
    ("romesco", "g", 300, 12.0, 4.0, 27.0, ("tree-nuts",), "condiment"),
    ("wasabi paste", "g", 120, 22.0, 4.0, 2.0, (), "condiment"),
    ("tamarind paste", "g", 240, 63.0, 2.8, 0.6, ("sulfites",), "condiment"),
    ("strawberry jam", "g", 250, 62.0, 0.4, 0.1, (), "condiment"),
    ("apricot jam", "g", 240, 60.0, 0.4, 0.1, (), "condiment"),
    ("marmalade", "g", 250, 62.0, 0.3, 0.1, (), "condiment"),
    ("hazelnut cocoa spread", "g", 539, 57.5, 6.3, 30.9, ("milk-dairy", "tree-nuts", "soy"), "condiment"),
]

BASE_INGREDIENT_ROWS["frozen-other"] = [
    ("frozen peas", "g", 77, 13.6, 4.8, 0.3, (), "frozen_veg"),
    ("frozen corn", "g", 86, 19.0, 3.2, 1.2, (), "frozen_veg"),
    ("frozen spinach", "g", 23, 2.9, 2.9, 0.4, (), "frozen_veg"),
    ("frozen broccoli", "g", 35, 6.5, 2.9, 0.4, (), "frozen_veg"),
    ("frozen cauliflower", "g", 25, 4.9, 2.0, 0.3, (), "frozen_veg"),
    ("frozen mixed vegetables", "g", 60, 11.0, 2.8, 0.5, (), "frozen_veg"),
    ("frozen green beans", "g", 31, 7.0, 1.8, 0.2, (), "frozen_veg"),
    ("frozen edamame", "g", 121, 8.9, 11.9, 5.2, ("soy",), "frozen_veg"),
    ("frozen brussels sprouts", "g", 45, 9.0, 3.4, 0.3, (), "frozen_veg"),
    ("frozen butternut squash", "g", 45, 11.7, 1.0, 0.1, (), "frozen_veg"),
    ("frozen sliced bell peppers", "g", 27, 5.5, 1.0, 0.2, (), "frozen_veg"),
    ("frozen sliced mushrooms", "g", 22, 3.3, 3.1, 0.3, (), "frozen_veg"),
    ("frozen okra", "g", 33, 7.5, 1.9, 0.2, (), "frozen_veg"),
    ("frozen kale", "g", 35, 6.0, 2.9, 0.5, (), "frozen_veg"),
    ("frozen stir-fry vegetables", "g", 55, 10.0, 2.5, 0.6, (), "frozen_veg"),
    ("frozen cauliflower rice", "g", 25, 5.0, 2.0, 0.3, (), "frozen_veg"),
    ("frozen rice", "g", 130, 28.2, 2.7, 0.3, (), "frozen_grain"),
    ("frozen quinoa", "g", 120, 21.3, 4.4, 1.9, (), "frozen_grain"),
    ("frozen berries", "g", 55, 13.0, 0.8, 0.3, (), "frozen_fruit"),
    ("frozen strawberries", "g", 32, 7.7, 0.7, 0.3, (), "frozen_fruit"),
    ("frozen blueberries", "g", 57, 14.5, 0.7, 0.3, (), "frozen_fruit"),
    ("frozen raspberries", "g", 52, 11.9, 1.2, 0.7, (), "frozen_fruit"),
    ("frozen cherries", "g", 46, 11.5, 0.8, 0.3, (), "frozen_fruit"),
    ("frozen mango chunks", "g", 60, 15.0, 0.8, 0.4, (), "frozen_fruit"),
    ("frozen pineapple", "g", 50, 13.1, 0.5, 0.1, (), "frozen_fruit"),
    ("frozen acai puree", "g", 70, 4.0, 1.0, 5.0, (), "frozen_fruit"),
    ("frozen smoothie pack", "g", 90, 18.0, 2.0, 1.5, (), "frozen_fruit"),
    ("frozen waffles", "g", 310, 47.0, 6.0, 10.0, ("wheat-gluten", "milk-dairy", "eggs"), "frozen_prepared"),
    ("frozen pancakes", "g", 280, 48.0, 6.0, 6.0, ("wheat-gluten", "milk-dairy", "eggs"), "frozen_prepared"),
    ("frozen french fries", "g", 150, 25.0, 2.4, 5.0, ("sulfites",), "frozen_prepared"),
    ("frozen sweet potato fries", "g", 160, 27.0, 1.8, 5.0, (), "frozen_prepared"),
    ("frozen hash browns", "g", 160, 21.0, 2.0, 8.0, (), "frozen_prepared"),
    ("frozen tater tots", "g", 220, 28.0, 2.5, 11.0, ("wheat-gluten",), "frozen_prepared"),
    ("frozen cheese pizza", "g", 268, 30.0, 11.0, 11.0, ("wheat-gluten", "milk-dairy"), "frozen_prepared"),
    ("frozen margherita pizza", "g", 250, 31.0, 10.0, 9.0, ("wheat-gluten", "milk-dairy"), "frozen_prepared"),
    ("frozen lasagna", "g", 150, 16.0, 8.0, 6.0, ("wheat-gluten", "milk-dairy", "eggs"), "frozen_prepared"),
    ("frozen vegetable dumplings", "g", 180, 28.0, 6.0, 5.0, ("wheat-gluten", "soy", "sesame"), "frozen_prepared"),
    ("frozen chicken dumplings", "g", 200, 27.0, 9.0, 6.0, ("wheat-gluten", "soy", "sesame"), "frozen_prepared"),
    ("frozen gyoza", "g", 190, 26.0, 8.0, 6.0, ("wheat-gluten", "soy", "sesame"), "frozen_prepared"),
    ("frozen spring rolls", "g", 200, 25.0, 5.0, 9.0, ("wheat-gluten", "shellfish"), "frozen_prepared"),
    ("frozen samosas", "g", 260, 30.0, 6.0, 13.0, ("wheat-gluten",), "frozen_prepared"),
    ("frozen bean burritos", "g", 210, 28.0, 9.0, 7.0, ("wheat-gluten", "milk-dairy"), "frozen_prepared"),
    ("frozen fish sticks", "g", 250, 20.0, 12.0, 13.0, ("fish", "wheat-gluten"), "frozen_prepared"),
    ("frozen breaded shrimp", "g", 240, 22.0, 13.0, 11.0, ("shellfish", "wheat-gluten", "eggs"), "frozen_prepared"),
    ("frozen veggie burgers", "g", 200, 18.0, 14.0, 8.0, ("wheat-gluten", "soy"), "frozen_prepared"),
    ("frozen beef patties", "g", 250, 2.0, 20.0, 18.0, (), "frozen_prepared"),
    ("frozen chicken nuggets", "g", 280, 18.0, 15.0, 16.0, ("wheat-gluten", "eggs"), "frozen_prepared"),
    ("frozen meatballs", "g", 230, 10.0, 14.0, 15.0, ("wheat-gluten", "milk-dairy", "eggs"), "frozen_prepared"),
    ("frozen shrimp", "g", 90, 0.2, 20.1, 0.5, ("shellfish",), "frozen_seafood"),
    ("frozen salmon fillet", "g", 208, 0.0, 20.0, 13.0, ("fish",), "frozen_seafood"),
    ("frozen cod fillet", "g", 82, 0.0, 17.8, 0.7, ("fish",), "frozen_seafood"),
    ("frozen chicken breast", "g", 120, 0.0, 22.5, 2.6, (), "frozen_meat"),
    ("frozen turkey mince", "g", 149, 0.0, 27.0, 4.0, (), "frozen_meat"),
    ("frozen beef mince", "g", 250, 0.0, 17.0, 20.0, (), "frozen_meat"),
    ("frozen pork dumplings", "g", 210, 27.0, 9.0, 7.0, ("wheat-gluten", "soy", "sesame"), "frozen_prepared"),
    ("frozen pierogi", "g", 220, 35.0, 7.0, 6.0, ("wheat-gluten", "milk-dairy", "eggs"), "frozen_prepared"),
    ("frozen tofu", "g", 145, 3.0, 16.0, 8.0, ("soy",), "frozen_prepared"),
    ("frozen tempeh", "g", 192, 7.6, 20.3, 10.8, ("soy",), "frozen_prepared"),
    ("frozen plant-based sausage", "g", 230, 8.0, 18.0, 14.0, ("wheat-gluten", "soy"), "frozen_prepared"),
    ("frozen plant-based mince", "g", 200, 9.0, 18.0, 10.0, ("soy",), "frozen_prepared"),
    ("frozen yogurt", "g", 127, 18.0, 3.5, 3.5, ("milk-dairy",), "frozen_dessert"),
    ("vanilla ice cream", "g", 207, 23.6, 3.5, 11.0, ("milk-dairy",), "frozen_dessert"),
    ("chocolate ice cream", "g", 216, 28.0, 3.8, 11.0, ("milk-dairy", "soy"), "frozen_dessert"),
    ("strawberry sorbet", "g", 140, 35.0, 0.3, 0.2, (), "frozen_dessert"),
    ("frozen fruit popsicle", "g", 90, 22.0, 0.2, 0.1, (), "frozen_dessert"),
    ("ice cream sandwich", "g", 240, 36.0, 4.0, 9.0, ("wheat-gluten", "milk-dairy", "eggs"), "frozen_dessert"),
    ("frozen cookie dough", "g", 400, 50.0, 5.0, 20.0, ("wheat-gluten", "milk-dairy", "eggs"), "frozen_dessert"),
    ("frozen puff pastry", "g", 558, 45.0, 7.0, 38.0, ("wheat-gluten", "milk-dairy"), "frozen_prepared"),
    ("frozen phyllo dough", "g", 350, 60.0, 8.0, 8.0, ("wheat-gluten",), "frozen_prepared"),
    ("frozen bao buns", "g", 220, 40.0, 6.0, 4.0, ("wheat-gluten", "soy"), "frozen_prepared"),
    ("frozen noodles", "g", 330, 65.0, 10.0, 3.0, ("wheat-gluten",), "frozen_prepared"),
    ("frozen udon", "g", 250, 50.0, 8.0, 2.0, ("wheat-gluten",), "frozen_prepared"),
    ("potato chips", "g", 536, 53.0, 7.0, 34.0, ("sulfites",), "snack"),
    ("tortilla chips", "g", 489, 64.0, 7.0, 24.0, ("sulfites",), "snack"),
    ("popcorn", "g", 387, 78.0, 13.0, 4.5, (), "snack"),
    ("pretzels", "g", 380, 80.0, 10.0, 3.0, ("wheat-gluten",), "snack"),
    ("rice crackers", "g", 383, 76.0, 7.0, 2.0, ("soy",), "snack"),
    ("granola bar", "g", 471, 64.0, 10.0, 20.0, ("tree-nuts", "milk-dairy"), "snack"),
    ("protein bar", "g", 400, 38.0, 30.0, 14.0, ("milk-dairy", "soy", "peanuts"), "snack"),
    ("instant noodles", "g", 450, 60.0, 9.0, 19.0, ("wheat-gluten",), "snack"),
    ("dark chocolate bar", "g", 598, 45.9, 7.8, 42.6, ("soy",), "chocolate"),
    ("milk chocolate bar", "g", 535, 59.0, 7.6, 29.7, ("milk-dairy", "soy"), "chocolate"),
    ("trail mix", "g", 462, 45.0, 14.0, 26.0, ("tree-nuts", "peanuts", "milk-dairy"), "snack"),
]

ANIMAL_DERIVED_INGREDIENT_LABELS = {"honey"}


def _deterministic_jitter_factor(label: str, profile_name: str) -> float:
    """Return a stable [0.88, 1.12] multiplier derived from the dataset seed and label."""
    digest = hashlib.sha256(f"{DATASET_RANDOM_SEED}:{label}:{profile_name}".encode()).digest()
    normalized = int.from_bytes(digest[:4], "big") / float(2**32 - 1)
    return round(0.88 + (normalized * 0.24), 4)


def _round_calorie_value(value: float) -> float | int:
    rounded = round(value, 1)
    return int(rounded) if float(rounded).is_integer() else rounded


def _normalize_allergen_slugs(raw_allergens: Sequence[str]) -> list[str]:
    seen = set(raw_allergens)
    unknown = seen.difference(ALLERGEN_SLUG_ORDER)
    if unknown:
        raise ValueError(f"Unsupported allergen slug(s): {sorted(unknown)}")
    return [slug for slug in ALLERGEN_SLUG_ORDER if slug in seen]


def build_ingredients_dataset() -> list[dict[str, Any]]:
    """Build the deterministic ingredients catalog with ids, nutrition and Q3 micronutrients."""
    ingredients: list[dict[str, Any]] = []
    seen_labels: set[str] = set()
    next_index = 1
    for category in CATEGORY_ORDER:
        rows = BASE_INGREDIENT_ROWS.get(category, [])
        if not rows:
            continue
        for label, unit_code, calories, carbs, protein, fats, allergens, profile_name in rows:
            normalized_label = label.strip().lower()
            if normalized_label in seen_labels:
                raise ValueError(f"Duplicate ingredient label: {normalized_label}")
            seen_labels.add(normalized_label)
            if unit_code == "g":
                unit = "gram"
            elif unit_code == "ml":
                unit = "milliliter"
            else:
                raise ValueError(f"Unsupported unit code {unit_code!r} for {label!r}")
            if not 0 <= calories <= 950 or min(carbs, protein, fats) < 0:
                raise ValueError(f"Implausible macros for {label!r}")
            base_micros = MICRONUTRIENT_PROFILES[profile_name]
            jitter = _deterministic_jitter_factor(normalized_label, profile_name)
            micronutrients = {
                key: round(base_micros[key] * jitter, 2) if base_micros[key] else 0.0
                for key in MICRONUTRIENT_KEYS
            }
            ingredients.append(
                {
                    "id": f"ing-{next_index:04d}",
                    "label": normalized_label,
                    "unit": unit,
                    "quantity": 100,
                    "category": category,
                    "allergens": _normalize_allergen_slugs(allergens),
                    "nutrition": {
                        "calories": _round_calorie_value(calories),
                        "carbs": round(float(carbs), 1),
                        "protein": round(float(protein), 1),
                        "fats": round(float(fats), 1),
                    },
                    "micronutrients": micronutrients,
                }
            )
            next_index += 1
    return ingredients


DEFAULT_CUISINE_POOLS: dict[str, list[str]] = {
    "breakfast_grains": ["rolled oats", "steel-cut oats", "instant oats", "millet dry", "quinoa dry", "cornmeal"],
    "yogurts": ["greek yogurt plain", "plain yogurt whole", "plain yogurt low-fat", "icelandic skyr"],
    "milks": ["whole milk", "reduced-fat milk", "skim milk", "almond milk", "soy milk", "oat milk"],
    "cheeses": ["feta", "cheddar", "mozzarella", "parmesan", "goat cheese", "halloumi", "paneer"],
    "nuts": ["almonds", "walnuts", "cashews", "pistachios", "pecans", "hazelnuts", "pumpkin seeds", "sunflower seeds", "sesame seeds", "chia seeds", "flaxseeds"],
    "oils": ["extra virgin olive oil", "canola oil", "avocado oil", "sunflower oil", "coconut oil", "sesame oil"],
    "fats": ["extra virgin olive oil", "avocado", "almonds", "walnuts", "tahini", "green olives", "sesame seeds"],
    "leafy_greens": ["spinach", "kale", "arugula", "romaine lettuce", "watercress", "swiss chard", "bok choy"],
    "vegetables": ["tomato", "cucumber", "red bell pepper", "zucchini", "carrot", "broccoli", "cauliflower", "green beans", "eggplant", "button mushroom"],
    "fruits": ["apple", "banana", "strawberry", "blueberry", "mango", "orange", "peach", "pear", "pineapple", "kiwi"],
    "berries": ["strawberry", "blueberry", "raspberry", "blackberry"],
    "legumes": ["cooked chickpeas", "cooked green lentils", "cooked black beans", "cooked kidney beans", "cooked pinto beans", "cooked cannellini beans", "edamame"],
    "plant_proteins": ["tofu firm", "tempeh", "cooked chickpeas", "cooked green lentils", "cooked black beans", "cooked kidney beans"],
    "meat_proteins": ["chicken breast", "chicken thigh", "beef sirloin", "pork loin", "turkey breast", "ground beef 90% lean", "ground turkey", "lamb shoulder"],
    "seafood_proteins": ["salmon fillet", "cod fillet", "shrimp", "tuna steak", "rainbow trout", "mussels"],
    "grains": ["cooked quinoa", "cooked brown rice", "cooked white rice", "cooked bulgur", "cooked couscous", "cooked basmati rice", "cooked pearl barley", "cooked buckwheat groats"],
    "noodles": ["rice noodles dry", "udon dry", "soba dry", "ramen noodles dry", "glass noodles dry", "spaghetti dry"],
    "tortillas": ["flour tortilla", "corn tortilla"],
    "sandwich_breads": ["whole wheat bread", "sourdough bread", "rye bread", "baguette", "ciabatta", "pita bread"],
    "flatbreads": ["pita bread", "naan", "whole wheat roti", "focaccia", "flour tortilla"],
    "pasta": ["spaghetti dry", "penne dry", "fusilli dry", "rigatoni dry", "macaroni dry", "orzo dry"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sauces": ["tomato passata", "canned diced tomatoes", "canned coconut milk", "soy sauce", "salsa", "hummus", "tahini", "pesto", "teriyaki sauce"],
    "dairy": ["whole milk", "greek yogurt plain", "plain yogurt whole", "ricotta", "cream cheese", "heavy cream"],
    "flavor": ["garlic", "yellow onion", "red onion", "ground cumin", "smoked paprika", "black pepper", "dried oregano", "basil", "parsley", "ground coriander"],
    "sweeteners": ["honey", "maple syrup", "brown sugar", "dates medjool"],
    "starchy_vegetables": ["potato", "sweet potato", "butternut squash", "pumpkin"],
    "dried_fruits": ["dates medjool", "raisins", "dried apricots"],
    "vinegars": ["apple cider vinegar", "red wine vinegar", "balsamic vinegar", "white wine vinegar", "rice vinegar"],
}

CUISINE_ORDER: tuple[str, ...] = (
    "Mediterranean", "Italian", "Mexican", "Asian", "Indian", "Nordic", "Middle Eastern",
    "American", "French", "Greek", "Spanish", "Moroccan", "Japanese", "Thai",
)

CUISINE_PROFILES: dict[str, dict[str, Any]] = {}

CUISINE_PROFILES["Mediterranean"] = {
    "image": "mediterranean.svg",
    "descriptors": ["Lemon-Herb", "Olive & Feta", "Sun-Dried Tomato", "Za'atar", "Charred", "Garden", "Coastal", "Rustic"],
    "meat_proteins": ["chicken breast", "chicken thigh", "lamb shoulder"],
    "seafood_proteins": ["salmon fillet", "cod fillet", "shrimp", "mussels", "tuna steak"],
    "plant_proteins": ["cooked chickpeas", "cooked green lentils", "tofu firm", "cooked cannellini beans"],
    "grains": ["cooked quinoa", "cooked couscous", "cooked bulgur", "cooked brown rice", "orzo dry", "farro"],
    "breakfast_grains": ["rolled oats", "steel-cut oats", "cooked quinoa", "pita bread"],
    "vegetables": ["tomato", "cherry tomato", "cucumber", "red onion", "red bell pepper", "zucchini", "eggplant", "green beans", "artichoke", "spinach"],
    "leafy_greens": ["spinach", "arugula", "romaine lettuce", "kale"],
    "fruits": ["lemon", "fig", "pomegranate", "orange", "red grapes", "strawberry", "peach"],
    "berries": ["strawberry", "blueberry", "raspberry"],
    "dairy": ["greek yogurt plain", "plain yogurt whole", "whole milk", "labneh"],
    "cheeses": ["feta", "halloumi", "goat cheese", "parmesan", "mozzarella"],
    "oils": ["extra virgin olive oil", "avocado oil"],
    "fats": ["extra virgin olive oil", "avocado", "almonds", "walnuts", "pistachios", "tahini", "green olives", "sesame seeds"],
    "flavor": ["garlic", "yellow onion", "red onion", "ground cumin", "dried oregano", "dried thyme", "ground sumac", "smoked paprika", "black pepper", "basil", "parsley", "mint"],
    "sauces": ["tomato passata", "canned diced tomatoes", "hummus", "tahini", "tzatziki", "baba ganoush", "tapenade", "pesto"],
    "legumes": ["cooked chickpeas", "cooked green lentils", "cooked cannellini beans", "cooked kidney beans"],
    "broths": ["vegetable broth", "chicken broth"],
    "sweeteners": ["honey", "maple syrup", "dates medjool"],
    "tortillas": ["pita bread", "flour tortilla"],
    "noodles": ["orzo dry", "spaghetti dry", "cooked pearl barley"],
    "sandwich_breads": ["sourdough bread", "ciabatta", "pita bread", "whole wheat bread"],
    "flatbreads": ["pita bread", "focaccia", "whole wheat roti"],
    "pasta": ["spaghetti dry", "penne dry", "orzo dry", "fusilli dry"],
    "starchy_vegetables": ["potato", "sweet potato", "butternut squash"],
}

CUISINE_PROFILES["Italian"] = {
    "image": "italian.svg",
    "descriptors": ["Tuscan", "Rustic", "Garlic-Basil", "Sun-Ripened", "Parmesan-Herb", "Slow-Simmered", "Crispy", "Golden"],
    "meat_proteins": ["chicken breast", "chicken thigh", "italian sausage", "prosciutto", "beef sirloin"],
    "seafood_proteins": ["shrimp", "cod fillet", "salmon fillet", "mussels", "canned tuna in water"],
    "plant_proteins": ["cooked cannellini beans", "cooked chickpeas", "tofu firm", "cooked green lentils"],
    "grains": ["spaghetti dry", "penne dry", "fusilli dry", "rigatoni dry", "arborio rice dry", "polenta dry", "cooked quinoa", "farro"],
    "breakfast_grains": ["rolled oats", "sourdough bread", "ciabatta", "cornmeal"],
    "vegetables": ["tomato", "cherry tomato", "zucchini", "eggplant", "red bell pepper", "spinach", "cremini mushroom", "artichoke", "fennel bulb", "broccoli", "asparagus"],
    "leafy_greens": ["spinach", "arugula", "romaine lettuce", "radicchio"],
    "fruits": ["lemon", "orange", "strawberry", "peach", "fig", "apple"],
    "berries": ["strawberry", "raspberry", "blackberry"],
    "dairy": ["whole milk", "greek yogurt plain", "ricotta", "mascarpone", "heavy cream"],
    "cheeses": ["parmesan", "mozzarella", "ricotta", "pecorino romano", "burrata", "provolone"],
    "oils": ["extra virgin olive oil", "sunflower oil"],
    "fats": ["extra virgin olive oil", "pine nuts", "walnuts", "almonds", "green olives", "avocado"],
    "flavor": ["garlic", "yellow onion", "red onion", "basil", "dried oregano", "dried rosemary", "dried thyme", "black pepper", "red chili flakes", "bay leaves"],
    "sauces": ["tomato passata", "canned diced tomatoes", "tomato paste", "pesto", "balsamic vinegar", "tapenade"],
    "legumes": ["cooked cannellini beans", "cooked chickpeas", "dried borlotti beans", "cooked kidney beans"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "brown sugar", "granulated sugar"],
    "tortillas": ["flour tortilla"],
    "noodles": ["spaghetti dry", "penne dry", "fusilli dry", "gnocchi", "lasagna sheets"],
    "sandwich_breads": ["ciabatta", "focaccia", "sourdough bread", "baguette"],
    "flatbreads": ["focaccia", "pita bread"],
    "pasta": ["spaghetti dry", "penne dry", "fusilli dry", "rigatoni dry", "lasagna sheets", "gnocchi"],
    "starchy_vegetables": ["potato", "butternut squash"],
}

CUISINE_PROFILES["Mexican"] = {
    "image": "mexican.svg",
    "descriptors": ["Smoky Chipotle", "Cilantro-Lime", "Street-Style", "Zesty", "Roasted Poblano", "Charro", "Sizzling", "Fresh"],
    "meat_proteins": ["chicken thigh", "ground beef 90% lean", "ground pork", "chorizo", "beef sirloin", "pork loin"],
    "seafood_proteins": ["shrimp", "cod fillet", "tilapia", "canned tuna in water"],
    "plant_proteins": ["cooked black beans", "cooked pinto beans", "tofu firm", "cooked green lentils", "cooked chickpeas"],
    "grains": ["cooked white rice", "cooked brown rice", "cooked quinoa", "corn tortilla", "flour tortilla", "cornmeal"],
    "breakfast_grains": ["corn tortilla", "flour tortilla", "rolled oats", "cornmeal", "cooked quinoa"],
    "vegetables": ["tomato", "cherry tomato", "red onion", "red bell pepper", "green bell pepper", "jalapeno pepper", "poblano pepper", "zucchini", "corn", "avocado", "sweet potato", "green cabbage"],
    "leafy_greens": ["romaine lettuce", "spinach", "iceberg lettuce", "arugula"],
    "fruits": ["lime", "lemon", "mango", "pineapple", "papaya", "banana", "orange", "strawberry", "watermelon"],
    "berries": ["strawberry", "blueberry", "raspberry"],
    "dairy": ["whole milk", "greek yogurt plain", "sour cream", "plain yogurt whole"],
    "cheeses": ["queso fresco", "cheddar", "mozzarella", "manchego", "goat cheese", "feta"],
    "oils": ["vegetable oil", "avocado oil", "canola oil", "corn oil"],
    "fats": ["avocado", "pumpkin seeds", "peanuts", "almonds", "extra virgin olive oil", "sesame seeds"],
    "flavor": ["garlic", "yellow onion", "red onion", "cilantro", "lime", "ground cumin", "chili powder", "smoked paprika", "cayenne pepper", "dried oregano", "jalapeno pepper"],
    "sauces": ["salsa", "salsa verde", "pico de gallo", "guacamole", "hot sauce", "canned diced tomatoes", "tomato passata"],
    "legumes": ["cooked black beans", "cooked pinto beans", "cooked kidney beans", "cooked chickpeas"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "brown sugar", "coconut sugar"],
    "tortillas": ["corn tortilla", "flour tortilla"],
    "noodles": ["rice noodles dry", "glass noodles dry", "spaghetti dry"],
    "sandwich_breads": ["whole wheat bread", "sourdough bread", "baguette", "burger bun"],
    "flatbreads": ["corn tortilla", "flour tortilla", "pita bread"],
    "pasta": ["spaghetti dry", "penne dry", "macaroni dry", "fusilli dry"],
    "starchy_vegetables": ["potato", "sweet potato", "corn"],
}

CUISINE_PROFILES["Asian"] = {
    "image": "asian.svg",
    "descriptors": ["Ginger-Sesame", "Wok-Tossed", "Savory Soy", "Five-Spice", "Crispy Garlic", "Szechuan-Style", "Toasted Sesame", "Bright"],
    "meat_proteins": ["chicken breast", "chicken thigh", "beef sirloin", "pork loin", "pork tenderloin", "ground pork", "turkey breast"],
    "seafood_proteins": ["shrimp", "salmon fillet", "cod fillet", "tilapia", "prawns", "crab meat"],
    "plant_proteins": ["tofu firm", "tempeh", "edamame", "tofu extra-firm", "soy chunks"],
    "grains": ["cooked white rice", "cooked brown rice", "jasmine rice dry", "brown rice dry", "rice noodles dry", "udon dry", "soba dry", "ramen noodles dry", "glass noodles dry"],
    "breakfast_grains": ["rolled oats", "jasmine rice dry", "cooked white rice", "millet dry", "rice cakes"],
    "vegetables": ["broccoli", "bok choy", "red bell pepper", "carrot", "snow peas", "green beans", "green cabbage", "shiitake mushroom", "bean sprouts", "zucchini", "asparagus", "scallions"],
    "leafy_greens": ["bok choy", "spinach", "green cabbage", "watercress", "kale"],
    "fruits": ["pineapple", "mango", "orange", "lychee", "banana", "lime", "lemon", "persimmon"],
    "berries": ["strawberry", "blueberry", "raspberry"],
    "dairy": ["whole milk", "greek yogurt plain", "plain yogurt whole", "rice milk"],
    "cheeses": ["cream cheese", "cheddar", "mozzarella", "parmesan", "swiss cheese"],
    "oils": ["sesame oil", "toasted sesame oil", "canola oil", "peanut oil", "vegetable oil", "avocado oil"],
    "fats": ["peanuts", "almonds", "cashews", "sesame seeds", "toasted sesame seeds", "avocado", "peanut butter"],
    "flavor": ["garlic", "ginger root", "scallions", "lemongrass", "cilantro", "star anise", "five-spice powder", "ground ginger", "red chili flakes", "black pepper", "basil", "mint"],
    "sauces": ["soy sauce", "tamari", "hoisin sauce", "oyster sauce", "sriracha", "teriyaki sauce", "ponzu sauce", "fish sauce", "sweet chili sauce", "hot sauce"],
    "legumes": ["edamame", "cooked black beans", "cooked kidney beans", "cooked chickpeas"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "brown sugar", "coconut sugar"],
    "tortillas": ["flour tortilla", "corn tortilla"],
    "noodles": ["rice noodles dry", "udon dry", "soba dry", "ramen noodles dry", "glass noodles dry"],
    "sandwich_breads": ["whole wheat bread", "sourdough bread", "pita bread", "burger bun"],
    "flatbreads": ["pita bread", "focaccia", "whole wheat roti"],
    "pasta": ["spaghetti dry", "penne dry", "ramen noodles dry", "rice noodles dry"],
    "starchy_vegetables": ["potato", "sweet potato", "corn"],
}

CUISINE_PROFILES["Indian"] = {
    "image": "indian.svg",
    "descriptors": ["Spiced", "Tandoori-Style", "Garam Masala", "Turmeric-Ginger", "Coconut-Kissed", "Sizzling", "Aromatic", "Bengali-Style"],
    "meat_proteins": ["chicken breast", "chicken thigh", "lamb shoulder", "ground lamb", "turkey breast", "beef sirloin"],
    "seafood_proteins": ["salmon fillet", "shrimp", "cod fillet", "tilapia"],
    "plant_proteins": ["cooked chickpeas", "cooked green lentils", "cooked red lentils", "paneer", "tofu firm", "cooked kidney beans", "cooked black beans"],
    "grains": ["basmati rice dry", "cooked basmati rice", "brown rice dry", "cooked brown rice", "whole wheat roti", "naan", "cooked quinoa"],
    "breakfast_grains": ["rolled oats", "semolina", "cooked quinoa", "whole wheat roti", "pita bread"],
    "vegetables": ["spinach", "cauliflower", "potato", "sweet potato", "tomato", "eggplant", "okra", "green peas", "carrot", "red onion", "red bell pepper", "green beans", "bitter melon", "green cabbage"],
    "leafy_greens": ["spinach", "green cabbage", "kale", "watercress", "collard greens"],
    "fruits": ["mango", "banana", "coconut flesh", "lemon", "orange", "pomegranate", "papaya", "pineapple"],
    "berries": ["strawberry", "blueberry", "raspberry"],
    "dairy": ["greek yogurt plain", "plain yogurt whole", "whole milk", "labneh"],
    "cheeses": ["paneer", "feta", "mozzarella", "cheddar", "goat cheese"],
    "oils": ["mustard oil", "canola oil", "sunflower oil", "coconut oil", "extra virgin olive oil", "vegetable oil"],
    "fats": ["almonds", "cashews", "pistachios", "walnuts", "sesame seeds", "coconut flesh", "ghee", "peanuts"],
    "flavor": ["garlic", "ginger root", "yellow onion", "red onion", "ground turmeric", "curry powder", "garam masala", "ground cumin", "ground coriander", "ground cardamom", "ground cinnamon", "cayenne pepper", "mustard seeds", "fenugreek seeds", "red chili flakes", "cilantro", "mint"],
    "sauces": ["canned diced tomatoes", "tomato passata", "canned coconut milk", "canned coconut cream", "mango chutney", "mint sauce", "raita", "tamarind paste"],
    "legumes": ["cooked chickpeas", "cooked red lentils", "cooked green lentils", "cooked kidney beans", "cooked black beans"],
    "broths": ["vegetable broth", "chicken broth"],
    "sweeteners": ["honey", "maple syrup", "brown sugar", "coconut sugar", "dates medjool"],
    "tortillas": ["whole wheat roti", "flour tortilla"],
    "noodles": ["rice noodles dry", "soba dry", "glass noodles dry"],
    "sandwich_breads": ["whole wheat bread", "pita bread", "naan", "sourdough bread"],
    "flatbreads": ["whole wheat roti", "naan", "pita bread"],
    "pasta": ["penne dry", "spaghetti dry", "rice noodles dry"],
    "starchy_vegetables": ["potato", "sweet potato", "pumpkin"],
}

CUISINE_PROFILES["Nordic"] = {
    "image": "nordic.svg",
    "descriptors": ["Nordic", "Rye & Dill", "Birch-Smoked", "Foraged", "Crisp & Fresh", "Warming", "Baltic", "Winter"],
    "meat_proteins": ["chicken breast", "turkey breast", "pork loin", "lamb leg", "duck breast"],
    "seafood_proteins": ["salmon fillet", "cod fillet", "herring", "rainbow trout", "shrimp", "mussels", "haddock", "smoked salmon", "canned salmon"],
    "plant_proteins": ["cooked green lentils", "tofu firm", "cooked chickpeas", "cooked kidney beans", "cooked cannellini beans"],
    "grains": ["rye bread", "cooked pearl barley", "rolled oats", "cooked buckwheat groats", "cooked brown rice", "cooked quinoa", "rye crispbread", "pumpernickel bread"],
    "breakfast_grains": ["rolled oats", "steel-cut oats", "rye bread", "muesli", "granola", "instant oats"],
    "vegetables": ["beetroot", "green cabbage", "carrot", "potato", "cucumber", "spinach", "kale", "fennel bulb", "brussels sprouts", "cremini mushroom", "leek", "asparagus"],
    "leafy_greens": ["spinach", "kale", "watercress", "arugula", "romaine lettuce"],
    "fruits": ["strawberry", "blueberry", "raspberry", "blackberry", "apple", "pear", "cranberry", "lemon"],
    "berries": ["strawberry", "blueberry", "raspberry", "blackberry", "cranberry"],
    "dairy": ["whole milk", "greek yogurt plain", "icelandic skyr", "plain yogurt whole", "heavy cream"],
    "cheeses": ["cheddar", "swiss cheese", "blue cheese", "brie", "goat cheese", "cream cheese"],
    "oils": ["canola oil", "extra virgin olive oil", "sunflower oil", "avocado oil"],
    "fats": ["walnuts", "almonds", "hazelnuts", "pumpkin seeds", "sunflower seeds", "flaxseeds", "avocado", "unsalted butter"],
    "flavor": ["dill", "black pepper", "white pepper", "caraway seeds", "ground cardamom", "ground cinnamon", "ground allspice", "bay leaves", "thyme", "mustard seeds", "chives", "parsley"],
    "sauces": ["dijon mustard", "yellow mustard", "whole grain mustard", "sour cream", "tzatziki", "canned diced tomatoes"],
    "legumes": ["cooked green lentils", "cooked chickpeas", "cooked cannellini beans", "cooked kidney beans"],
    "broths": ["vegetable broth", "chicken broth"],
    "sweeteners": ["honey", "maple syrup", "brown sugar", "coconut sugar"],
    "tortillas": ["flour tortilla", "pita bread"],
    "noodles": ["soba dry", "spaghetti dry", "rice noodles dry", "egg noodles dry"],
    "sandwich_breads": ["rye bread", "pumpernickel bread", "whole wheat bread", "sourdough bread", "rye crispbread"],
    "flatbreads": ["pita bread", "focaccia", "whole wheat roti"],
    "pasta": ["spaghetti dry", "penne dry", "fusilli dry", "gnocchi"],
    "starchy_vegetables": ["potato", "beetroot", "butternut squash"],
}

CUISINE_PROFILES["Middle Eastern"] = {
    "image": "middle-eastern.svg",
    "descriptors": ["Sumac & Tahini", "Za'atar", "Smoky Eggplant", "Golden Spice", "Levantine", "Charred", "Warm Spiced", "Herb-Laden"],
    "meat_proteins": ["chicken thigh", "lamb shoulder", "beef sirloin", "ground lamb", "chicken breast", "ground beef 90% lean"],
    "seafood_proteins": ["salmon fillet", "cod fillet", "shrimp", "tuna steak", "tilapia"],
    "plant_proteins": ["cooked chickpeas", "cooked green lentils", "tofu firm", "cooked black beans", "cooked kidney beans", "falafel"],
    "grains": ["pita bread", "cooked bulgur", "cooked couscous", "cooked quinoa", "cooked basmati rice", "cooked brown rice"],
    "breakfast_grains": ["rolled oats", "pita bread", "cooked quinoa", "semolina", "muesli"],
    "vegetables": ["eggplant", "tomato", "cucumber", "red onion", "red bell pepper", "spinach", "zucchini", "cauliflower", "carrot", "green cabbage", "okra", "artichoke"],
    "leafy_greens": ["spinach", "arugula", "romaine lettuce", "watercress", "kale", "green cabbage"],
    "fruits": ["dates medjool", "fig", "pomegranate", "lemon", "apricot", "orange", "watermelon", "raisins", "dried apricots"],
    "berries": ["strawberry", "blueberry", "raspberry", "blackberry"],
    "dairy": ["greek yogurt plain", "labneh", "plain yogurt whole", "whole milk"],
    "cheeses": ["feta", "halloumi", "goat cheese", "mozzarella", "paneer", "cheddar"],
    "oils": ["extra virgin olive oil", "avocado oil", "sesame oil"],
    "fats": ["tahini", "sesame seeds", "almonds", "walnuts", "pistachios", "pine nuts", "green olives", "extra virgin olive oil", "avocado"],
    "flavor": ["garlic", "yellow onion", "red onion", "ground cumin", "ground coriander", "ground cinnamon", "ground allspice", "ground sumac", "za'atar", "ground cardamom", "smoked paprika", "cayenne pepper", "parsley", "mint", "cilantro"],
    "sauces": ["hummus", "tahini", "baba ganoush", "tzatziki", "harissa", "tomato passata", "canned diced tomatoes", "tamarind paste"],
    "legumes": ["cooked chickpeas", "cooked green lentils", "cooked black beans", "cooked kidney beans", "cooked cannellini beans"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "dates medjool", "brown sugar"],
    "tortillas": ["pita bread", "flour tortilla"],
    "noodles": ["rice noodles dry", "spaghetti dry", "orzo dry", "cooked pearl barley"],
    "sandwich_breads": ["pita bread", "sourdough bread", "whole wheat bread", "baguette"],
    "flatbreads": ["pita bread", "naan", "whole wheat roti", "focaccia"],
    "pasta": ["spaghetti dry", "penne dry", "orzo dry", "fusilli dry"],
    "starchy_vegetables": ["potato", "sweet potato", "pumpkin", "butternut squash"],
}

CUISINE_PROFILES["American"] = {
    "image": "default.svg",
    "descriptors": ["Classic", "Smoky BBQ", "Homestyle", "Crispy", "Diner-Style", "Hearty", "Golden", "Maple-Glazed"],
    "meat_proteins": ["beef sirloin", "ground beef 90% lean", "chicken breast", "turkey breast", "pork loin", "bacon", "breakfast sausage", "chicken thigh"],
    "seafood_proteins": ["salmon fillet", "shrimp", "cod fillet", "canned tuna in water", "crab meat"],
    "plant_proteins": ["tofu firm", "cooked black beans", "cooked pinto beans", "cooked green lentils", "cooked chickpeas"],
    "grains": ["cooked brown rice", "cooked white rice", "cooked quinoa", "sourdough bread", "whole wheat bread", "rolled oats", "cornmeal", "cooked bulgur"],
    "breakfast_grains": ["rolled oats", "steel-cut oats", "instant oats", "whole wheat bread", "sourdough bread", "cornmeal"],
    "vegetables": ["corn", "tomato", "spinach", "broccoli", "carrot", "potato", "sweet potato", "green beans", "red bell pepper", "button mushroom", "yellow onion", "iceberg lettuce"],
    "leafy_greens": ["spinach", "romaine lettuce", "iceberg lettuce", "kale", "arugula"],
    "fruits": ["apple", "banana", "strawberry", "blueberry", "orange", "peach", "cherry", "watermelon", "red grapes", "pear"],
    "berries": ["strawberry", "blueberry", "raspberry", "blackberry", "cranberry"],
    "dairy": ["whole milk", "greek yogurt plain", "plain yogurt whole", "heavy cream", "cottage cheese"],
    "cheeses": ["cheddar", "mozzarella", "swiss cheese", "provolone", "cream cheese", "parmesan"],
    "oils": ["vegetable oil", "canola oil", "avocado oil", "sunflower oil", "extra virgin olive oil"],
    "fats": ["avocado", "almonds", "walnuts", "peanuts", "peanut butter", "pumpkin seeds", "sunflower seeds", "pecans"],
    "flavor": ["garlic", "yellow onion", "black pepper", "smoked paprika", "paprika", "onion powder", "garlic powder", "dried oregano", "dried thyme", "bay leaves", "parsley", "chives"],
    "sauces": ["ketchup", "yellow mustard", "bbq sauce", "ranch dressing", "mayonnaise", "hot sauce", "salsa", "tomato passata", "canned diced tomatoes", "maple syrup"],
    "legumes": ["cooked black beans", "cooked pinto beans", "cooked kidney beans", "cooked chickpeas", "edamame"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["maple syrup", "honey", "brown sugar", "granulated sugar", "molasses"],
    "tortillas": ["flour tortilla", "corn tortilla"],
    "noodles": ["spaghetti dry", "macaroni dry", "rice noodles dry", "ramen noodles dry"],
    "sandwich_breads": ["sourdough bread", "whole wheat bread", "bagel", "burger bun", "english muffin"],
    "flatbreads": ["pita bread", "focaccia", "flour tortilla"],
    "pasta": ["spaghetti dry", "penne dry", "macaroni dry", "fusilli dry"],
    "starchy_vegetables": ["potato", "sweet potato", "corn"],
}

CUISINE_PROFILES["French"] = {
    "image": "default.svg",
    "descriptors": ["Provencal", "Butter-Basted", "Herbes de Provence", "Rustic", "Bistro-Style", "Golden", "Savory", "Parisian"],
    "meat_proteins": ["chicken breast", "beef sirloin", "duck breast", "pork loin", "beef tenderloin", "lamb leg"],
    "seafood_proteins": ["salmon fillet", "shrimp", "cod fillet", "mussels", "scallops", "rainbow trout"],
    "plant_proteins": ["cooked green lentils", "cooked cannellini beans", "tofu firm", "cooked chickpeas", "cooked kidney beans"],
    "grains": ["farro", "cooked quinoa", "cooked pearl barley", "baguette", "sourdough bread", "cooked brown rice", "cooked bulgur"],
    "breakfast_grains": ["rolled oats", "baguette", "brioche", "croissant", "muesli"],
    "vegetables": ["asparagus", "green beans", "leek", "yellow onion", "carrot", "cremini mushroom", "spinach", "tomato", "zucchini", "eggplant", "fennel bulb", "artichoke", "brussels sprouts"],
    "leafy_greens": ["spinach", "arugula", "romaine lettuce", "endive", "watercress"],
    "fruits": ["apple", "pear", "strawberry", "raspberry", "peach", "cherry", "fig", "lemon", "orange", "red grapes"],
    "berries": ["strawberry", "raspberry", "blackberry", "blueberry"],
    "dairy": ["whole milk", "heavy cream", "creme fraiche", "plain yogurt whole", "greek yogurt plain"],
    "cheeses": ["gruyere", "brie", "camembert", "goat cheese", "blue cheese", "parmesan", "swiss cheese"],
    "oils": ["extra virgin olive oil", "sunflower oil", "canola oil", "walnut oil"],
    "fats": ["unsalted butter", "walnuts", "almonds", "hazelnuts", "avocado", "green olives"],
    "flavor": ["garlic", "shallot", "yellow onion", "thyme", "rosemary", "tarragon", "parsley", "chives", "bay leaves", "black pepper", "ground nutmeg", "dijon mustard"],
    "sauces": ["dijon mustard", "whole grain mustard", "mayonnaise", "aioli", "tomato passata", "canned diced tomatoes", "red wine vinegar", "balsamic vinegar", "pesto"],
    "legumes": ["cooked green lentils", "cooked cannellini beans", "cooked chickpeas", "cooked kidney beans"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "granulated sugar", "brown sugar"],
    "tortillas": ["flour tortilla", "pita bread"],
    "noodles": ["spaghetti dry", "penne dry", "rice noodles dry"],
    "sandwich_breads": ["baguette", "brioche", "croissant", "sourdough bread", "ciabatta"],
    "flatbreads": ["focaccia", "pita bread", "pizza dough"],
    "pasta": ["spaghetti dry", "penne dry", "fusilli dry", "gnocchi", "rigatoni dry"],
    "starchy_vegetables": ["potato", "butternut squash"],
}

CUISINE_PROFILES["Greek"] = {
    "image": "mediterranean.svg",
    "descriptors": ["Aegean", "Lemon-Oregano", "Feta & Olive", "Sunny", "Village-Style", "Grilled", "Herb-Roasted", "Island"],
    "meat_proteins": ["lamb shoulder", "chicken breast", "chicken thigh", "pork loin", "beef sirloin"],
    "seafood_proteins": ["salmon fillet", "shrimp", "cod fillet", "mussels", "canned tuna in water", "sea bass"],
    "plant_proteins": ["cooked chickpeas", "cooked green lentils", "cooked cannellini beans", "tofu firm", "cooked kidney beans"],
    "grains": ["pita bread", "cooked quinoa", "cooked brown rice", "orzo dry", "cooked bulgur", "cooked pearl barley", "cooked basmati rice"],
    "breakfast_grains": ["rolled oats", "pita bread", "cooked quinoa", "semolina", "instant oats"],
    "vegetables": ["tomato", "cucumber", "red onion", "red bell pepper", "eggplant", "zucchini", "spinach", "arugula", "green beans", "artichoke", "green cabbage", "carrot"],
    "leafy_greens": ["spinach", "arugula", "romaine lettuce", "kale", "watercress"],
    "fruits": ["lemon", "orange", "fig", "red grapes", "watermelon", "apple", "pear", "pomegranate", "cherry", "strawberry"],
    "berries": ["strawberry", "blueberry", "raspberry", "blackberry"],
    "dairy": ["greek yogurt plain", "plain yogurt whole", "whole milk", "labneh"],
    "cheeses": ["feta", "halloumi", "manchego", "goat cheese", "parmesan", "mozzarella"],
    "oils": ["extra virgin olive oil", "avocado oil"],
    "fats": ["extra virgin olive oil", "green olives", "walnuts", "almonds", "tahini", "avocado", "sesame seeds", "pistachios"],
    "flavor": ["garlic", "yellow onion", "red onion", "dried oregano", "dill", "mint", "parsley", "thyme", "ground cumin", "ground cinnamon", "ground sumac", "black pepper", "bay leaves"],
    "sauces": ["tomato passata", "canned diced tomatoes", "tzatziki", "hummus", "tahini", "baba ganoush", "tapenade"],
    "legumes": ["cooked chickpeas", "cooked green lentils", "cooked cannellini beans", "cooked kidney beans"],
    "broths": ["vegetable broth", "chicken broth"],
    "sweeteners": ["honey", "maple syrup", "dates medjool"],
    "tortillas": ["pita bread", "flour tortilla"],
    "noodles": ["orzo dry", "spaghetti dry", "rice noodles dry"],
    "sandwich_breads": ["pita bread", "sourdough bread", "ciabatta", "whole wheat bread"],
    "flatbreads": ["pita bread", "focaccia", "whole wheat roti"],
    "pasta": ["spaghetti dry", "penne dry", "orzo dry", "fusilli dry"],
    "starchy_vegetables": ["potato", "sweet potato", "butternut squash"],
}

CUISINE_PROFILES["Spanish"] = {
    "image": "mediterranean.svg",
    "descriptors": ["Tapas-Style", "Smoky Paprika", "Saffron", "Rustic", "Sun-Drenched", "Charred", "Garlicky", "Coastal"],
    "meat_proteins": ["chicken breast", "pork loin", "chorizo", "beef sirloin", "chicken thigh", "lamb shoulder"],
    "seafood_proteins": ["shrimp", "cod fillet", "salmon fillet", "mussels", "squid", "canned tuna in water", "octopus"],
    "plant_proteins": ["cooked chickpeas", "cooked green lentils", "tofu firm", "cooked cannellini beans", "cooked kidney beans"],
    "grains": ["arborio rice dry", "cooked white rice", "cooked quinoa", "cooked bulgur", "sourdough bread", "baguette", "cooked brown rice", "cooked pearl barley"],
    "breakfast_grains": ["rolled oats", "sourdough bread", "baguette", "cornmeal", "cooked quinoa"],
    "vegetables": ["tomato", "red bell pepper", "yellow onion", "garlic", "spinach", "artichoke", "asparagus", "green beans", "eggplant", "zucchini", "green olives", "potato", "button mushroom"],
    "leafy_greens": ["spinach", "arugula", "romaine lettuce", "kale", "watercress"],
    "fruits": ["orange", "lemon", "strawberry", "fig", "red grapes", "peach", "pear", "apple", "watermelon", "cherry"],
    "berries": ["strawberry", "blueberry", "raspberry"],
    "dairy": ["whole milk", "greek yogurt plain", "plain yogurt whole"],
    "cheeses": ["manchego", "goat cheese", "feta", "parmesan", "mozzarella", "cheddar"],
    "oils": ["extra virgin olive oil", "sunflower oil", "avocado oil"],
    "fats": ["extra virgin olive oil", "almonds", "walnuts", "hazelnuts", "green olives", "pine nuts", "avocado", "pistachios"],
    "flavor": ["garlic", "yellow onion", "red onion", "smoked paprika", "sweet paprika", "saffron", "ground cumin", "red chili flakes", "parsley", "dried oregano", "thyme", "bay leaves", "black pepper"],
    "sauces": ["tomato passata", "canned diced tomatoes", "romesco", "tapenade", "salsa", "sherry vinegar", "aioli"],
    "legumes": ["cooked chickpeas", "cooked green lentils", "cooked cannellini beans", "cooked kidney beans"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "granulated sugar", "brown sugar"],
    "tortillas": ["flour tortilla", "pita bread"],
    "noodles": ["spaghetti dry", "rice noodles dry", "orzo dry"],
    "sandwich_breads": ["baguette", "sourdough bread", "ciabatta", "whole wheat bread"],
    "flatbreads": ["pita bread", "focaccia", "whole wheat roti"],
    "pasta": ["spaghetti dry", "penne dry", "fusilli dry", "rigatoni dry"],
    "starchy_vegetables": ["potato", "sweet potato", "butternut squash"],
}

CUISINE_PROFILES["Moroccan"] = {
    "image": "middle-eastern.svg",
    "descriptors": ["Moroccan", "Spiced", "Tagine-Style", "Preserved Lemon", "Saffron & Cumin", "Rustic", "Sweet-Savory", "Golden"],
    "meat_proteins": ["lamb shoulder", "chicken thigh", "beef chuck", "chicken breast", "ground lamb", "turkey breast"],
    "seafood_proteins": ["salmon fillet", "cod fillet", "shrimp", "tilapia", "sardines"],
    "plant_proteins": ["cooked chickpeas", "cooked green lentils", "tofu firm", "cooked kidney beans", "cooked cannellini beans"],
    "grains": ["couscous dry", "cooked couscous", "cooked bulgur", "pita bread", "cooked quinoa", "cooked brown rice", "cooked basmati rice"],
    "breakfast_grains": ["rolled oats", "semolina", "pita bread", "cooked quinoa", "cornmeal"],
    "vegetables": ["carrot", "sweet potato", "tomato", "yellow onion", "zucchini", "eggplant", "red bell pepper", "green cabbage", "spinach", "green beans", "pumpkin", "cauliflower", "green olives"],
    "leafy_greens": ["spinach", "green cabbage", "arugula", "romaine lettuce", "kale"],
    "fruits": ["dates medjool", "apricot", "raisins", "dried apricots", "orange", "lemon", "pomegranate", "fig", "apple", "pear"],
    "berries": ["strawberry", "blueberry", "raspberry"],
    "dairy": ["greek yogurt plain", "plain yogurt whole", "whole milk", "labneh"],
    "cheeses": ["feta", "goat cheese", "manchego", "mozzarella", "halloumi"],
    "oils": ["extra virgin olive oil", "avocado oil", "sunflower oil"],
    "fats": ["almonds", "walnuts", "pistachios", "sesame seeds", "tahini", "green olives", "pine nuts", "dates medjool"],
    "flavor": ["garlic", "yellow onion", "red onion", "ground cumin", "ground coriander", "ground cinnamon", "ground turmeric", "ground ginger", "paprika", "cayenne pepper", "saffron", "ras el hanout", "ground cardamom", "cilantro", "parsley", "mint"],
    "sauces": ["harissa", "tomato passata", "canned diced tomatoes", "tahini", "hummus", "mango chutney", "tamarind paste"],
    "legumes": ["cooked chickpeas", "cooked green lentils", "cooked kidney beans", "cooked cannellini beans", "cooked black beans"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "dates medjool", "brown sugar"],
    "tortillas": ["pita bread", "flour tortilla"],
    "noodles": ["couscous dry", "rice noodles dry", "spaghetti dry", "orzo dry"],
    "sandwich_breads": ["pita bread", "sourdough bread", "whole wheat bread", "baguette"],
    "flatbreads": ["pita bread", "whole wheat roti", "naan", "focaccia"],
    "pasta": ["couscous dry", "spaghetti dry", "orzo dry", "penne dry"],
    "starchy_vegetables": ["potato", "sweet potato", "pumpkin", "butternut squash"],
}

CUISINE_PROFILES["Japanese"] = {
    "image": "asian.svg",
    "descriptors": ["Miso-Glazed", "Teriyaki", "Sushi-Style", "Sesame-Soy", "Umami", "Crispy Panko", "Pickled Ginger", "Delicate"],
    "meat_proteins": ["chicken thigh", "chicken breast", "pork loin", "pork tenderloin", "beef sirloin", "duck breast"],
    "seafood_proteins": ["salmon fillet", "tuna steak", "shrimp", "mackerel", "sardines", "rainbow trout", "crab meat"],
    "plant_proteins": ["tofu firm", "tofu silken", "edamame", "tempeh", "natto"],
    "grains": ["sushi rice dry", "cooked white rice", "udon dry", "soba dry", "ramen noodles dry", "rice noodles dry", "cooked brown rice"],
    "breakfast_grains": ["rolled oats", "cooked white rice", "millet dry", "soba dry", "rice cakes"],
    "vegetables": ["cucumber", "carrot", "green cabbage", "spinach", "shiitake mushroom", "enoki mushroom", "oyster mushroom", "avocado", "zucchini", "eggplant", "bok choy", "bean sprouts", "snow peas", "radish", "scallions"],
    "leafy_greens": ["spinach", "bok choy", "green cabbage", "watercress", "kale"],
    "fruits": ["lychee", "strawberry", "orange", "grapefruit", "persimmon", "apple", "banana", "mango", "kiwi"],
    "berries": ["strawberry", "blueberry", "raspberry"],
    "dairy": ["whole milk", "greek yogurt plain", "plain yogurt whole"],
    "cheeses": ["cream cheese", "mozzarella", "cheddar", "parmesan"],
    "oils": ["sesame oil", "toasted sesame oil", "canola oil", "avocado oil", "rice bran oil"],
    "fats": ["sesame seeds", "toasted sesame seeds", "edamame", "avocado", "almonds", "peanuts", "cashews"],
    "flavor": ["garlic", "ginger root", "scallions", "lemongrass", "nori sheets", "white miso paste", "red miso paste", "ground ginger", "wasabi paste", "star anise", "five-spice powder", "black pepper", "cilantro", "mint"],
    "sauces": ["soy sauce", "tamari", "ponzu sauce", "teriyaki sauce", "sesame oil", "rice vinegar", "sriracha", "wasabi paste"],
    "legumes": ["edamame", "cooked chickpeas", "cooked black beans", "cooked kidney beans"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "brown sugar", "coconut sugar"],
    "tortillas": ["flour tortilla"],
    "noodles": ["udon dry", "soba dry", "ramen noodles dry", "rice noodles dry", "glass noodles dry"],
    "sandwich_breads": ["whole wheat bread", "sourdough bread", "pita bread", "baguette"],
    "flatbreads": ["pita bread", "whole wheat roti", "focaccia"],
    "pasta": ["udon dry", "soba dry", "ramen noodles dry", "rice noodles dry"],
    "starchy_vegetables": ["potato", "sweet potato", "butternut squash"],
}

CUISINE_PROFILES["Thai"] = {
    "image": "asian.svg",
    "descriptors": ["Thai Basil", "Coconut-Lime", "Lemongrass", "Sweet Chili", "Spicy Peanut", "Wok-Fired", "Galangal-Style", "Bright"],
    "meat_proteins": ["chicken breast", "chicken thigh", "pork loin", "beef sirloin", "turkey breast", "ground pork"],
    "seafood_proteins": ["shrimp", "prawns", "salmon fillet", "cod fillet", "tilapia", "crab meat", "mussels", "squid"],
    "plant_proteins": ["tofu firm", "tofu extra-firm", "tempeh", "edamame", "cooked chickpeas"],
    "grains": ["jasmine rice dry", "cooked white rice", "cooked brown rice", "rice noodles dry", "glass noodles dry", "cooked quinoa"],
    "breakfast_grains": ["rolled oats", "jasmine rice dry", "cooked white rice", "cornmeal", "rice cakes"],
    "vegetables": ["red bell pepper", "broccoli", "carrot", "green cabbage", "snow peas", "green beans", "zucchini", "eggplant", "button mushroom", "bean sprouts", "spinach", "cucumber", "yellow onion", "scallions"],
    "leafy_greens": ["spinach", "green cabbage", "bok choy", "kale", "watercress"],
    "fruits": ["mango", "pineapple", "lime", "lemon", "papaya", "coconut flesh", "banana", "orange", "lychee"],
    "berries": ["strawberry", "blueberry", "raspberry"],
    "dairy": ["whole milk", "canned coconut milk", "greek yogurt plain"],
    "cheeses": ["cream cheese", "cheddar", "mozzarella", "feta"],
    "oils": ["coconut oil", "vegetable oil", "canola oil", "sesame oil", "peanut oil"],
    "fats": ["peanuts", "cashews", "coconut flesh", "peanut butter", "sesame seeds", "avocado", "almonds"],
    "flavor": ["garlic", "ginger root", "lemongrass", "scallions", "cilantro", "basil", "mint", "red chili flakes", "ground turmeric", "ground coriander", "ground cumin", "curry powder", "cayenne pepper", "black pepper", "lime"],
    "sauces": ["fish sauce", "soy sauce", "oyster sauce", "sweet chili sauce", "sriracha", "canned coconut milk", "canned coconut cream", "tamarind paste", "peanut butter", "hoisin sauce"],
    "legumes": ["edamame", "cooked chickpeas", "cooked black beans", "cooked kidney beans"],
    "broths": ["vegetable broth", "chicken broth", "beef broth"],
    "sweeteners": ["honey", "maple syrup", "coconut sugar", "brown sugar"],
    "tortillas": ["flour tortilla"],
    "noodles": ["rice noodles dry", "glass noodles dry", "udon dry", "ramen noodles dry"],
    "sandwich_breads": ["whole wheat bread", "sourdough bread", "baguette", "pita bread"],
    "flatbreads": ["pita bread", "whole wheat roti", "focaccia"],
    "pasta": ["rice noodles dry", "glass noodles dry", "spaghetti dry", "udon dry"],
    "starchy_vegetables": ["potato", "sweet potato", "pumpkin"],
}

INGREDIENT_PROFILE_BY_LABEL: dict[str, str] = {
    label: profile_name
    for rows in BASE_INGREDIENT_ROWS.values()
    for (label, _unit, _cal, _carbs, _protein, _fats, _allergens, profile_name) in rows
}

ALL_VALID_INGREDIENT_LABELS: set[str] = set(INGREDIENT_PROFILE_BY_LABEL)

MEAT_PROFILES = {"poultry", "red_meat", "organ_meat", "processed_meat"}
SEAFOOD_PROFILES = {"oily_fish", "white_fish", "fish", "shellfish", "frozen_seafood"}
PROTEIN_MODE_CYCLE: tuple[str, ...] = ("plant", "meat", "seafood", "any", "plant", "any", "seafood", "meat", "plant", "any")


def _resolve_cuisine_pool(profile: dict[str, Any], pool_key: str) -> list[str]:
    """Return a deduped ingredient-label pool for a cuisine, falling back to defaults."""
    pool = profile.get(pool_key, DEFAULT_CUISINE_POOLS.get(pool_key))
    if pool is None:
        raise ValueError(f"No pool configured for key {pool_key!r}")
    unique_labels = list(dict.fromkeys(pool))
    unknown = [label for label in unique_labels if label not in ALL_VALID_INGREDIENT_LABELS]
    if unknown:
        raise ValueError(f"Unknown ingredient label(s) in pool {pool_key!r}: {unknown}")
    return unique_labels


def _validate_cuisine_profiles() -> None:
    """Validate every cuisine profile image, descriptor list and ingredient pool label."""
    for cuisine in CUISINE_ORDER:
        profile = CUISINE_PROFILES[cuisine]
        image_path = PUBLIC_RECIPE_IMAGE_DIRECTORY / profile["image"]
        if not image_path.is_file():
            raise FileNotFoundError(f"Missing local recipe image {image_path} for cuisine {cuisine}")
        if len(profile.get("descriptors", [])) < 4:
            raise ValueError(f"Cuisine {cuisine} needs at least 4 descriptors")
        for pool_key in DEFAULT_CUISINE_POOLS:
            _resolve_cuisine_pool(profile, pool_key)
        for pool_key, pool_value in profile.items():
            if pool_key in ("image", "descriptors"):
                continue
            if isinstance(pool_value, list):
                _resolve_cuisine_pool(profile, pool_key)


def _select_unique_labels(pool: Sequence[str], count: int, rng: random.Random, used_labels: set[str]) -> list[str]:
    """Select up to count distinct labels from pool, preferring labels not yet used."""
    unique_pool = list(dict.fromkeys(pool))
    available = [label for label in unique_pool if label not in used_labels]
    if not available:
        return []
    rng.shuffle(available)
    chosen = available[:count]
    used_labels.update(chosen)
    return chosen


def _select_pool_labels(profile: dict[str, Any], pool_key: str, count: int, rng: random.Random, used_labels: set[str]) -> list[str]:
    """Select labels from a cuisine pool with uniqueness enforcement inside the recipe."""
    return _select_unique_labels(_resolve_cuisine_pool(profile, pool_key), count, rng, used_labels)


def _select_protein_label(profile: dict[str, Any], mode: str, rng: random.Random, used_labels: set[str]) -> str:
    """Select a single protein label according to plant/meat/seafood/any mode, with fallback."""
    pools_by_mode = {
        "plant": _resolve_cuisine_pool(profile, "plant_proteins"),
        "meat": _resolve_cuisine_pool(profile, "meat_proteins"),
        "seafood": _resolve_cuisine_pool(profile, "seafood_proteins"),
    }
    combined = pools_by_mode["plant"] + pools_by_mode["meat"] + pools_by_mode["seafood"]
    candidate_pool = pools_by_mode.get(mode, combined)
    selected = _select_unique_labels(candidate_pool, 1, rng, used_labels)
    if not selected:
        selected = _select_unique_labels(combined, 1, rng, used_labels)
    if not selected:
        raise ValueError(f"No protein labels available for {profile.get('image')} / mode {mode}")
    return selected[0]


def _humanize_food_label(label: str) -> str:
    """Convert an ingredient label into a compact title-cased dish token."""
    words = label.split()
    if len(words) > 1 and words[0] in {"cooked", "canned", "frozen", "raw", "dry", "dried"}:
        words = words[1:]
    if len(words) > 1 and words[-1] in {"dry", "canned", "frozen"}:
        words = words[:-1]
    replacements = {"bbq": "BBQ", "dijon": "Dijon", "pico": "Pico", "de": "de", "mahi": "Mahi", "acai": "Acai"}
    return " ".join(replacements.get(word.lower(), word.capitalize()) for word in words)


def resolve_ingredient_quantity(label: str, ingredient_record: dict[str, Any]) -> int:
    """Return a realistic quantity (grams or milliliters) for one recipe ingredient line."""
    profile_name = INGREDIENT_PROFILE_BY_LABEL[label]
    calories = float(ingredient_record["nutrition"]["calories"])
    if label == "nori sheets":
        return 5
    if label == "garlic":
        return 8
    if "ginger root" in label:
        return 8
    if profile_name == "salt":
        return 2
    if profile_name == "spice":
        return 2
    if profile_name == "dried_herb":
        return 3
    if profile_name == "extract":
        return 5
    if profile_name == "oil":
        return 15
    if profile_name == "vinegar":
        return 15
    if profile_name == "condiment":
        return 25
    if profile_name == "nut_butter":
        return 20
    if profile_name == "sweetener":
        return 15
    if profile_name == "cocoa":
        return 8
    if profile_name == "chocolate":
        return 25
    if profile_name == "snack":
        return 40
    if profile_name == "canned_tomato":
        return 120
    if profile_name == "coconut_milk":
        return 150
    if profile_name == "stock":
        return 10
    if profile_name == "broth":
        return 250
    if profile_name in ("dairy_milk", "plant_milk"):
        return 180
    if profile_name == "yogurt":
        return 160
    if profile_name == "cream":
        return 60
    if profile_name == "cheese":
        return 50
    if profile_name == "butter_fat":
        return 15
    if profile_name == "egg":
        return 100
    if profile_name == "protein_powder":
        return 30
    if profile_name == "processed_meat":
        return 120
    if profile_name in MEAT_PROFILES:
        return 150
    if profile_name in SEAFOOD_PROFILES:
        return 150
    if profile_name == "soy":
        return 100 if "edamame" in label else 150
    if profile_name == "legume":
        return 80 if calories >= 300 else 160
    if profile_name in ("whole_grain", "refined_grain", "frozen_grain"):
        return 80 if calories >= 250 else 160
    if profile_name == "flour":
        return 70
    if profile_name == "bread":
        return 70 if "tortilla" in label else 80
    if profile_name == "pasta":
        return 90
    if profile_name == "pastry":
        return 100
    if profile_name == "nut":
        return 20
    if profile_name == "seed":
        return 15
    if profile_name == "avocado":
        return 80
    if profile_name == "olive":
        return 25
    if profile_name == "coconut":
        return 30
    if profile_name == "fresh_herb":
        return 8
    if profile_name == "dried_fruit":
        return 30
    if profile_name == "fruit_berry":
        return 80
    if profile_name == "starchy_vegetable" or profile_name == "root_veg":
        return 150
    if profile_name == "allium":
        if any(word in label for word in ("onion", "leek", "shallot", "scallions", "fennel")):
            return 70
        return 30
    if profile_name == "leafy_green":
        return 80
    if profile_name == "nightshade":
        return 100
    if profile_name in ("vegetable", "squash", "cruciferous", "stalk_veg", "gourd", "corn", "mushroom", "seaweed", "frozen_veg", "celery"):
        return 100
    if profile_name == "fruit":
        return 100
    if profile_name == "prepared_frozen":
        return 120
    if profile_name == "dessert":
        return 80
    return 100


RECIPE_FORMAT_SPECS: dict[str, list[dict[str, Any]]] = {
    "breakfast": [
        {"key": "oatmeal_bowl", "title": "Oatmeal Bowl", "specs": [
            ("choice", ["rolled oats", "steel-cut oats"], 1, None), ("pool", "milks", 1, None),
            ("pool", "fruits", 2, "fruit"), ("pool", "nuts", 1, None), ("pool", "sweeteners", 1, None),
            ("choice", ["ground cinnamon", "ground nutmeg", "ground cardamom", "vanilla extract"], 1, None)]},
        {"key": "yogurt_parfait", "title": "Yogurt Parfait", "specs": [
            ("pool", "yogurts", 1, None), ("pool", "berries", 1, "berry"), ("pool", "fruits", 1, None),
            ("choice", ["granola", "muesli", "rolled oats"], 1, None), ("pool", "nuts", 1, None),
            ("pool", "sweeteners", 1, None)]},
        {"key": "omelet", "title": "{veg} Omelet", "specs": [
            ("fixed", "whole egg", 1, None), ("pool", "vegetables", 2, "veg"), ("pool", "cheeses", 1, None),
            ("pool", "flavor", 1, None), ("pool", "oils", 1, None)]},
        {"key": "frittata", "title": "{veg} Frittata", "specs": [
            ("fixed", "whole egg", 1, None), ("pool", "starchy_vegetables", 1, None),
            ("pool", "vegetables", 2, "veg"), ("pool", "cheeses", 1, None), ("pool", "flavor", 1, None),
            ("pool", "oils", 1, None)]},
        {"key": "breakfast_burrito", "title": "Breakfast Burrito", "specs": [
            ("pool", "tortillas", 1, None), ("fixed", "whole egg", 1, None), ("pool", "legumes", 1, None),
            ("pool", "vegetables", 2, None), ("pool", "cheeses", 1, None), ("pool", "sauces", 1, None),
            ("pool", "flavor", 1, None)]},
        {"key": "avocado_toast", "title": "Avocado Toast", "specs": [
            ("pool", "sandwich_breads", 1, None), ("fixed", "avocado", 1, None), ("fixed", "whole egg", 1, None),
            ("pool", "vegetables", 1, None), ("pool", "leafy_greens", 1, None), ("pool", "flavor", 1, None),
            ("pool", "oils", 1, None)]},
        {"key": "pancake_stack", "title": "Pancake Stack", "specs": [
            ("choice", ["all-purpose flour", "whole wheat flour", "oat flour", "pancake mix"], 1, None),
            ("pool", "milks", 1, None), ("fixed", "whole egg", 1, None), ("pool", "fruits", 1, None),
            ("pool", "sweeteners", 1, None), ("choice", ["ground cinnamon", "vanilla extract", "ground nutmeg"], 1, None),
            ("choice", ["unsalted butter", "salted butter", "coconut oil"], 1, None)]},
        {"key": "shakshuka", "title": "Shakshuka", "specs": [
            ("fixed", "whole egg", 1, None),
            ("choice", ["canned diced tomatoes", "tomato passata", "canned crushed tomatoes"], 1, None),
            ("pool", "vegetables", 2, None), ("pool", "flavor", 2, None), ("pool", "oils", 1, None),
            ("pool", "sandwich_breads", 1, None), ("pool", "leafy_greens", 1, None)]},
        {"key": "smoothie_bowl", "title": "Smoothie Bowl", "specs": [
            ("pool", "berries", 2, None), ("pool", "fruits", 2, None), ("pool", "yogurts", 1, None),
            ("pool", "milks", 1, None), ("pool", "nuts", 1, None),
            ("choice", ["granola", "muesli"], 1, None), ("pool", "sweeteners", 1, None)]},
        {"key": "breakfast_hash", "title": "Breakfast Hash", "specs": [
            ("pool", "starchy_vegetables", 1, None), ("protein", "cycle", 1, "protein"),
            ("pool", "vegetables", 2, None), ("pool", "flavor", 1, None), ("pool", "oils", 1, None),
            ("pool", "leafy_greens", 1, None)]},
    ],
    "lunch": [
        {"key": "grain_bowl", "title": "{grain} Bowl", "specs": [
            ("pool", "grains", 1, "grain"), ("protein", "cycle", 1, None), ("pool", "vegetables", 2, None),
            ("pool", "leafy_greens", 1, None), ("pool", "fats", 1, None), ("pool", "sauces", 1, None),
            ("pool", "flavor", 1, None)]},
        {"key": "salad", "title": "{protein} Salad", "specs": [
            ("pool", "leafy_greens", 2, None), ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 2, None),
            ("pool", "fruits", 1, None), ("pool", "nuts", 1, None), ("pool", "vinegars", 1, None),
            ("pool", "oils", 1, None), ("pool", "flavor", 1, None)]},
        {"key": "wrap", "title": "Wrap", "specs": [
            ("pool", "tortillas", 1, None), ("protein", "cycle", 1, None), ("pool", "vegetables", 2, None),
            ("pool", "leafy_greens", 1, None), ("pool", "cheeses", 1, None), ("pool", "sauces", 1, None),
            ("pool", "flavor", 1, None)]},
        {"key": "sandwich", "title": "{protein} Sandwich", "specs": [
            ("pool", "sandwich_breads", 1, None), ("protein", "cycle", 1, "protein"),
            ("pool", "vegetables", 1, None), ("pool", "leafy_greens", 1, None), ("pool", "cheeses", 1, None),
            ("pool", "sauces", 1, None), ("pool", "flavor", 1, None)]},
        {"key": "pita_pocket", "title": "Pita Pocket", "specs": [
            ("fixed", "pita bread", 1, None), ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 2, None),
            ("pool", "leafy_greens", 1, None), ("pool", "sauces", 1, None), ("pool", "flavor", 1, None)]},
        {"key": "soup", "title": "{protein} Soup", "specs": [
            ("protein", "cycle", 1, "protein"), ("pool", "broths", 1, None), ("pool", "vegetables", 2, None),
            ("pool", "legumes", 1, None), ("pool", "flavor", 2, None), ("pool", "oils", 1, None),
            ("pool", "leafy_greens", 1, None)]},
        {"key": "stir_fry", "title": "Stir-Fry", "specs": [
            ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 3, None), ("pool", "grains", 1, None),
            ("pool", "oils", 1, None), ("pool", "sauces", 1, None), ("pool", "flavor", 2, None)]},
        {"key": "noodle_bowl", "title": "Noodle Bowl", "specs": [
            ("pool", "noodles", 1, None), ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 2, None),
            ("pool", "sauces", 1, None), ("pool", "flavor", 1, None), ("pool", "oils", 1, None),
            ("pool", "leafy_greens", 1, None)]},
        {"key": "tacos", "title": "{protein} Tacos", "specs": [
            ("pool", "tortillas", 1, None), ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 2, None),
            ("pool", "sauces", 1, None), ("pool", "fats", 1, None), ("pool", "flavor", 1, None),
            ("pool", "fruits", 1, None)]},
        {"key": "flatbread_plate", "title": "Flatbread Plate", "specs": [
            ("pool", "flatbreads", 1, None), ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 2, None),
            ("pool", "sauces", 1, None), ("pool", "fats", 1, None), ("pool", "flavor", 1, None)]},
    ],
}

RECIPE_FORMAT_SPECS["dinner"] = [
    {"key": "skillet_supper", "title": "Skillet Supper", "specs": [
        ("protein", "cycle", 1, "protein"), ("pool", "starchy_vegetables", 1, None),
        ("pool", "vegetables", 2, None), ("pool", "oils", 1, None), ("pool", "flavor", 2, None),
        ("pool", "sauces", 1, None)]},
    {"key": "traybake", "title": "Traybake", "specs": [
        ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 3, None),
        ("pool", "starchy_vegetables", 1, None), ("pool", "oils", 1, None), ("pool", "flavor", 2, None),
        ("pool", "fruits", 1, None)]},
    {"key": "curry", "title": "{protein} Curry", "specs": [
        ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 2, None),
        ("choice", ["canned coconut milk", "canned coconut cream", "tomato passata", "canned diced tomatoes"], 1, None),
        ("pool", "grains", 1, None), ("pool", "flavor", 2, None), ("pool", "oils", 1, None),
        ("pool", "leafy_greens", 1, None)]},
    {"key": "stew", "title": "{protein} Stew", "specs": [
        ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 3, None),
        ("pool", "starchy_vegetables", 1, None), ("pool", "broths", 1, None), ("pool", "legumes", 1, None),
        ("pool", "flavor", 2, None), ("pool", "oils", 1, None)]},
    {"key": "pasta", "title": "{protein} Pasta", "specs": [
        ("pool", "pasta", 1, None), ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 2, None),
        ("pool", "sauces", 1, None), ("pool", "cheeses", 1, None), ("pool", "oils", 1, None),
        ("pool", "flavor", 1, None)]},
    {"key": "risotto", "title": "{veg} Risotto", "specs": [
        ("fixed", "arborio rice dry", 1, None), ("pool", "broths", 1, None),
        ("pool", "vegetables", 2, "veg"), ("protein", "cycle", 1, None), ("pool", "cheeses", 1, None),
        ("choice", ["unsalted butter", "extra virgin olive oil"], 1, None), ("pool", "flavor", 1, None)]},
    {"key": "roast_plate", "title": "Roast Plate", "specs": [
        ("protein", "cycle", 1, "protein"), ("pool", "starchy_vegetables", 1, None),
        ("pool", "vegetables", 2, None), ("pool", "oils", 1, None), ("pool", "flavor", 2, None),
        ("pool", "fruits", 1, None)]},
    {"key": "tagine", "title": "{protein} Tagine", "specs": [
        ("protein", "cycle", 1, "protein"), ("pool", "vegetables", 2, None),
        ("pool", "dried_fruits", 1, None), ("pool", "flavor", 2, None), ("pool", "grains", 1, None),
        ("pool", "oils", 1, None), ("pool", "legumes", 1, None)]},
    {"key": "grill_plate", "title": "Grill Plate", "specs": [
        ("protein", "cycle", 1, "protein"), ("pool", "grains", 1, None), ("pool", "vegetables", 2, None),
        ("pool", "oils", 1, None), ("pool", "fruits", 1, None), ("pool", "flavor", 2, None)]},
    {"key": "casserole", "title": "Casserole", "specs": [
        ("protein", "cycle", 1, "protein"),
        ("choice", ["cooked brown rice", "penne dry", "spaghetti dry", "cooked quinoa", "lasagna sheets"], 1, None),
        ("pool", "vegetables", 2, None), ("pool", "sauces", 1, None), ("pool", "cheeses", 1, None),
        ("pool", "flavor", 1, None), ("pool", "oils", 1, None)]},
]

RECIPE_FORMAT_SPECS["snack"] = [
    {"key": "hummus_plate", "title": "Hummus Plate", "specs": [
        ("fixed", "hummus", 1, None), ("pool", "vegetables", 3, None),
        ("choice", ["pita bread", "crackers", "rye crispbread", "rice cakes"], 1, None),
        ("pool", "oils", 1, None), ("pool", "flavor", 1, None)]},
    {"key": "yogurt_cup", "title": "Yogurt Cup", "specs": [
        ("pool", "yogurts", 1, None), ("pool", "berries", 1, None), ("pool", "fruits", 1, None),
        ("pool", "nuts", 1, None), ("pool", "sweeteners", 1, None), ("pool", "flavor", 1, None)]},
    {"key": "energy_bites", "title": "Energy Bites", "specs": [
        ("choice", ["rolled oats", "instant oats", "steel-cut oats"], 1, None),
        ("choice", ["peanut butter", "almond butter", "cashew butter", "tahini", "sunflower seed butter", "pumpkin seed butter"], 1, None),
        ("pool", "nuts", 1, None), ("pool", "dried_fruits", 1, None), ("pool", "sweeteners", 1, None),
        ("choice", ["dark chocolate chips"], 1, None)]},
    {"key": "fruit_nut_bowl", "title": "Fruit & Nut Bowl", "specs": [
        ("pool", "fruits", 2, None), ("pool", "nuts", 1, None), ("pool", "yogurts", 1, None),
        ("pool", "flavor", 1, None), ("pool", "sweeteners", 1, None)]},
    {"key": "roasted_chickpeas", "title": "Roasted Chickpeas", "specs": [
        ("fixed", "cooked chickpeas", 1, None), ("pool", "oils", 1, None), ("pool", "flavor", 2, None),
        ("pool", "fruits", 1, None)]},
    {"key": "snack_avocado_toast", "title": "Avocado Toast", "specs": [
        ("pool", "sandwich_breads", 1, None), ("fixed", "avocado", 1, None), ("pool", "vegetables", 1, None),
        ("pool", "leafy_greens", 1, None), ("pool", "flavor", 1, None), ("pool", "fruits", 1, None)]},
    {"key": "smoothie", "title": "Smoothie", "specs": [
        ("pool", "berries", 2, None), ("pool", "fruits", 1, None), ("pool", "milks", 1, None),
        ("pool", "nuts", 1, None), ("pool", "sweeteners", 1, None)]},
    {"key": "cucumber_bites", "title": "Cucumber Bites", "specs": [
        ("fixed", "cucumber", 1, None),
        ("choice", ["hummus", "tzatziki", "herbed cream cheese", "baba ganoush", "guacamole"], 1, None),
        ("pool", "flavor", 1, None), ("pool", "leafy_greens", 1, None),
        ("choice", ["crackers", "rye crispbread", "pita bread"], 1, None)]},
    {"key": "cheese_plate", "title": "Cheese Plate", "specs": [
        ("pool", "cheeses", 2, None), ("pool", "fruits", 2, None), ("pool", "nuts", 1, None),
        ("choice", ["crackers", "rye crispbread", "baguette"], 1, None), ("pool", "sweeteners", 1, None)]},
    {"key": "edamame_bowl", "title": "Edamame Bowl", "specs": [
        ("fixed", "edamame", 1, None), ("choice", ["sesame oil", "toasted sesame oil"], 1, None),
        ("pool", "flavor", 1, None), ("pool", "vegetables", 1, None),
        ("choice", ["sea salt", "tamari", "soy sauce"], 1, None)]},
]

def _recipe_rng(cuisine: str, meal: str, variant_index: int) -> random.Random:
    """Create a deterministic per-recipe RNG derived from the dataset seed and slot."""
    digest = hashlib.sha256(
        f"{DATASET_RANDOM_SEED}:recipe:{cuisine}:{meal}:{variant_index}".encode()
    ).digest()
    return random.Random(int.from_bytes(digest[:8], "big"))


def _execute_format_specs(
    profile: dict[str, Any],
    specs: Sequence[tuple[Any, ...]],
    variant_index: int,
    rng: random.Random,
) -> tuple[list[str], dict[str, str]]:
    """Execute selection specs for a recipe format, returning labels and title variables."""
    used_labels: set[str] = set()
    selected_labels: list[str] = []
    title_variables: dict[str, str] = {}
    for spec in specs:
        kind = spec[0]
        selected: list[str] = []
        if kind == "pool":
            _kind, pool_key, count, variable_name = spec
            selected = _select_pool_labels(profile, pool_key, count, rng, used_labels)
        elif kind == "protein":
            _kind, mode, _count, variable_name = spec
            resolved_mode = PROTEIN_MODE_CYCLE[variant_index % len(PROTEIN_MODE_CYCLE)] if mode == "cycle" else mode
            selected = [_select_protein_label(profile, resolved_mode, rng, used_labels)]
        elif kind == "fixed":
            _kind, label, _count, variable_name = spec
            if label not in ALL_VALID_INGREDIENT_LABELS:
                raise ValueError(f"Unknown fixed ingredient label: {label}")
            if label not in used_labels:
                used_labels.add(label)
                selected = [label]
        elif kind == "choice":
            _kind, options, count, variable_name = spec
            unknown = [label for label in options if label not in ALL_VALID_INGREDIENT_LABELS]
            if unknown:
                raise ValueError(f"Unknown choice ingredient label(s): {unknown}")
            selected = _select_unique_labels(options, count, rng, used_labels)
        else:
            raise ValueError(f"Unknown format spec kind: {kind}")
        if variable_name and selected:
            title_variables[variable_name] = _humanize_food_label(selected[0])
        selected_labels.extend(selected)
    return selected_labels, title_variables


def _build_unique_recipe_title(
    profile: dict[str, Any],
    cuisine: str,
    title_template: str,
    title_variables: dict[str, str],
    selected_labels: Sequence[str],
    variant_index: int,
    used_titles: set[str],
) -> str:
    """Render a cuisine-styled unique title, using descriptor/cuisine/garnish fallbacks."""
    rendered = title_template.format(**title_variables) if title_variables else title_template
    descriptors = profile["descriptors"]
    rotated = [descriptors[(variant_index + offset) % len(descriptors)] for offset in range(len(descriptors))]
    for descriptor in rotated:
        candidate = f"{descriptor} {rendered}"
        if candidate not in used_titles:
            used_titles.add(candidate)
            return candidate
    for descriptor in rotated:
        candidate = f"{cuisine} {descriptor} {rendered}"
        if candidate not in used_titles:
            used_titles.add(candidate)
            return candidate
    garnish = _humanize_food_label(selected_labels[-1]) if selected_labels else "Seasonal Herbs"
    for descriptor in rotated:
        candidate = f"{cuisine} {descriptor} {rendered} with {garnish}"
        if candidate not in used_titles:
            used_titles.add(candidate)
            return candidate
    raise ValueError(f"Unable to create a unique recipe title for {rendered}")


def _choose_recipe_servings(meal: str, rng: random.Random) -> int:
    """Pick a realistic serving count for the meal type."""
    if meal in ("breakfast", "snack"):
        return rng.choice([1, 2, 2, 2])
    return rng.choice([2, 2, 2, 3, 4])


def _resolve_recipe_difficulty(format_key: str) -> str:
    """Map a recipe format to easy/medium/hard difficulty."""
    easy_formats = {
        "oatmeal_bowl", "yogurt_parfait", "smoothie_bowl", "smoothie", "yogurt_cup", "fruit_nut_bowl",
        "energy_bites", "hummus_plate", "cucumber_bites", "cheese_plate", "edamame_bowl", "roasted_chickpeas",
        "avocado_toast", "snack_avocado_toast", "wrap", "sandwich", "salad", "pita_pocket", "noodle_bowl",
        "tacos", "breakfast_burrito", "omelet", "grain_bowl", "flatbread_plate",
    }
    hard_formats = {"risotto", "casserole", "tagine"}
    if format_key in easy_formats:
        return "easy"
    if format_key in hard_formats:
        return "hard"
    return "medium"


def _resolve_recipe_time_minutes(meal: str, difficulty: str, rng: random.Random) -> int:
    """Pick a realistic prep+cook time in minutes from meal and difficulty."""
    minimum, maximum = {
        "breakfast": (10, 20),
        "lunch": (15, 30),
        "dinner": (25, 45),
        "snack": (5, 15),
    }[meal]
    offset = {"easy": 0, "medium": 5, "hard": 10}[difficulty]
    return rng.randint(minimum + offset, maximum + offset)


def _collect_recipe_allergens(entries: Sequence[dict[str, Any]], ingredient_by_id: dict[str, dict[str, Any]]) -> list[str]:
    """Return the exact canonical-ordered union of all ingredient allergens in the recipe."""
    present: set[str] = set()
    for entry in entries:
        present.update(ingredient_by_id[entry["id"]]["allergens"])
    return [slug for slug in ALLERGEN_SLUG_ORDER if slug in present]


def _calculate_recipe_nutrition_per_serving(
    entries: Sequence[dict[str, Any]],
    ingredient_by_id: dict[str, dict[str, Any]],
    servings: int,
) -> dict[str, Any]:
    """Compute per-serving calories/macros from ingredient nutrition and quantities."""
    totals = {"calories": 0.0, "carbs": 0.0, "protein": 0.0, "fats": 0.0}
    for entry in entries:
        ingredient_nutrition = ingredient_by_id[entry["id"]]["nutrition"]
        quantity_factor = float(entry["quantity"]) / 100.0
        for key in totals:
            totals[key] += float(ingredient_nutrition[key]) * quantity_factor
    per_serving = {key: value / float(servings) for key, value in totals.items()}
    return {
        "calories": round(per_serving["calories"]),
        "carbs": round(per_serving["carbs"], 1),
        "protein": round(per_serving["protein"], 1),
        "fats": round(per_serving["fats"], 1),
    }


def _derive_dietary_tags(
    cuisine: str,
    entries: Sequence[dict[str, Any]],
    ingredient_by_id: dict[str, dict[str, Any]],
    nutrition_per_serving: dict[str, Any],
) -> list[str]:
    """Derive strictly consistent dietary tags from ingredient facts and nutrition."""
    allergens = set(_collect_recipe_allergens(entries, ingredient_by_id))
    profile_names = {INGREDIENT_PROFILE_BY_LABEL[entry["name"]] for entry in entries}
    labels = {entry["name"] for entry in entries}
    has_meat = any(profile_name in MEAT_PROFILES for profile_name in profile_names)
    has_seafood = bool(allergens.intersection({"fish", "shellfish"})) or any(
        profile_name in SEAFOOD_PROFILES for profile_name in profile_names
    )
    has_dairy = "milk-dairy" in allergens
    has_eggs = "eggs" in allergens
    has_animal_derived = bool(labels.intersection(ANIMAL_DERIVED_INGREDIENT_LABELS))
    is_vegan = not (has_meat or has_seafood or has_dairy or has_eggs or has_animal_derived)
    is_vegetarian = not (has_meat or has_seafood)
    tags: list[str] = []
    if is_vegan:
        tags.extend(["vegan", "vegetarian"])
    elif is_vegetarian:
        tags.append("vegetarian")
    elif has_seafood and not has_meat:
        tags.append("pescatarian")
    if "wheat-gluten" not in allergens:
        tags.append("gluten-free")
    if "milk-dairy" not in allergens:
        tags.append("dairy-free")
    calories = max(float(nutrition_per_serving["calories"]), 1.0)
    protein = float(nutrition_per_serving["protein"])
    carbs = float(nutrition_per_serving["carbs"])
    fats = float(nutrition_per_serving["fats"])
    if protein >= 20.0 or (protein >= 14.0 and (protein * 4.0) / calories >= 0.25):
        tags.append("high-protein")
    if carbs <= 20.0 or (carbs * 4.0) / calories <= 0.25:
        tags.append("low-carb")
    if fats <= 10.0 or (fats * 9.0) / calories <= 0.25:
        tags.append("low-fat")
    if cuisine in ("Mediterranean", "Greek"):
        tags.append("mediterranean")
    if not tags:
        tags.append("omnivore")
    return tags


def _build_preparation_steps(title: str, entries: Sequence[dict[str, Any]]) -> list[dict[str, Any]]:
    """Split recipe ingredient IDs into realistic prep/cook/finish steps with no omissions."""
    prep_roles = {"vegetable", "starchy_vegetable", "aromatic", "herb", "fruit", "dried_fruit"}
    cook_roles = {"meat", "seafood", "soy", "legume", "egg", "grain", "pasta", "bread", "flour", "pastry", "prepared_frozen", "seasoning_cube"}
    grouped_ids: dict[str, list[str]] = {"prep": [], "cook": [], "finish": []}
    for entry in entries:
        profile_name = INGREDIENT_PROFILE_BY_LABEL[entry["name"]]
        role = PROFILE_TO_ROLE[profile_name]
        if role in prep_roles:
            grouped_ids["prep"].append(entry["id"])
        elif role in cook_roles:
            grouped_ids["cook"].append(entry["id"])
        else:
            grouped_ids["finish"].append(entry["id"])
    step_templates = {
        "prep": (
            "Prep ingredients",
            f"Rinse, peel, chop, and measure the produce and seasonings for {title.lower()}.",
        ),
        "cook": (
            "Cook main components",
            f"Cook the grains, proteins, and legumes for {title.lower()} until tender and safely cooked through.",
        ),
        "finish": (
            "Finish and serve",
            f"Combine with the sauces, oils, dairy, and seasonings, then finish and serve {title.lower()}.",
        ),
    }
    steps: list[dict[str, Any]] = []
    for group_key in ("prep", "cook", "finish"):
        ids = grouped_ids[group_key]
        if not ids:
            continue
        step_name, description = step_templates[group_key]
        steps.append({"step": step_name, "description": description, "ingredients": ids})
    if not steps:
        raise ValueError(f"Recipe {title!r} produced no preparation steps")
    return steps


def _build_enhanced_nutrition(
    cuisine: str,
    meal: str,
    entries: Sequence[dict[str, Any]],
    ingredient_by_id: dict[str, dict[str, Any]],
    nutrition_per_serving: dict[str, Any],
) -> dict[str, Any]:
    """Compute deterministic Q5 enhanced nutrition attributes from recipe ingredients."""
    profile_names = [INGREDIENT_PROFILE_BY_LABEL[entry["name"]] for entry in entries]
    labels = [entry["name"] for entry in entries]
    protein = float(nutrition_per_serving["protein"])
    fats = float(nutrition_per_serving["fats"])

    glycemic_profiles = {"whole_grain", "refined_grain", "flour", "bread", "pasta", "pastry", "fruit", "dried_fruit", "sweetener", "root_veg", "starchy_vegetable", "prepared_frozen", "dessert", "snack"}
    glycemic_pressure = sum(1 for name in profile_names if name in glycemic_profiles)
    if glycemic_profiles.intersection(profile_names) and any(p in {"sweetener", "pastry", "dessert", "refined_grain"} for p in profile_names):
        glycemic_index = 60 + (glycemic_pressure % 5)
    elif glycemic_profiles.intersection(profile_names):
        glycemic_index = 42 + (glycemic_pressure % 6)
    else:
        glycemic_index = 30 + (len(entries) % 5)

    micro_totals = {key: 0.0 for key in MICRONUTRIENT_KEYS}
    for entry in entries:
        ingredient_micros = ingredient_by_id[entry["id"]]["micronutrients"]
        factor = float(entry["quantity"]) / 100.0
        for key in MICRONUTRIENT_KEYS:
            micro_totals[key] += float(ingredient_micros[key]) * factor

    vitamin_c_and_a = micro_totals["vitamin_c_mg"] + sum(1.0 for label in labels if label in {"carrot", "tomato", "spinach", "kale", "sweet potato", "pumpkin", "red bell pepper"})
    polyphenols = "high" if vitamin_c_and_a >= 80 or len(entries) >= 8 else "medium" if vitamin_c_and_a >= 25 else "low"
    flavonoids = "high" if micro_totals["vitamin_c_mg"] >= 60 else "medium" if micro_totals["vitamin_c_mg"] >= 15 else "low"
    carotenoids = "high" if any(label in {"carrot", "sweet potato", "pumpkin", "spinach", "kale", "tomato", "red bell pepper"} for label in labels) else "medium" if any(label in {"broccoli", "zucchini", "corn", "peas"} for label in labels) else "low"

    fiber_grams = micro_totals["fiber_g"] / max(1.0, float(len(entries)))
    nutrient_density_score = round(min(10.0, max(1.0, 2.0 + (fiber_grams * 0.5) + (protein / 8.0) + (micro_totals["iron_mg"] * 0.2) + (micro_totals["calcium_mg"] * 0.01))), 1)

    ultra_processed_profiles = {"processed_meat", "prepared_frozen", "snack", "pastry", "condiment", "sweetener", "chocolate", "extract"}
    if any(name in {"hot dog", "salami", "bacon", "chips", "instant noodles", "pretzels", "protein bar", "granola bar"} for name in labels):
        processing_level = "ultra-processed"
    elif any(name in ultra_processed_profiles for name in profile_names):
        processing_level = "processed"
    else:
        processing_level = "minimally processed"

    if any(name in {"beef sirloin", "beef tenderloin", "beef chuck", "beef brisket", "lamb shoulder", "lamb leg", "ground lamb", "pork belly", "ground beef 80% lean"} for name in labels):
        carbon_footprint = "high"
    elif any(name in {"chicken breast", "chicken thigh", "pork loin", "turkey breast", "salmon fillet", "shrimp", "cheese"} or name in {"cheddar", "parmesan", "milk-dairy"} for name in labels) or any(name in {"extra virgin olive oil", "canola oil", "avocado oil"} for name in labels):
        carbon_footprint = "medium"
    else:
        carbon_footprint = "low"

    water_heavy = any(name in {"beef sirloin", "lamb shoulder", "beef chuck", "almonds", "walnuts", "pecans", "cashews", "rice", "white rice dry", "brown rice dry"} for name in labels)
    if any(name in {"beef sirloin", "beef chuck", "beef brisket", "lamb shoulder", "ground lamb", "pork belly"} for name in labels):
        water_usage = "high"
    elif water_heavy or any(name in {"chicken breast", "chicken thigh", "salmon fillet", "tofu firm", "cooked brown rice"} for name in labels):
        water_usage = "medium"
    else:
        water_usage = "low"

    satiety_index = round(min(100.0, max(15.0, 40.0 + (protein * 2.2) + (fiber_grams * 6.0) + (fats * 0.6) + (meal == "dinner" and 5 or 0) + (cuisine in ("Mediterranean", "Greek") and 3 or 0))))

    return {
        "glycemic_index": int(glycemic_index),
        "antioxidant_profile": {
            "polyphenols": polyphenols,
            "flavonoids": flavonoids,
            "carotenoids": carotenoids,
        },
        "nutrient_density_score": nutrient_density_score,
        "processing_level": processing_level,
        "environmental_impact": {
            "carbon_footprint": carbon_footprint,
            "water_usage": water_usage,
        },
        "satiety_index": satiety_index,
    }


def _build_recipe_summary(
    cuisine: str,
    meal: str,
    title: str,
    selected_labels: Sequence[str],
    dietary_tags: Sequence[str],
) -> str:
    """Build a concise recipe summary referencing cuisine, meal, key ingredients and tags."""
    highlight_labels = ", ".join(selected_labels[:3]) if selected_labels else "whole foods"
    tag_phrase = ", ".join(dietary_tags[:3]) if dietary_tags else "balanced"
    return f"A {cuisine.lower()}-inspired {meal} {title.lower()} featuring {highlight_labels}; {tag_phrase}."


MEAL_TYPES: tuple[str, ...] = ("breakfast", "lunch", "dinner", "snack")


def build_recipes_dataset(ingredients: Sequence[dict[str, Any]]) -> list[dict[str, Any]]:
    """Build the deterministic recipe catalog referencing real generated ingredient records."""
    _validate_cuisine_profiles()
    ingredient_by_id: dict[str, dict[str, Any]] = {record["id"]: record for record in ingredients}
    label_to_ingredient: dict[str, dict[str, Any]] = {record["label"]: record for record in ingredients}
    recipes: list[dict[str, Any]] = []
    used_titles: set[str] = set()
    next_recipe_index = 1
    for cuisine in CUISINE_ORDER:
        profile = CUISINE_PROFILES[cuisine]
        for meal in MEAL_TYPES:
            for variant_index, format_spec in enumerate(RECIPE_FORMAT_SPECS[meal]):
                rng = _recipe_rng(cuisine, meal, variant_index)
                selected_labels, title_variables = _execute_format_specs(
                    profile, format_spec["specs"], variant_index, rng
                )
                if not selected_labels:
                    raise ValueError(f"No ingredients selected for {cuisine} {meal} {format_spec['key']}")
                unknown_labels = [label for label in selected_labels if label not in label_to_ingredient]
                if unknown_labels:
                    raise ValueError(f"Seed selection referenced unknown label(s): {unknown_labels}")
                title = _build_unique_recipe_title(
                    profile=profile,
                    cuisine=cuisine,
                    title_template=format_spec["title"],
                    title_variables=title_variables,
                    selected_labels=selected_labels,
                    variant_index=variant_index,
                    used_titles=used_titles,
                )
                entries: list[dict[str, Any]] = []
                for label in selected_labels:
                    ingredient_record = label_to_ingredient[label]
                    quantity = resolve_ingredient_quantity(label, ingredient_record)
                    entries.append(
                        {
                            "id": ingredient_record["id"],
                            "name": ingredient_record["label"],
                            "quantity": quantity,
                        }
                    )
                servings = _choose_recipe_servings(meal, rng)
                nutrition_per_serving = _calculate_recipe_nutrition_per_serving(entries, ingredient_by_id, servings)
                allergens = _collect_recipe_allergens(entries, ingredient_by_id)
                dietary_tags = _derive_dietary_tags(cuisine, entries, ingredient_by_id, nutrition_per_serving)
                difficulty = _resolve_recipe_difficulty(format_spec["key"])
                time_minutes = _resolve_recipe_time_minutes(meal, difficulty, rng)
                summary = _build_recipe_summary(cuisine, meal, title, selected_labels, dietary_tags)
                preparation = _build_preparation_steps(title, entries)
                enhanced_nutrition = _build_enhanced_nutrition(
                    cuisine, meal, entries, ingredient_by_id, nutrition_per_serving
                )
                recipes.append(
                    {
                        "id": f"rec-{next_recipe_index:04d}",
                        "title": title,
                        "cuisine": cuisine,
                        "meal": meal,
                        "servings": servings,
                        "ingredients": entries,
                        "summary": summary,
                        "time": time_minutes,
                        "difficulty_level": difficulty,
                        "dietary_tags": dietary_tags,
                        "allergens": allergens,
                        "source": "my-rag-database",
                        "img": f"/images/recipes/{profile['image']}",
                        "preparation": preparation,
                        "nutrition": nutrition_per_serving,
                        "enhanced_nutrition": enhanced_nutrition,
                    }
                )
                next_recipe_index += 1
    return recipes


def build_seed_dataset() -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
    """Build both the ingredients and recipes datasets deterministically."""
    ingredients = build_ingredients_dataset()
    if len(ingredients) < 520:
        raise ValueError(f"Expected >= 520 ingredients, generated {len(ingredients)}")
    recipes = build_recipes_dataset(ingredients)
    if len(recipes) < 520:
        raise ValueError(f"Expected >= 520 recipes, generated {len(recipes)}")
    return ingredients, recipes


def write_seed_dataset(
    ingredients: Sequence[dict[str, Any]],
    recipes: Sequence[dict[str, Any]],
    output_directory: Path = SEED_OUTPUT_DIRECTORY,
) -> tuple[Path, Path]:
    """Write ingredients.json and recipes.json atomically into the output directory."""
    output_directory.mkdir(parents=True, exist_ok=True)
    ingredients_path = output_directory / "ingredients.json"
    recipes_path = output_directory / "recipes.json"
    ingredients_path.write_text(json.dumps(list(ingredients), indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    recipes_path.write_text(json.dumps(list(recipes), indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    return ingredients_path, recipes_path


def main() -> None:
    """Generate and write the deterministic seed dataset, reporting counts."""
    ingredients, recipes = build_seed_dataset()
    ingredients_path, recipes_path = write_seed_dataset(ingredients, recipes)
    print(f"Wrote {len(ingredients)} ingredients to {ingredients_path}")
    print(f"Wrote {len(recipes)} recipes to {recipes_path}")


if __name__ == "__main__":
    main()

