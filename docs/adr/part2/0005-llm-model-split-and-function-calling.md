# ADR-0005: Provider-Agnostic Dual-Model LLM Client & Function Calling

- **Status:** Accepted
- **Date:** 2026-12-17
- **Deciders:** NutriSync Engineering Team (Part 2 — `counting-calories`)
- **Affected Services:** `Go Core API` (`services/go-api`), `Python Analytics & AI` (`services/py-ai`), `.env.example`, `compose.yaml`
- **Supersedes:** None (extends [ADR-0003](../0003-two-tier-pii-and-3-layer-ai.md); Part 1 `POST /api/v1/analyze` stays on `nutrisync-llama`)

---

## 1. Context & Problem Statement

Part 2 introduces **5-step sequential prompting** (daily/weekly meal plan generation), **native function calling** (`calculate_nutrition` mandatory for all nutritional calculations), **few-shot prompting**, **custom recipe generation**, and **AI ingredient substitution**.

Part 1's `nutrisync-llama` (1B QLoRA model) works well for concise health insights, but a 1B model cannot reliably execute multi-turn native `tool_calls` or sustain strict JSON schemas across a 7-day meal plan with RAG context. Additionally, reviewers running Docker may not have a local GPU or Ollama installed.

## 2. Decision Drivers

- Reliable native **function calling** (`tools` / `tool_calls`) and strict JSON output for nutritional accuracy.
- Clear, defensible **model selection rationale** distinguishing creative recipe generation from deterministic nutritional analysis.
- Zero vendor lock-in and zero bloat from installing multiple provider SDKs.
- Graceful handling of **all 7 required function-calling error categories** (parsing errors, missing parameters, invalid values, execution errors, timeouts, rate limits, connectivity issues) and **serverless cold starts**.
- Leave Part 1's `POST /api/v1/analyze` (`LLM_MODEL=nutrisync-llama`) completely unaffected.

## 3. Considered Options

1. **Option A: Single cloud provider SDK (e.g., `openai` or `google-genai`).** Fast and reliable, but locks the codebase to one vendor and adds extra SDK dependencies.
2. **Option B: Local Ollama only (e.g., `qwen2.5:7b` / `llama3.1:8b`).** Free and local, but slow on CPU-only machines (1–3+ min per weekly plan) and burdens reviewers with ~5 GB model downloads.
3. **Option C: Provider-agnostic OpenAI-compatible `httpx` client with dual-model slots, Hugging Face Router as default, and 3-tier fallback.** Works with Hugging Face Router, RunPod Serverless (vLLM), Gemini, Groq, OpenAI, OpenRouter, and Ollama (`/v1/chat/completions`) via `.env` alone, reusing `httpx` (already installed).

## 4. Decision Outcome

**Chosen Option:** **Option C**, with **Hugging Face Inference Providers Router** (`https://router.huggingface.co/v1/chat/completions`) as the default provider in `.env.example`.

- **Two explicit Part 2 model slots** (with optional per-slot `API_URL` and `API_KEY` overrides so serverless platforms like RunPod can point each slot to its own endpoint, falling back to shared `LLM_NUTRITION_API_URL` / `LLM_NUTRITION_API_KEY`):
  - **Slot 1 — Recipe & Meal Plan Generation (`LLM_RECIPE_MODEL`):** Higher creativity/diversity (`LLM_RECIPE_TEMPERATURE=0.7`, `LLM_RECIPE_TOP_P=0.92`, `LLM_RECIPE_MAX_TOKENS=2048`) for varied recipes, RAG adaptation, alternatives, substitutions, and readable summaries.
  - **Slot 2 — Nutritional Analysis & Function Calling (`LLM_ANALYSIS_MODEL`):** Strict determinism (`LLM_ANALYSIS_TEMPERATURE=0.0`, `LLM_ANALYSIS_TOP_P=1.0`, `LLM_ANALYSIS_MAX_TOKENS=1024`) for `calculate_nutrition` tool calls, macro assessment, and structured JSON.
- **Timeouts:** Dedicated nutrition client timeout (`LLM_NUTRITION_TIMEOUT_SECONDS=90`, configurable up to `120`s+) to accommodate serverless cold starts and 5-step weekly meal planning (Part 1 remains `15`s).
- **3-Tier Recovery Chain:**
  1. Exponential-backoff retry (with jitter) for transient `429` / `5xx` / timeout errors.
  2. Optional secondary fallback model/endpoint (`LLM_FALLBACK_MODEL` / `LLM_FALLBACK_API_URL`).
  3. **Deterministic local fallback:** selects top RAG-matched allergen-safe recipes directly and invokes the exact same `calculate_nutrition` Python tool executor, returning a valid response with `fallbackUsed: true` and a user-facing notice.
- **Privacy (`ADR-0003`):** All prompts pass through Go outbound PII stripping and Python Layer 1 free-text PII scrubbing before leaving the service.

## 5. Consequences

### Positive
- Zero extra LLM SDK dependencies; switching between Hugging Face, RunPod, Gemini, Groq, OpenAI, or Ollama requires only `.env` changes.
- Clean separation of creative vs. deterministic models and `temperature`/`top_p` parameters, directly supporting oral-review justification.
- App stays fully functional even without an API key or during upstream outages/rate limits.

### Negative / Trade-offs
- Minor provider-specific quirks in OpenAI-compatible `tool_calls` responses must be normalized inside `services/py-ai/nutrition/function_calling_runner.py`.
- Hugging Face free-tier credits are limited during heavy testing (mitigated by `LLM_FALLBACK_MODEL`, local Ollama compatibility, and deterministic fallback).

## 6. Compliance & Enforcement

- **Service Boundaries:** All Part 2 LLM calls live under `services/py-ai/nutrition/`. All nutritional math MUST route through `calculate_nutrition` (`tools.py`).
- **Automated Tests:** `pytest` suites verify tool-call loop execution, all 7 error-handling paths, retry backoff, fallback model invocation, deterministic fallback, and zero live network dependency in tests (all HTTP mocked).
