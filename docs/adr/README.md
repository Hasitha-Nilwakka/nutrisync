# Architecture Decision Records (ADRs) — NutriSync (`counting-calories`)

This directory contains the **Architecture Decision Records (ADRs)** for the **NutriSync (`counting-calories`)** repository. ADRs serve as long-term institutional memory so developers understand **what** architectural boundaries exist and **why** they were chosen.

---

## How Developers Use This Directory

1. **Scan First, Read On-Demand:**
   - Scan the **ADR Index Table** below before proposing changes that cross service boundaries (`Next.js` <-> `services/go-api` <-> `services/py-ai`).
   - Read individual ADR files (`000X-*.md`) only when your task touches their domain.
2. **Recording or Superseding Decisions:**
   - Copy [`_template.md`](./_template.md) and assign the next sequential `NNNN` ID whenever a significant architectural, database, security/privacy, or AI pipeline decision is made.
   - **Never delete or rewrite historical ADRs.** If a decision changes, create a new ADR and mark the old one's status as `Superseded by ADR-NNNN`.

---

## ADR Index

### Part 1 — `numbers-dont-lie` (Frozen Baseline)

| ID | Title | Status | Affected Services | One-Sentence Summary |
| :--- | :--- | :--- | :--- | :--- |
| [ADR-0001](./0001-record-architecture-decisions.md) | Record Architecture Decisions | **Accepted** | All (`/` · `go-api` · `py-ai`) | Use numbered Markdown ADRs in `docs/adr/` indexed by `README.md` as the repository's institutional memory. |
| [ADR-0002](./0002-single-db-ownership-go-gorm.md) | Single Database Ownership in Go API via GORM Over Legacy Prisma | **Accepted** | `Next.js` · `go-api` · `py-ai` | PostgreSQL is owned and accessed exclusively by `services/go-api` via GORM; Next.js and `services/py-ai` never connect to PostgreSQL directly, and legacy Prisma files are frozen. |
| [ADR-0003](./0003-two-tier-pii-and-3-layer-ai.md) | Stateless Python AI Service with Two-Tier PII Anonymization and 3-Layer Guardrails | **Accepted** | `go-api` · `py-ai` | Isolate health analytics and LLM inference inside stateless `services/py-ai` behind Go outbound PII stripping and a 3-layer SciSpacy/LLaMA guardrail & clinical fallback pipeline. |

### Part 2 — `counting-calories` (Meal Planning, RAG & Nutrition)

| ID | Title | Status | Affected Services | One-Sentence Summary |
| :--- | :--- | :--- | :--- | :--- |
| [ADR-0004](./part2/0004-rag-storage-and-vector-search.md) | RAG Vector Storage (`pgvector`) and Local Embedding Model (`fastembed`) | **Accepted** | `go-api` · `py-ai` · Infra | Store 384-dim embeddings in `pgvector/pgvector:pg17` owned by Go API (preserving `ADR-0002`) and compute embeddings offline in `py-ai` using `fastembed` (`BAAI/bge-small-en-v1.5`). |
| [ADR-0005](./part2/0005-llm-model-split-and-function-calling.md) | Provider-Agnostic Dual-Model LLM Client & Function Calling | **Accepted** | `go-api` · `py-ai` · Infra | Use a single OpenAI-compatible `httpx` client (Hugging Face Router default) with separate creative recipe vs. deterministic analysis model slots, optional per-slot URLs/keys, 90–120s timeout, and 3-tier fallback. |
| [ADR-0006](./part2/0006-wellness-score-nutrition-integration.md) | Wellness Score Nutrition Integration (5-Pillar Formula) | **Accepted** | All (`/` · `go-api` · `py-ai`) | Add a 5th `nutrition_score` pillar (`0.25/0.25/0.15/0.15/0.20`, 60/40 calorie/macro adherence) when nutrition logs exist, falling back to `0.3/0.3/0.2/0.2` when absent, synced in Python and Go. |
| [ADR-0007](./part2/0007-part2-domain-isolation-and-versioning.md) | Part 2 Domain Isolation, Documentation Separation & Meal Plan Versioning | **Accepted** | All (`/` · `go-api` · `py-ai`) · Docs | Isolate Part 2 behind `/api/nutrition/*`, `/api/v1/nutrition/*`, `app/nutrition/*`, and `docs/{adr,specs,}/part2/`; use `recharts` v3 for new charts; version meal plans with immutable restore snapshots. |
| [ADR-0008](./part2/0008-deepseek-default-provider-and-prefix-caching.md) | DeepSeek as Default Part 2 LLM Provider & Prefix-Caching Prompt Ordering | **Accepted** | `py-ai` · Infra | Amends `ADR-0005` default provider to DeepSeek (`deepseek-v4-pro` creative vs `deepseek-flash` strict tool loops) and enforces static-first prompt ordering to maximize automatic prefix caching. |
