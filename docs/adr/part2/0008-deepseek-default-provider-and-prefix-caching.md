# ADR-0008: DeepSeek as Default Part 2 LLM Provider & Prefix-Caching Prompt Ordering

- **Status:** Accepted
- **Date:** 2026-12-18
- **Deciders:** NutriSync Engineering Team (Part 2 — `counting-calories`)
- **Affected Services:** `Python Analytics & AI` (`services/py-ai`), Infrastructure (`compose.yaml`, `.env.example`)
- **Supersedes:** None (amends the default provider in [ADR-0005](./0005-llm-model-split-and-function-calling.md) from Hugging Face Router to DeepSeek; preserves the provider-agnostic dual-model OpenAI-compatible client, 3-tier fallback, and Part 1's local `nutrisync-llama`)

---

## 1. Context & Problem Statement

In [ADR-0005](./0005-llm-model-split-and-function-calling.md), we adopted a provider-agnostic OpenAI-compatible `httpx` client with Hugging Face Inference Providers Router as the default Part 2 provider. During early development, we decided to switch the default Part 2 provider to **DeepSeek** (`https://api.deepseek.com/chat/completions`) because:
- Hugging Face free-tier credits are quickly exhausted during iterative testing of multi-step meal plans.
- DeepSeek offers very low token cost, native OpenAI-compatible function calling (`tools` / `tool_calls`), no cold starts, and **automatic prefix context caching** (`prompt_cache_hit_tokens` vs. `prompt_cache_miss_tokens`), cutting repeated input token costs by ~10×.
- Part 1 (`numbers-dont-lie`) insights remain on the local fine-tuned `nutrisync-llama` model via Ollama.

## 2. Decision Drivers

- Minimize inference cost for 5-step sequential meal planning, few-shot prompts, and repeated RAG tool calls.
- Preserve reliable native function calling (`calculate_nutrition`) and tunable `temperature` / `top_p`.
- Keep the provider-agnostic architecture intact so switching to RunPod, Gemini, Groq, OpenAI, or Ollama remains a `.env`-only change.
- Maintain strict GDPR / Two-Tier PII Anonymization (`ADR-0003`) before any prompt leaves to an external cloud API.

## 3. Considered Options

1. **Option A: Keep Hugging Face Router as default.** Works with zero changes, but limited free-tier credits and no automatic ~10× prefix caching guarantee across mixed upstream providers.
2. **Option B: DeepSeek API as default (`deepseek-v4-pro` for Slot 1 creative recipes/planning, `deepseek-flash` for Slot 2 tool loops/analysis).** True dual-model split: `deepseek-v4-pro` (1M context) handles complex 7-day planning and recipe creativity while `deepseek-flash` (`DeepSeek-V4.1-Flash-1214`, 1M context, recommended for tool loops) handles fast, strict `calculate_nutrition` calls. *(Note: legacy `deepseek-chat` and `deepseek-reasoner` aliases were retired.)*
3. **Option C: `deepseek-flash` for both Part 2 slots.** Lowest possible cost; still trivially selectable via `.env` override (`LLM_RECIPE_MODEL=deepseek-flash`).

## 4. Decision Outcome

**Chosen Option:** **Option B**.

- **Default Endpoint & Key Fallback:**
  - `DEFAULT_NUTRITION_LLM_API_URL = "https://api.deepseek.com/chat/completions"`
  - `shared_api_key` reads `LLM_NUTRITION_API_KEY` (falling back to `DEEPSEEK_API_KEY`).
- **Default Dual-Model Slots:**
  - **Slot 1 — Creative / Recipe & Meal Plan Generation:** `LLM_RECIPE_MODEL=deepseek-v4-pro`, `LLM_RECIPE_TEMPERATURE=1.0`, `LLM_RECIPE_TOP_P=0.95`, `LLM_RECIPE_MAX_TOKENS=2048`.
  - **Slot 2 — Strict / Nutritional Analysis & Function Calling:** `LLM_ANALYSIS_MODEL=deepseek-flash`, `LLM_ANALYSIS_TEMPERATURE=0.0`, `LLM_ANALYSIS_TOP_P=1.0`, `LLM_ANALYSIS_MAX_TOKENS=1024`.
  - **Part 1 (unchanged):** `POST /api/v1/analyze` remains on `LLM_MODEL=nutrisync-llama` via local Ollama.
- **Prefix-Caching Prompt Ordering Rule (Phase 2+):**
  - Because DeepSeek's context cache matches **exact prefixes starting at token 0**, every Part 2 prompt MUST place **static content first** (system instructions, JSON schemas, few-shot examples, tool definitions) and **dynamic user data last** (anonymized BMI, allergies, RAG-retrieved recipes, dates/timestamps). Never put changing timestamps or `anonymous_id` at the start of the system prompt.
  - Phase 2 callers will record `prompt_cache_hit_tokens` and `prompt_cache_miss_tokens` from the API `usage` payload for observability (never logging user PII).
- **TLS Verification:** `resolve_httpx_tls_verification_bundle` in `services/py-ai/nutrition/llm_config.py` uses `certifi.where()` for `api.deepseek.com` so Docker's internal `SSL_CERT_FILE=/certs/ca.crt` does not break outbound HTTPS.

## 5. Consequences

### Positive
- Zero SDK additions and zero architectural changes — validating `ADR-0005`'s provider-agnostic design.
- Substantially lower API cost for multi-step sequential prompting thanks to automatic prefix caching.
- Clean oral-review justification: local `nutrisync-llama` for Part 1, `deepseek-v4-pro` (creative planning) vs. `deepseek-flash` (fast deterministic tool loops) for Part 2.

### Negative / Trade-offs
- External cloud inference requires `DEEPSEEK_API_KEY` (or `LLM_NUTRITION_API_KEY`) for live AI responses; offline/no-key runs cleanly use the deterministic fallback.
- Prompt ordering discipline is required to keep cache hit rates high.

## 6. Compliance & Enforcement

- **Config & Tests:** `services/py-ai/nutrition/llm_config.py` and `services/py-ai/test_nutrition_preferences.py` verify DeepSeek defaults, `DEEPSEEK_API_KEY` fallback, per-slot overrides, and `certifi.where()` TLS verification.
- **PII Guardrails:** Enforced by Go outbound stripping (`SHA-256`) and Python Layer 1 scrubbing (`ADR-0003`).
