# ADR-0007: Part 2 Domain Isolation, Documentation Separation & Meal Plan Versioning

- **Status:** Accepted
- **Date:** 2026-12-17
- **Deciders:** NutriSync Engineering Team (Part 2 — `counting-calories`)
- **Affected Services:** `Next.js Frontend` (`/`), `Go Core API` (`services/go-api`), `Python Analytics & AI` (`services/py-ai`), Documentation (`docs/`)
- **Supersedes:** None (complements [ADR-0001](../0001-record-architecture-decisions.md))

---

## 1. Context & Problem Statement

`counting-calories` (Part 2) builds directly on top of the completed `numbers-dont-lie` (Part 1) repository. Mixing Part 2 routes, models, ADRs, and review guides directly inside Part 1 files would increase regression risk and make it hard to track which architecture decisions belong to Part 1 vs. Part 2.

Additionally, Part 2 requires **content versioning for meal plans** so users can view and restore previous versions, plus **Recharts** for interactive nutrition visualizations and **all 5 optional Quality features (Q1–Q5)**.

## 2. Decision Drivers

- Keep Part 1 (`numbers-dont-lie`) auth, health tracking, insights, ADRs, and tests working without destructive rewrites.
- Clearly separate Part 1 and Part 2 ADRs, specs, and review/flow documentation.
- Reuse Part 1 user data (`HealthProfile`) without asking for duplicate input (pre-fill + confirm only).
- Provide reliable, auditable 1-click restore for earlier meal plan versions.
- Ensure optional Quality features (`Q1–Q5`) never alter default core functional behavior.

## 3. Considered Options

1. **Option A: Inline Part 2 code inside existing Part 1 handlers/folders (`/api/health/*`, `feature/dashboard/`).** Fewer files, but bloats `health_profile_handler.go` and tangles Part 1 and Part 2 contracts.
2. **Option B: Additive isolated namespaces for Part 2 with explicit integration hooks into Part 1.** Dedicated `/api/nutrition/*`, `/api/v1/nutrition/*`, `app/nutrition/*`, `feature/nutrition/`, `docs/adr/part2/`, `docs/specs/part2/`, and `docs/part2/`, mounted cleanly into existing `/dashboard` sections (`01 Overview`, `02 AI Insights`, `03 Tracking`).

## 4. Decision Outcome

**Chosen Option:** **Option B**.

- **Documentation & Governance:**
  - `docs/adr/0001..0003` remain frozen Part 1 ADRs; Part 2 ADRs live in `docs/adr/part2/0004..` under a dedicated **Part 2** section of `docs/adr/README.md`.
  - `docs/specs/part2/` holds local Part 2 specs (kept gitignored per `.gitignore`, matching Part 1).
  - `REVIEW_GUIDE.md`, `TEST_FLOW.md`, and `ReviewCheck.md` remain untouched Part 1 docs; Part 2 documentation lives in `docs/part2/` and is indexed from `README.md`.
- **Code & API Namespaces:**
  - Go API: `/api/nutrition/*` (`models/nutrition_*.go`, `repositories/nutrition_*.go`, `handlers/nutrition_*.go`, `nutrition/` package).
  - Next.js: add `/api/nutrition/:path*` rewrite in `next.config.ts`; add `app/nutrition/*` and `feature/nutrition/`; mount additive nutrition widgets into existing `/dashboard` tabs/sections.
  - Python AI: `POST /api/v1/nutrition/*` (`schemas/nutrition_schemas.py`, `rag/`, `nutrition/`).
  - Frontend charting: use `recharts` v3 for new Part 2 interactive charts; leave Part 1's 3 hand-rolled SVG charts untouched.
- **Meal Plan Versioning:**
  - Store immutable JSON snapshots in `meal_plan_versions` (`MealPlanID`, `VersionNumber`, `ChangeReason`, `SnapshotJSON`, `CreatedAt`) inside a GORM transaction on every mutation (generate, regenerate whole/single, select alternative, swap/reorder, manual add, restore).
  - Restoring version `N` creates a **new** version `M = current + 1` copying `N`'s snapshot (never destructively deleting history).

## 5. Consequences

### Positive
- Minimal blast radius on Part 1 code and tests.
- Clear parallel workstream ownership (`go-api` vs. `py-ai` vs. `Next.js`) for AI-native engineering.
- Non-destructive meal plan version restore lets users undo even a restore.

### Negative / Trade-offs
- Slightly more directory nesting (`docs/adr/part2/`, `docs/part2/`).
- JSON snapshots in `meal_plan_versions` duplicate meal entries per version (acceptable for small user-scoped meal plans).

## 6. Compliance & Enforcement

- **Namespace Discipline:** New Part 2 routes MUST use `/api/nutrition/*` (Go/Next.js) and `/api/v1/nutrition/*` (Python), except additive GDPR export fields in `GET /api/health/export` and optional `nutritionScore` in `POST /api/v1/analyze`.
- **Automated Tests:** Go transaction tests verify immutable version snapshots and non-destructive restore; negative auth tests confirm `401`/`403` isolation across all `/api/nutrition/*` routes.
