"""Provider-agnostic dual-model LLM configuration and TLS verification helpers (ADR-0005).

Configures two explicit Part 2 model slots (creative recipe/rationale generation vs.
deterministic nutritional analysis/function calling) plus an optional fallback model slot,
while ensuring external HTTPS endpoints use certifi's public CA bundle even when Docker
sets SSL_CERT_FILE=/certs/ca.crt for internal mTLS/TLS services.
"""

import os
from urllib.parse import urlparse

import certifi
from pydantic import BaseModel

DEFAULT_NUTRITION_LLM_API_URL: str = "https://api.deepseek.com/chat/completions"
DEFAULT_RECIPE_LLM_MODEL: str = "deepseek-v4-pro"
DEFAULT_ANALYSIS_LLM_MODEL: str = "deepseek-flash"
DEFAULT_NUTRITION_TIMEOUT_SECONDS: float = 90.0

DEFAULT_RECIPE_TEMPERATURE: float = 1.0
DEFAULT_RECIPE_TOP_P: float = 0.95
DEFAULT_RECIPE_MAX_TOKENS: int = 4096

DEFAULT_ANALYSIS_TEMPERATURE: float = 0.0
DEFAULT_ANALYSIS_TOP_P: float = 1.0
DEFAULT_ANALYSIS_MAX_TOKENS: int = 4096

_INTERNAL_NETWORK_HOSTNAMES: set[str] = {
    "localhost",
    "127.0.0.1",
    "::1",
    "0.0.0.0",
    "host.docker.internal",
    "ollama",
    "go-api",
    "py-ai",
    "db",
    "web",
}

_INTERNAL_NETWORK_DOMAIN_SUFFIXES: tuple[str, ...] = (
    ".local",
    ".internal",
)


def is_internal_service_hostname(raw_hostname: str) -> bool:
    """Return True if raw_hostname belongs to localhost or an internal Docker/private service."""
    normalized_hostname = (raw_hostname or "").strip().lower().strip("[]")
    if not normalized_hostname:
        return True
    if normalized_hostname in _INTERNAL_NETWORK_HOSTNAMES:
        return True
    return normalized_hostname.endswith(_INTERNAL_NETWORK_DOMAIN_SUFFIXES)


def resolve_httpx_tls_verification_bundle(endpoint_url: str) -> bool | str:
    """Resolve the httpx verify parameter so internal SSL_CERT_FILE does not break external HTTPS calls.

    - http:// endpoints -> True
    - internal https:// endpoints (localhost, go-api, py-ai, ollama, *.internal, *.local) ->
      os.getenv("SSL_CERT_FILE") or True
    - external https:// endpoints (e.g. api.deepseek.com) -> certifi.where()
    """
    parsed_url = urlparse((endpoint_url or "").strip())
    scheme = (parsed_url.scheme or "").lower()
    if scheme != "https":
        return True

    hostname = parsed_url.hostname or ""
    if is_internal_service_hostname(hostname):
        internal_ca_bundle = os.environ.get("SSL_CERT_FILE", "").strip()
        return internal_ca_bundle if internal_ca_bundle else True

    return certifi.where()


def parse_bounded_float_from_environment(
    variable_name: str,
    default_value: float,
    minimum_value: float,
    maximum_value: float,
) -> float:
    """Read a float environment variable with safe fallback and numeric clamping."""
    raw_value = os.environ.get(variable_name, "").strip()
    if not raw_value:
        return default_value
    try:
        parsed_float = float(raw_value)
    except ValueError:
        return default_value
    return max(minimum_value, min(maximum_value, parsed_float))


def parse_bounded_integer_from_environment(
    variable_name: str,
    default_value: int,
    minimum_value: int,
    maximum_value: int,
) -> int:
    """Read an integer environment variable with safe fallback and numeric clamping."""
    raw_value = os.environ.get(variable_name, "").strip()
    if not raw_value:
        return default_value
    try:
        parsed_integer = int(raw_value)
    except ValueError:
        return default_value
    return max(minimum_value, min(maximum_value, parsed_integer))


class NutritionLLMModelSlot(BaseModel):
    """Runtime parameters for a single OpenAI-compatible nutrition model slot."""

    slot_name: str
    api_url: str
    api_key: str
    model: str
    temperature: float
    top_p: float
    max_tokens: int
    timeout_seconds: float
    has_explicit_local_endpoint: bool = False

    def is_ready_for_outbound_inference(self) -> bool:
        """Return True only when an API key is present or an explicit local endpoint was configured."""
        if not self.api_url or not self.model:
            return False
        if self.api_key:
            return True
        if not self.has_explicit_local_endpoint:
            return False
        parsed_url = urlparse(self.api_url)
        return is_internal_service_hostname(parsed_url.hostname or "")


class DualModelNutritionLLMConfiguration(BaseModel):
    """Dual-model Part 2 LLM configuration supporting creative, analysis, and fallback slots."""

    shared_api_url: str = DEFAULT_NUTRITION_LLM_API_URL
    shared_api_key: str = ""
    timeout_seconds: float = DEFAULT_NUTRITION_TIMEOUT_SECONDS
    recipe_slot: NutritionLLMModelSlot
    analysis_slot: NutritionLLMModelSlot
    fallback_slot: NutritionLLMModelSlot | None = None

    @classmethod
    def from_environment(cls) -> "DualModelNutritionLLMConfiguration":
        """Construct DualModelNutritionLLMConfiguration from ADR-0005 environment variables."""
        return load_dual_model_nutrition_llm_configuration_from_environment()


def load_dual_model_nutrition_llm_configuration_from_environment() -> DualModelNutritionLLMConfiguration:
    """Load shared, creative (Slot 1), analysis (Slot 2), and fallback LLM slots from environment."""
    raw_shared_url = os.environ.get("LLM_NUTRITION_API_URL", "").strip()
    shared_api_url = raw_shared_url or DEFAULT_NUTRITION_LLM_API_URL

    shared_api_key = (
        os.environ.get("LLM_NUTRITION_API_KEY", "").strip()
        or os.environ.get("DEEPSEEK_API_KEY", "").strip()
    )

    timeout_seconds = parse_bounded_float_from_environment(
        variable_name="LLM_NUTRITION_TIMEOUT_SECONDS",
        default_value=DEFAULT_NUTRITION_TIMEOUT_SECONDS,
        minimum_value=1.0,
        maximum_value=300.0,
    )

    raw_recipe_url = os.environ.get("LLM_RECIPE_API_URL", "").strip()
    recipe_api_url = raw_recipe_url or shared_api_url
    recipe_api_key = os.environ.get("LLM_RECIPE_API_KEY", "").strip() or shared_api_key
    recipe_model = (
        os.environ.get("LLM_RECIPE_MODEL", "").strip()
        or DEFAULT_RECIPE_LLM_MODEL
    )
    recipe_slot = NutritionLLMModelSlot(
        slot_name="recipe",
        api_url=recipe_api_url,
        api_key=recipe_api_key,
        model=recipe_model,
        temperature=parse_bounded_float_from_environment(
            variable_name="LLM_RECIPE_TEMPERATURE",
            default_value=DEFAULT_RECIPE_TEMPERATURE,
            minimum_value=0.0,
            maximum_value=2.0,
        ),
        top_p=parse_bounded_float_from_environment(
            variable_name="LLM_RECIPE_TOP_P",
            default_value=DEFAULT_RECIPE_TOP_P,
            minimum_value=0.0,
            maximum_value=1.0,
        ),
        max_tokens=parse_bounded_integer_from_environment(
            variable_name="LLM_RECIPE_MAX_TOKENS",
            default_value=DEFAULT_RECIPE_MAX_TOKENS,
            minimum_value=64,
            maximum_value=16384,
        ),
        timeout_seconds=timeout_seconds,
        has_explicit_local_endpoint=bool(raw_recipe_url or raw_shared_url),
    )

    raw_analysis_url = os.environ.get("LLM_ANALYSIS_API_URL", "").strip()
    analysis_api_url = raw_analysis_url or shared_api_url
    analysis_api_key = os.environ.get("LLM_ANALYSIS_API_KEY", "").strip() or shared_api_key
    analysis_model = (
        os.environ.get("LLM_ANALYSIS_MODEL", "").strip()
        or DEFAULT_ANALYSIS_LLM_MODEL
    )
    analysis_slot = NutritionLLMModelSlot(
        slot_name="analysis",
        api_url=analysis_api_url,
        api_key=analysis_api_key,
        model=analysis_model,
        temperature=parse_bounded_float_from_environment(
            variable_name="LLM_ANALYSIS_TEMPERATURE",
            default_value=DEFAULT_ANALYSIS_TEMPERATURE,
            minimum_value=0.0,
            maximum_value=2.0,
        ),
        top_p=parse_bounded_float_from_environment(
            variable_name="LLM_ANALYSIS_TOP_P",
            default_value=DEFAULT_ANALYSIS_TOP_P,
            minimum_value=0.0,
            maximum_value=1.0,
        ),
        max_tokens=parse_bounded_integer_from_environment(
            variable_name="LLM_ANALYSIS_MAX_TOKENS",
            default_value=DEFAULT_ANALYSIS_MAX_TOKENS,
            minimum_value=64,
            maximum_value=16384,
        ),
        timeout_seconds=timeout_seconds,
        has_explicit_local_endpoint=bool(raw_analysis_url or raw_shared_url),
    )

    fallback_model = os.environ.get("LLM_FALLBACK_MODEL", "").strip()
    fallback_slot: NutritionLLMModelSlot | None = None
    if fallback_model:
        raw_fallback_url = os.environ.get("LLM_FALLBACK_API_URL", "").strip()
        fallback_api_url = raw_fallback_url or shared_api_url
        fallback_api_key = os.environ.get("LLM_FALLBACK_API_KEY", "").strip() or shared_api_key
        fallback_slot = NutritionLLMModelSlot(
            slot_name="fallback",
            api_url=fallback_api_url,
            api_key=fallback_api_key,
            model=fallback_model,
            temperature=0.3,
            top_p=0.9,
            max_tokens=1024,
            timeout_seconds=timeout_seconds,
            has_explicit_local_endpoint=bool(raw_fallback_url or raw_shared_url),
        )

    return DualModelNutritionLLMConfiguration(
        shared_api_url=shared_api_url,
        shared_api_key=shared_api_key,
        timeout_seconds=timeout_seconds,
        recipe_slot=recipe_slot,
        analysis_slot=analysis_slot,
        fallback_slot=fallback_slot,
    )
