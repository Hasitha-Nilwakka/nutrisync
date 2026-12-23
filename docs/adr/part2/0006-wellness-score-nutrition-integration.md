# ADR-0006: Wellness Score Nutrition Integration (5-Pillar Formula)

- **Status:** Accepted
- **Date:** 2026-12-17
- **Deciders:** NutriSync Engineering Team (Part 2 — `counting-calories`)
- **Affected Services:** `Go Core API` (`services/go-api`), `Python Analytics & AI` (`services/py-ai`), `Next.js Frontend` (`/`)
- **Supersedes:** None (amends the composite Wellness Score formula in [ADR-0003](../0003-two-tier-pii-and-3-layer-ai.md) when nutrition data is present; preserves the original 4-pillar formula when absent)

---

## 1. Context & Problem Statement

Part 1 (`ADR-0003`) computes a deterministic 4-pillar Wellness Score:
`wellness_score = round((bmi * 0.3) + (activity * 0.3) + (progress * 0.2) + (habits * 0.2), 2)`
where `habits` combines sleep (`0–50`) and water hydration (`0–50`), clamped to `[0.0, 100.0]`. This formula is maintained in strict parity between `services/py-ai/analytics/wellness_engine.py` and `services/go-api/health/ai_orchestrator_client.go`.

Part 2 requires that the **Wellness Score be updated based on nutritional intake**, while avoiding penalizing new users or breaking existing Part 1 unit tests when no meals have been logged yet.

## 2. Decision Drivers

- Make nutrition's impact on the Wellness Score transparent, meaningful, and easy to verify in the Dashboard (`WellnessScorePanel.tsx`).
- Keep the formula 100% deterministic, reproducible, and strictly clamped to `[0.0, 100.0]`.
- Preserve backwards compatibility when no nutrition intake logs exist yet.
- Maintain strict mathematical parity between Python (`wellness_engine.py`) and Go (`ai_orchestrator_client.go`).

## 3. Considered Options

1. **Option A: Fold nutrition into `habits_score` (keep `0.3 / 0.3 / 0.2 / 0.2`).** Minimal schema change, but nutrition is hidden inside Habits with only ~10% effective weight.
2. **Option B: Add an explicit 5th `nutrition_score` pillar (`0.25 / 0.25 / 0.15 / 0.15 / 0.20`) with backwards-compatible fallback.** Makes Nutrition a visible 20% pillar alongside BMI, Activity, Progress, and Habits, while falling back to `0.3 / 0.3 / 0.2 / 0.2` when no nutrition logs exist.

## 4. Decision Outcome

**Chosen Option:** **Option B**.

- **Computing `nutrition_score` (`0.0–100.0`)** from the user's logged nutritional intake (today or rolling 7-day average of logged days) against their `NutritionPreference` targets:
  - **Calorie adherence (60%):** `100` points when within `±10%` of `calorie_target_kcal`; smooth linear decay outside `±10%`, floored at `0`.
  - **Macronutrient adherence (40%):** Mean closeness across protein, carbs, and fats targets (each clamped `[0, 100]`).
  - Final `nutrition_score = clamp(calorie_score * 0.6 + macro_score * 0.4, 0.0, 100.0)`.
- **Composite Wellness Score:**
  - **When `nutrition_score` is present (not `null`):**
    `wellness_score = round((bmi * 0.25) + (activity * 0.25) + (progress * 0.15) + (habits * 0.15) + (nutrition * 0.20), 2)`
  - **When `nutrition_score` is absent (`null` — no nutrition logs yet):**
    `wellness_score = round((bmi * 0.3) + (activity * 0.3) + (progress * 0.2) + (habits * 0.2), 2)`
- **Persistence:** Add a nullable `NutritionScore *float64` column to `WellnessSnapshot` (GORM) and an optional `nutritionScore` field to the Go ↔ Python contract and `WellnessScorePanel.tsx`.

## 5. Consequences

### Positive
- Users and reviewers clearly see Nutrition (20%) affecting the Wellness Score when meals are logged.
- Existing Part 1 tests and users without nutrition logs experience zero score regression.
- All scores remain deterministic and clamped to `[0.0, 100.0]`.

### Negative / Trade-offs
- Requires updating both Python (`wellness_engine.py`) and Go (`ai_orchestrator_client.go`) plus adding one nullable column to `WellnessSnapshot`.
- `AGENTS.md` §7 should be updated (in a dedicated step with approval) to document the conditional 5-pillar formula.

## 6. Compliance & Enforcement

- **Parity:** Both `calculate_composite_wellness_score` (Python) and `CalculateDeterministicWellnessAndMilestones` (Go) MUST implement the identical conditional formula and clamping.
- **Automated Tests:** Cross-service parity test cases in `services/py-ai/test_wellness_engine.py` and `services/go-api/health/ai_orchestrator_client_test.go` covering: no nutrition data (4-pillar), exact target hit (5-pillar), extreme surplus/deficit clamping to `0.0`, and `NaN`/negative guardrails.
