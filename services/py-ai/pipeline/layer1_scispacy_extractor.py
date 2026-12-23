"""Layer 1: CPU-local secondary PII scrubber and clinical/dietary constraint extractor.

Implements the second tier of NutriSync's Two-Tier PII Anonymization architecture
(ADR-0003) before any user-supplied free text reaches Layer 2 LLM prompt construction.
"""

import re
from functools import lru_cache

import spacy
from pydantic import BaseModel, Field
from schemas.analysis_schemas import AnonymizedUserMetrics
from spacy.language import Language

_EMAIL_PATTERN = re.compile(r"\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b")
_URL_PATTERN = re.compile(r"\b(?:https?://|www\.)\S+\b", re.IGNORECASE)
_PHONE_PATTERN = re.compile(
    r"(?<!\w)(?:\+?\d{1,3}[\s.-]?)?(?:\(?\d{2,4}\)?[\s.-]?)\d{3,4}[\s.-]?\d{3,4}(?!\w)"
)
_SSN_OR_ID_PATTERN = re.compile(r"\b\d{3}-\d{2}-\d{4}\b|\b(?:MRN|ID|SSN)[:#\s-]*[A-Z0-9-]{4,}\b", re.IGNORECASE)
_HANDLE_PATTERN = re.compile(r"(?<!\w)@[A-Za-z0-9_]{2,30}\b")
_TITLED_NAME_PATTERN = re.compile(
    r"\b(?:Dr\.|Mr\.|Mrs\.|Ms\.|Patient|Name[:\s])\s*([A-Z][a-z]+(?:\s+[A-Z][a-z]+)?)\b"
)

_CLINICAL_ENTITY_PATTERNS: list[dict[str, str]] = [
    {"label": "CONDITION", "pattern": "type 2 diabetes"},
    {"label": "CONDITION", "pattern": "type 1 diabetes"},
    {"label": "CONDITION", "pattern": "diabetes"},
    {"label": "CONDITION", "pattern": "hypertension"},
    {"label": "CONDITION", "pattern": "high blood pressure"},
    {"label": "CONDITION", "pattern": "celiac"},
    {"label": "CONDITION", "pattern": "lactose intolerance"},
    {"label": "CONDITION", "pattern": "lactose intolerant"},
    {"label": "CONDITION", "pattern": "peanut allergy"},
    {"label": "CONDITION", "pattern": "tree nut allergy"},
    {"label": "CONDITION", "pattern": "shellfish allergy"},
    {"label": "CONDITION", "pattern": "knee injury"},
    {"label": "CONDITION", "pattern": "knee pain"},
    {"label": "CONDITION", "pattern": "back pain"},
    {"label": "CONDITION", "pattern": "asthma"},
    {"label": "CONDITION", "pattern": "pregnancy"},
    {"label": "CONDITION", "pattern": "pregnant"},
    {"label": "CONDITION", "pattern": "heart disease"},
    {"label": "CONDITION", "pattern": "kidney disease"},
    {"label": "CONDITION", "pattern": "renal disease"},
    {"label": "CONDITION", "pattern": "gout"},
]

_NUT_ALLERGY_TERMS: list[str] = [
    "peanut", "peanuts", "peanut butter", "groundnut",
    "almond", "almonds", "walnut", "walnuts", "cashew", "cashews",
    "pecan", "pecans", "hazelnut", "hazelnuts", "pistachio", "pistachios",
    "macadamia", "brazil nut", "pine nut", "tree nut", "mixed nuts",
    "nutella", "marzipan", "praline",
]

_RESTRICTION_TO_FORBIDDEN_DIETARY_TERMS: dict[str, list[str]] = {
    "nut_allergy": _NUT_ALLERGY_TERMS,
    "peanut": ["peanut", "peanuts", "peanut butter", "groundnut"],
    "tree_nut": _NUT_ALLERGY_TERMS,
    "dairy": ["milk", "cheese", "yogurt", "butter", "cream", "whey", "casein", "lactose", "ghee", "kefir", "dairy"],
    "lactose": ["milk", "cheese", "yogurt", "butter", "cream", "whey", "lactose", "ghee", "dairy"],
    "gluten": ["wheat", "barley", "rye", "bread", "pasta", "gluten", "seitan", "couscous"],
    "celiac": ["wheat", "barley", "rye", "bread", "pasta", "gluten", "seitan", "couscous"],
    "shellfish": ["shrimp", "crab", "lobster", "prawn", "prawns", "oyster", "mussel", "clam", "scallop", "crayfish", "shellfish"],
    "soy": ["soy", "soya", "tofu", "tempeh", "edamame", "miso", "soy sauce"],
    "egg": ["egg", "eggs", "omelet", "omelette", "mayonnaise"],
    "pescatarian": ["beef", "pork", "chicken", "turkey", "lamb", "bacon", "steak", "ham", "poultry", "meat"],
    "vegetarian": [
        "beef", "pork", "chicken", "turkey", "lamb", "fish", "salmon", "tuna",
        "bacon", "steak", "ham", "poultry", "meat", "shrimp", "crab", "lobster",
        "prawn", "prawns", "oyster", "mussel", "clam", "scallop", "shellfish", "seafood",
    ],
    "vegan": [
        "beef", "pork", "chicken", "turkey", "lamb", "fish", "salmon", "tuna",
        "bacon", "steak", "ham", "poultry", "meat", "shrimp", "crab", "lobster",
        "prawn", "prawns", "oyster", "mussel", "clam", "scallop", "shellfish", "seafood",
        "egg", "eggs", "omelet", "omelette", "mayonnaise",
        "milk", "cheese", "yogurt", "butter", "cream", "ghee", "kefir", "honey", "whey", "casein", "lactose", "dairy", "gelatin", "lard",
    ],
    "halal": ["pork", "bacon", "ham", "prosciutto", "pepperoni", "salami", "lard", "alcohol", "wine", "beer"],
    "kosher": ["pork", "bacon", "ham", "shellfish", "shrimp", "crab", "lobster", "prawn", "oyster", "clam"],
    "low_sodium": ["high-sodium", "salty snacks", "cured meat", "soy sauce", "processed deli meat"],
    "low_sugar": ["sugary soda", "candy", "refined sugar", "pastry", "syrup"],
    "diabetes": ["sugary soda", "candy", "refined sugar", "pastry", "syrup"],
    "hypertension": ["high-sodium", "salty snacks", "cured meat", "soy sauce"],
    "gout": ["organ meat", "shellfish", "beer", "high-purine"],
}

_CONDITION_TO_FORBIDDEN_EXERCISE_TERMS: dict[str, list[str]] = {
    "knee": ["deep squats", "box jumps", "plyometrics", "high-impact running", "sprinting", "jumping lunges"],
    "joint": ["box jumps", "plyometrics", "high-impact running"],
    "back": ["heavy deadlifts", "barbell squats", "high-impact twisting"],
    "hypertension": ["heavy isometric lifting", "max-effort breath-hold"],
    "asthma": ["cold-air sprinting", "unmonitored max-effort sprint"],
    "pregnant": ["contact sports", "supine crunches", "heavy breath-hold lifting", "hot yoga"],
    "pregnancy": ["contact sports", "supine crunches", "heavy breath-hold lifting", "hot yoga"],
    "heart": ["max-effort HIIT", "unsupervised sprinting"],
}


class Layer1ClinicalExtractionResult(BaseModel):
    """Structured output of Layer 1 PII scrubbing and clinical constraint extraction."""

    scrubbed_medical_conditions: str = ""
    detected_pii_categories: list[str] = Field(default_factory=list)
    normalized_restrictions: list[str] = Field(default_factory=list)
    extracted_conditions: list[str] = Field(default_factory=list)
    forbidden_terms: list[str] = Field(default_factory=list)
    dietary_constraints: list[str] = Field(default_factory=list)
    exercise_constraints: list[str] = Field(default_factory=list)


@lru_cache(maxsize=1)
def load_spacy_nlp_pipeline() -> Language:
    """Load an available spaCy/SciSpacy model or fall back to CPU-local blank English + EntityRuler."""
    for model_name in ("en_core_sci_sm", "en_core_web_sm"):
        try:
            nlp = spacy.load(model_name)
            break
        except OSError:
            continue
    else:
        nlp = spacy.blank("en")

    if "entity_ruler" not in nlp.pipe_names:
        ruler = nlp.add_pipe("entity_ruler")
        ruler.add_patterns(_CLINICAL_ENTITY_PATTERNS)  # type: ignore[attr-defined]
    return nlp


def scrub_residual_pii_from_free_text(
    raw_text: str,
    nlp: Language | None = None,
) -> tuple[str, list[str]]:
    """Scrub residual PII (emails, phones, URLs, IDs, handles, and names) from free text."""
    cleaned = (raw_text or "").strip()
    if not cleaned:
        return "", []

    detected_categories: set[str] = set()

    if _EMAIL_PATTERN.search(cleaned):
        cleaned = _EMAIL_PATTERN.sub("[REDACTED_EMAIL]", cleaned)
        detected_categories.add("email")

    if _URL_PATTERN.search(cleaned):
        cleaned = _URL_PATTERN.sub("[REDACTED_URL]", cleaned)
        detected_categories.add("url")

    if _SSN_OR_ID_PATTERN.search(cleaned):
        cleaned = _SSN_OR_ID_PATTERN.sub("[REDACTED_ID]", cleaned)
        detected_categories.add("identifier")

    if _PHONE_PATTERN.search(cleaned):
        cleaned = _PHONE_PATTERN.sub("[REDACTED_PHONE]", cleaned)
        detected_categories.add("phone")

    if _HANDLE_PATTERN.search(cleaned):
        cleaned = _HANDLE_PATTERN.sub("[REDACTED_HANDLE]", cleaned)
        detected_categories.add("handle")

    if _TITLED_NAME_PATTERN.search(cleaned):
        cleaned = _TITLED_NAME_PATTERN.sub(
            lambda match: match.group(0).replace(match.group(1), "[REDACTED_NAME]"),
            cleaned,
        )
        detected_categories.add("name")

    pipeline = nlp if nlp is not None else load_spacy_nlp_pipeline()
    if "ner" in pipeline.pipe_names:
        doc = pipeline(cleaned)
        person_spans = [ent for ent in doc.ents if ent.label_ == "PERSON"]
        for span in reversed(person_spans):
            cleaned = cleaned[: span.start_char] + "[REDACTED_NAME]" + cleaned[span.end_char :]
            detected_categories.add("name")

    return cleaned, sorted(detected_categories)


def _normalize_token(raw_token: str) -> str:
    """Normalize a restriction or condition token into lowercase underscore form."""
    return re.sub(r"[^a-z0-9]+", "_", raw_token.strip().lower()).strip("_")


def build_forbidden_terms_from_restrictions_and_conditions(
    restrictions: list[str],
    scrubbed_medical_conditions: str,
    nlp: Language | None = None,
    preferences: list[str] | None = None,
) -> tuple[list[str], list[str], list[str], list[str], list[str]]:
    """Map restrictions, dietary exclusion preferences, and scrubbed medical conditions into forbidden terms."""
    normalized_restrictions: list[str] = []
    extracted_conditions: list[str] = []
    forbidden_terms: set[str] = set()
    dietary_constraints: set[str] = set()
    exercise_constraints: set[str] = set()

    for raw_restriction in restrictions:
        normalized = _normalize_token(raw_restriction)
        if not normalized:
            continue
        normalized_restrictions.append(normalized)

        matched_known_rule = False
        for key, terms in _RESTRICTION_TO_FORBIDDEN_DIETARY_TERMS.items():
            if key in normalized:
                forbidden_terms.update(terms)
                dietary_constraints.add(key)
                matched_known_rule = True

        for key, terms in _CONDITION_TO_FORBIDDEN_EXERCISE_TERMS.items():
            if key in normalized:
                forbidden_terms.update(terms)
                exercise_constraints.add(key)
                matched_known_rule = True

        if not matched_known_rule:
            readable_term = normalized.replace("_allergy", "").replace("_intolerance", "").replace("_", " ").strip()
            if readable_term:
                forbidden_terms.add(readable_term)
                dietary_constraints.add(normalized)

    for raw_preference in preferences or []:
        normalized_pref = _normalize_token(raw_preference)
        if not normalized_pref:
            continue
        for key, terms in _RESTRICTION_TO_FORBIDDEN_DIETARY_TERMS.items():
            if key in normalized_pref:
                forbidden_terms.update(terms)
                dietary_constraints.add(key)
                if normalized_pref not in normalized_restrictions:
                    normalized_restrictions.append(normalized_pref)

    pipeline = nlp if nlp is not None else load_spacy_nlp_pipeline()
    if scrubbed_medical_conditions:
        doc = pipeline(scrubbed_medical_conditions.lower())
        for ent in doc.ents:
            if ent.label_ == "CONDITION":
                extracted_conditions.append(ent.text.strip())

        lowered_text = scrubbed_medical_conditions.lower()
        for key, terms in _RESTRICTION_TO_FORBIDDEN_DIETARY_TERMS.items():
            if key.replace("_", " ") in lowered_text:
                forbidden_terms.update(terms)
                dietary_constraints.add(key)
                if key.replace("_", " ") not in extracted_conditions:
                    extracted_conditions.append(key.replace("_", " "))

        for key, terms in _CONDITION_TO_FORBIDDEN_EXERCISE_TERMS.items():
            if key.replace("_", " ") in lowered_text:
                forbidden_terms.update(terms)
                exercise_constraints.add(key)
                if key.replace("_", " ") not in extracted_conditions:
                    extracted_conditions.append(key.replace("_", " "))

    return (
        sorted(set(normalized_restrictions)),
        sorted(set(extracted_conditions)),
        sorted(forbidden_terms),
        sorted(dietary_constraints),
        sorted(exercise_constraints),
    )


def extract_clinical_constraints_and_scrub_pii(
    user_metrics: AnonymizedUserMetrics,
) -> Layer1ClinicalExtractionResult:
    """Run Layer 1 secondary PII scrubbing and clinical/dietary forbidden-term extraction."""
    nlp = load_spacy_nlp_pipeline()
    scrubbed_conditions, pii_categories = scrub_residual_pii_from_free_text(
        user_metrics.medical_conditions or "",
        nlp=nlp,
    )
    (
        normalized_restrictions,
        extracted_conditions,
        forbidden_terms,
        dietary_constraints,
        exercise_constraints,
    ) = build_forbidden_terms_from_restrictions_and_conditions(
        restrictions=user_metrics.restrictions,
        scrubbed_medical_conditions=scrubbed_conditions,
        nlp=nlp,
        preferences=user_metrics.preferences,
    )
    return Layer1ClinicalExtractionResult(
        scrubbed_medical_conditions=scrubbed_conditions,
        detected_pii_categories=pii_categories,
        normalized_restrictions=normalized_restrictions,
        extracted_conditions=extracted_conditions,
        forbidden_terms=forbidden_terms,
        dietary_constraints=dietary_constraints,
        exercise_constraints=exercise_constraints,
    )
