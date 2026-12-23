# ADR-0004: RAG Vector Storage (`pgvector`) and Local Embedding Model (`fastembed`)

- **Status:** Accepted
- **Date:** 2026-12-17
- **Deciders:** NutriSync Engineering Team (Part 2 — `counting-calories`)
- **Affected Services:** `Go Core API` (`services/go-api`), `Python Analytics & AI` (`services/py-ai`), Infrastructure (`compose.yaml`, `services/py-ai/Dockerfile`)
- **Supersedes:** None (extends [ADR-0002](../0002-single-db-ownership-go-gorm.md) without weakening Go's exclusive DB ownership)

---

## 1. Context & Problem Statement

Part 2 (`counting-calories`) requires Retrieval-Augmented Generation (RAG) over **at least 500 recipes and 500 ingredients** using **vector embeddings** and **vector similarity search**. It also includes **Community-Driven RAG** (ratings, reviews, verified badges, and newly generated/submitted recipes) and **single-command Docker execution**.

In Part 1, PostgreSQL ran on `postgres:17-alpine` with no vector extension, `services/go-api` owned PostgreSQL exclusively (`ADR-0002`), and `services/py-ai` was completely stateless with no embedding library.

## 2. Decision Drivers

- Preserve `ADR-0002`: `services/go-api` remains the sole owner of PostgreSQL; `services/py-ai` never holds DB credentials or connects to Postgres directly.
- Combine **hard relational filters** (allergen exclusion, dietary tags, prep time, calories, verification status, community rating boost) with **vector similarity** in a single atomic query.
- Support live indexing of newly created AI recipes and community ratings without maintaining fragile in-memory cache synchronization across restarts.
- Keep embeddings **100% offline and zero-cost** inside Docker (preserving external Hugging Face LLM token credits strictly for text/tool-call generation) while keeping the Docker image lightweight.

## 3. Considered Options

### Vector Storage
1. **Option A: Precomputed NumPy `.npz` index inside `services/py-ai`.** Fast and requires zero Postgres changes, but adds cache-sync overhead for newly generated recipes and Community RAG ratings across restarts.
2. **Option B: `pgvector` in PostgreSQL (`pgvector/pgvector:pg17`), owned by `services/go-api`.** Persistent, atomic SQL filtering + cosine distance (`<=>`), immediate indexing for Community RAG, while keeping `py-ai` stateless.
3. **Option C: External vector database container (e.g., Qdrant, Chroma).** Adds an 8th Docker container and duplicates relational data outside PostgreSQL.

### Embedding Model
1. **Option A: `sentence-transformers` (`all-MiniLM-L6-v2`, 384 dims).** Strong quality and offline, but pulls in PyTorch (~1–2 GB added to the Docker image).
2. **Option B: `fastembed` (`BAAI/bge-small-en-v1.5`, 384 dims) via ONNX.** Offline, fast on CPU, smaller Docker footprint (~200–300 MB), strong retrieval accuracy, supports arm64 and amd64.
3. **Option C: Remote Hugging Face Embedding API.** Zero Python deps, but requires internet and spends API credits on every search/seed, breaking offline RAG.

## 4. Decision Outcome

**Chosen Options:** **Option B (`pgvector/pgvector:pg17`)** for vector storage and **Option B (`fastembed` with `BAAI/bge-small-en-v1.5`, 384 dimensions)** for embeddings.

- `compose.yaml` upgrades the Postgres image from `postgres:17-alpine` to `pgvector/pgvector:pg17` and enables `CREATE EXTENSION IF NOT EXISTS vector;`.
- `services/go-api` stores `vector(384)` embeddings on `recipes` and `ingredients` (via `github.com/pgvector/pgvector-go`) and executes filtered cosine-distance (`<=>`) queries.
- `services/py-ai` exposes a stateless embedding endpoint (`POST /api/v1/nutrition/embed`) backed by `fastembed` (`BAAI/bge-small-en-v1.5`), with the model baked into `services/py-ai/Dockerfile` during build.
- Every recipe, ingredient, and query MUST be embedded with the **exact same model and 384-dimension size**.

## 5. Consequences

### Positive
- Go remains the single database owner (`ADR-0002` preserved); `py-ai` stays stateless and avoids DB burden.
- Strict allergen exclusion, dietary filtering, community rating boosts, and vector similarity execute atomically in PostgreSQL.
- RAG search and seeding work 100% offline with zero external embedding API cost.

### Negative / Trade-offs
- Adds `pgvector-go` to Go dependencies and `fastembed` (~200–300 MB incl. ONNX model) to `services/py-ai`.
- RAG search requires an extra lightweight hop: Go calls `py-ai` `/embed` → Go queries `pgvector` → Go passes retrieved recipes to `py-ai` for generation.
- Existing Docker Postgres volume (if created with plain `postgres:17-alpine`) remains compatible with Postgres 17, but `CREATE EXTENSION vector` must run during Go startup migration.

## 6. Compliance & Enforcement

- **Service Boundaries:** Only `services/go-api/repositories/nutrition_*.go` executes vector SQL queries. `services/py-ai` imports no Postgres drivers.
- **Automated Tests:** Go repository unit tests verify filtered RAG retrieval contracts; Python `pytest` suites verify deterministic 384-dimension vector output and embedding error handling.
