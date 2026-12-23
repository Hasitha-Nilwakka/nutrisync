"""Layer 1 PII scrub helper + Layer 3 deterministic allergen keyword/tag blocker (Slice 2B).

Implements NutriSync's Two-Tier PII Anonymization (ADR-0003) for meal-plan free-text
fields and a deterministic Layer 3 guardrail that scans every generated meal title,
ingredient name, and allergen tag against the merged canonical 12-allergy keyword map
plus Layer 1 forbidden terms. This module never performs network I/O and never logs
PII or unredacted medical conditions.
"""

from typing import Any

from pipeline.layer1_scispacy_extractor import (
    build_forbidden_terms_from_restrictions_and_conditions,
    scrub_residual_pii_from_free_text,
)
from pipeline.layer3_llama_validator import find_matching_forbidden_term
from pydantic import BaseModel, Field

CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS: dict[str, list[str]] = {
    "peanuts": [
        "peanut",
        "peanuts",
        "peanut butter",
        "groundnut",
        "groundnuts",
        "satay",
        "arachis",
    ],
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
        "macadamias",
        "brazil nut",
        "brazil nuts",
        "pine nut",
        "pine nuts",
        "tree nut",
        "tree nuts",
        "mixed nuts",
        "marzipan",
        "praline",
        "nutella",
    ],
    "milk-dairy": [
        "milk",
        "dairy",
        "cheese",
        "yogurt",
        "yoghurt",
        "butter",
        "cream",
        "whey",
        "casein",
        "lactose",
        "ghee",
        "kefir",
        "custard",
    ],
    "eggs": [
        "egg",
        "eggs",
        "omelet",
        "omelette",
        "mayonnaise",
        "meringue",
        "mayo",
    ],
    "wheat-gluten": [
        "wheat",
        "gluten",
        "barley",
        "rye",
        "pasta",
        "bread",
        "seitan",
        "couscous",
        "bulgur",
        "farro",
        "spelt",
        "semolina",
    ],
    "soy": [
        "soy",
        "soya",
        "tofu",
        "tempeh",
        "edamame",
        "miso",
        "tamari",
        "soy sauce",
        "soybean",
        "soybeans",
    ],
    "fish": [
        "fish",
        "salmon",
        "tuna",
        "cod",
        "trout",
        "mackerel",
        "sardine",
        "sardines",
        "anchovy",
        "anchovies",
        "halibut",
        "tilapia",
        "haddock",
        "pollock",
    ],
    "shellfish": [
        "shellfish",
        "shrimp",
        "prawn",
        "prawns",
        "crab",
        "lobster",
        "oyster",
        "oysters",
        "mussel",
        "mussels",
        "clam",
        "clams",
        "scallop",
        "scallops",
        "crayfish",
    ],
    "sesame": [
        "sesame",
        "tahini",
        "halva",
        "sesame seed",
        "sesame seeds",
    ],
    "mustard": [
        "mustard",
        "dijon",
        "mustard seed",
        "mustard seeds",
    ],
    "sulfites": [
        "sulfite",
        "sulfites",
        "sulphite",
        "sulphites",
        "sulfur dioxide",
    ],
    "celery": [
        "celery",
        "celeriac",
    ],
}


class MealPlanLayer1ScrubbingResult(BaseModel):
    """Structured output of Layer 1 PII scrubbing and forbidden-term extraction."""

    scrubbed_medical_conditions: str = ""
    scrubbed_disliked_ingredients: list[str] = Field(default_factory=list)
    scrubbed_preference_history_summary: str = ""
    detected_pii_categories: list[str] = Field(default_factory=list)
    forbidden_terms: list[str] = Field(default_factory=list)


def singularize_allergen_term(raw_term: str) -> str:
    """Reduce a plural-looking lowercased allergen term to its singular form."""
    term = (raw_term or "").strip().lower()
    if term.endswith("ies") and len(term) > 3:
        return term[:-3] + "y"
    if term.endswith(("ses", "xes", "zes", "ches", "shes", "oes")) and len(term) > 2:
        return term[:-2]
    if term.endswith("s") and not term.endswith("ss") and len(term) > 1:
        return term[:-1]
    return term


def build_singular_and_plural_allergen_variants(raw_term: str) -> list[str]:
    """Return singular and plural keyword variants for one custom allergen term.

    Generates ``+s``, ``+es`` (for sibilant/o endings), and ``y`` → ``ies`` forms plus
    the reverse singularization so both "tomato" and "tomatoes" are derived from either
    input, keeping Layer 3 blocking deterministic for custom allergens.
    """
    term = (raw_term or "").strip().lower()
    if not term:
        return []
    singular = singularize_allergen_term(term)
    variants: set[str] = {term, singular}
    variants.add(singular + "s")
    if singular.endswith(("s", "x", "z", "ch", "sh", "o")):
        variants.add(singular + "es")
    if singular.endswith("y") and len(singular) > 1 and singular[-2] not in "aeiou":
        variants.add(singular[:-1] + "ies")
    return sorted(variants)


def collect_allergen_forbidden_terms(allergies: list[str]) -> list[str]:
    """Map canonical allergy slugs and custom allergy terms to deterministic keyword lists.

    Canonical slugs expand to their full keyword map; custom (non-canonical) terms are
    added alongside simple singular/plural variants so both "tomato" and "tomatoes" are
    blocked from either input.
    """
    combined_terms: set[str] = set()
    for raw_allergy in allergies or []:
        normalized_allergy = (raw_allergy or "").strip().lower()
        if not normalized_allergy:
            continue
        if normalized_allergy in CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS:
            combined_terms.update(CANONICAL_ALLERGY_TO_FORBIDDEN_TERMS[normalized_allergy])
        else:
            combined_terms.update(build_singular_and_plural_allergen_variants(normalized_allergy))
    return sorted(combined_terms)


def merge_and_deduplicate_forbidden_terms(term_groups: list[list[str]]) -> list[str]:
    """Lowercase, strip, deduplicate, and sort combined forbidden-term groups."""
    merged_terms: set[str] = set()
    for raw_group in term_groups:
        for raw_term in raw_group:
            cleaned_term = (raw_term or "").strip().lower()
            if cleaned_term:
                merged_terms.add(cleaned_term)
    return sorted(merged_terms)


def scrub_meal_plan_free_text_fields(
    medical_conditions: str,
    disliked_ingredients: list[str],
    preference_history_summary: str,
    allergies: list[str],
    dietary_preferences: list[str],
) -> MealPlanLayer1ScrubbingResult:
    """Scrub free-text PII and build merged, deduplicated forbidden terms (Layer 1)."""
    scrubbed_medical_conditions, medical_pii_categories = scrub_residual_pii_from_free_text(
        medical_conditions or ""
    )
    scrubbed_history_summary, history_pii_categories = scrub_residual_pii_from_free_text(
        preference_history_summary or ""
    )

    scrubbed_disliked: list[str] = []
    disliked_pii_categories: set[str] = set()
    for raw_ingredient in disliked_ingredients or []:
        scrubbed_ingredient, ingredient_categories = scrub_residual_pii_from_free_text(
            raw_ingredient
        )
        if scrubbed_ingredient:
            scrubbed_disliked.append(scrubbed_ingredient)
        disliked_pii_categories.update(ingredient_categories)

    detected_pii_categories = sorted(
        set(medical_pii_categories)
        | set(history_pii_categories)
        | disliked_pii_categories
    )

    _, _, layer1_forbidden_terms, _, _ = (
        build_forbidden_terms_from_restrictions_and_conditions(
            restrictions=list(allergies or []),
            scrubbed_medical_conditions=scrubbed_medical_conditions,
            preferences=list(dietary_preferences or []),
        )
    )

    allergen_keyword_terms = collect_allergen_forbidden_terms(list(allergies or []))
    disliked_terms = [
        term.strip().lower() for term in scrubbed_disliked if term.strip()
    ]

    forbidden_terms = merge_and_deduplicate_forbidden_terms(
        [
            layer1_forbidden_terms,
            allergen_keyword_terms,
            disliked_terms,
        ]
    )

    return MealPlanLayer1ScrubbingResult(
        scrubbed_medical_conditions=scrubbed_medical_conditions,
        scrubbed_disliked_ingredients=scrubbed_disliked,
        scrubbed_preference_history_summary=scrubbed_history_summary,
        detected_pii_categories=detected_pii_categories,
        forbidden_terms=forbidden_terms,
    )


def recipe_contains_forbidden_allergen(
    recipe_title: str,
    ingredient_names: list[str],
    allergen_tags: list[str],
    forbidden_terms: list[str],
) -> str | None:
    """Return the first matched forbidden term across title, ingredients, and tags."""
    searchable_text = " ".join(
        [
            recipe_title or "",
            " ".join(ingredient_names or []),
            " ".join(allergen_tags or []),
        ]
    )
    return find_matching_forbidden_term(searchable_text, forbidden_terms)


def retrieved_recipe_is_safe(
    recipe: dict[str, Any],
    forbidden_terms: list[str],
) -> bool:
    """Return True when a recipe dict contains no forbidden allergen or disliked term."""
    ingredient_names = [
        str(ingredient.get("name", ""))
        for ingredient in recipe.get("ingredients", [])
        if isinstance(ingredient, dict)
    ]
    return (
        recipe_contains_forbidden_allergen(
            recipe_title=str(recipe.get("title", "")),
            ingredient_names=ingredient_names,
            allergen_tags=list(recipe.get("allergens", [])),
            forbidden_terms=forbidden_terms,
        )
        is None
    )


def meal_is_forbidden_by_guardrail(
    meal: dict[str, Any],
    forbidden_terms: list[str],
) -> str | None:
    """Detect a forbidden allergen in a materialized meal dict (hidden or declared)."""
    ingredient_names = [
        str(ingredient.get("name", ""))
        for ingredient in meal.get("ingredients", [])
        if isinstance(ingredient, dict)
    ]
    return recipe_contains_forbidden_allergen(
        recipe_title=str(meal.get("title", "")),
        ingredient_names=ingredient_names,
        allergen_tags=list(meal.get("allergens", [])),
        forbidden_terms=forbidden_terms,
    )


def select_safe_candidate_recipe_dicts(
    retrieved_recipes: list[dict[str, Any]],
    forbidden_terms: list[str],
    excluded_recipe_ids: list[str] | None = None,
) -> list[dict[str, Any]]:
    """Return retrieved recipe dicts that are safe and not excluded."""
    excluded = set(excluded_recipe_ids or [])
    safe_recipes: list[dict[str, Any]] = []
    for recipe in retrieved_recipes:
        if recipe.get("id") in excluded:
            continue
        if retrieved_recipe_is_safe(recipe, forbidden_terms):
            safe_recipes.append(recipe)
    return safe_recipes
