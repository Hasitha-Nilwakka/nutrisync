"""FastAPI entrypoint for NutriSync's stateless Python analytics and 3-layer AI service."""

from analytics.wellness_engine import (
    calculate_deterministic_wellness_and_milestones,
    compact_historical_metrics_for_ai_context,
)
from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse
from nutrition.function_calling_runner import run_nutrition_function_calling
from nutrition.nutrition_analyzer import (
    analyze_nutritional_intake_and_generate_insights,
)
from nutrition.preferences_suggester import suggest_nutrition_preference_defaults
from nutrition.recipe_ai import (
    generate_custom_recipe_with_rag,
    substitute_recipe_ingredient_with_ai,
)
from nutrition.sequential_meal_planner import (
    generate_sequential_meal_plan,
    regenerate_single_meal_in_plan,
)
from nutrition.tools import NutritionToolError
from pipeline.layer1_scispacy_extractor import (
    extract_clinical_constraints_and_scrub_pii,
)
from pipeline.layer3_llama_validator import generate_validated_ai_insights
from rag.embedder import (
    EMBEDDING_DIMENSIONS,
    EMBEDDING_MODEL_NAME,
    embed_texts_to_normalized_vectors,
)
from schemas.analysis_schemas import (
    AnonymizedAIAnalysisPayload,
    PyAIAnalysisResponse,
)
from schemas.nutrition_schemas import (
    AnalyzeNutritionInsightsRequest,
    AnalyzeNutritionInsightsResponse,
    AnonymizedNutritionDefaultsRequest,
    CalculateNutritionRequest,
    CalculateNutritionResponse,
    EmbedTextsRequest,
    EmbedTextsResponse,
    GeneratedMealSlot,
    GenerateMealPlanRequest,
    GenerateMealPlanResponse,
    GenerateRecipeRequest,
    GenerateRecipeResponse,
    NutritionDefaultsResponse,
    RegenerateMealRequest,
    SubstituteIngredientRequest,
    SubstituteIngredientResponse,
)

app = FastAPI(title="NutriSync AI & Analytics Service")


@app.exception_handler(Exception)
def handle_unexpected_internal_error(request: Request, exc: Exception) -> JSONResponse:
    """Return a safe structured JSON error without leaking stack traces or PII."""
    return JSONResponse(
        status_code=500,
        content={"error": "Internal analysis error"},
    )


@app.get("/health")
def get_python_service_health_status():
    """Return service liveness metadata."""
    return {"status": "ok", "service": "pi-ai"}


@app.post("/api/v1/analyze", response_model=PyAIAnalysisResponse)
def analyze_anonymized_health_metrics(payload: AnonymizedAIAnalysisPayload):
    """Compute deterministic wellness metrics and 3-layer guardrailed AI insights."""
    if payload.user_metrics.current_state.weight <= 0 or payload.user_metrics.current_state.height <= 0:
        return JSONResponse(
            status_code=400,
            content={"error": "weight and height must both be strictly positive"},
        )

    try:
        wellness_result = calculate_deterministic_wellness_and_milestones(payload.user_metrics)
    except ValueError as exc:
        return JSONResponse(status_code=400, content={"error": str(exc)})

    compacted_trends = compact_historical_metrics_for_ai_context(
        weight_history=payload.user_metrics.weight_history,
        activity_history=payload.user_metrics.activity_history,
    )
    layer1_result = extract_clinical_constraints_and_scrub_pii(payload.user_metrics)
    insights_result = generate_validated_ai_insights(
        user_metrics=payload.user_metrics,
        wellness_result=wellness_result,
        compacted_trends=compacted_trends,
        layer1_result=layer1_result,
    )
    return PyAIAnalysisResponse(wellness=wellness_result, insights=insights_result)


@app.post(
    "/api/v1/nutrition/preferences/suggest-defaults",
    response_model=NutritionDefaultsResponse,
)
def suggest_anonymized_nutrition_preference_defaults(
    payload: AnonymizedNutritionDefaultsRequest,
) -> NutritionDefaultsResponse:
    """Compute deterministic Mifflin-St Jeor nutrition defaults with optional guardrailed LLM rationale."""
    return suggest_nutrition_preference_defaults(payload)


@app.post("/api/v1/nutrition/calculate", response_model=CalculateNutritionResponse)
def calculate_nutrition_with_function_calling(
    payload: CalculateNutritionRequest,
):
    """Run the Slice 2A function-calling nutrition calculator with 3-tier recovery."""
    try:
        return run_nutrition_function_calling(payload)
    except NutritionToolError as tool_error:
        return JSONResponse(
            status_code=400,
            content={
                "error": tool_error.message,
                "errorCode": tool_error.error_code.value,
            },
        )


@app.post("/api/v1/nutrition/embed", response_model=EmbedTextsResponse)
def embed_texts_for_rag_retrieval(payload: EmbedTextsRequest) -> EmbedTextsResponse:
    """Embed a batch of texts (1-128) into normalized 384-dim vectors via fastembed (ADR-0004)."""
    try:
        embeddings = embed_texts_to_normalized_vectors(payload.texts)
    except Exception:  # noqa: BLE001
        return JSONResponse(status_code=500, content={"error": "Embedding generation failed"})
    return EmbedTextsResponse(
        model=EMBEDDING_MODEL_NAME,
        dimensions=EMBEDDING_DIMENSIONS,
        embeddings=embeddings,
    )


@app.post(
    "/api/v1/nutrition/meal-plans/generate",
    response_model=GenerateMealPlanResponse,
)
def generate_meal_plan_endpoint(
    payload: GenerateMealPlanRequest,
) -> GenerateMealPlanResponse:
    """Run the 5-step sequential meal planner and return a camelCase meal plan."""
    try:
        return generate_sequential_meal_plan(payload)
    except (ValueError, NutritionToolError) as plan_error:
        return JSONResponse(status_code=400, content={"error": str(plan_error)})


@app.post(
    "/api/v1/nutrition/meal-plans/regenerate-meal",
    response_model=GeneratedMealSlot,
)
def regenerate_meal_endpoint(payload: RegenerateMealRequest) -> GeneratedMealSlot:
    """Regenerate a single meal slot with recalculated authoritative nutrition."""
    try:
        return regenerate_single_meal_in_plan(payload)
    except (ValueError, NutritionToolError) as plan_error:
        return JSONResponse(status_code=400, content={"error": str(plan_error)})


@app.post(
    "/api/v1/nutrition/recipes/generate",
    response_model=GenerateRecipeResponse,
)
def generate_custom_recipe_endpoint(payload: GenerateRecipeRequest):
    """Generate a custom RAG-augmented recipe with guardrails and nutrition math."""
    try:
        return generate_custom_recipe_with_rag(payload)
    except (ValueError, NutritionToolError) as recipe_error:
        return JSONResponse(status_code=400, content={"error": str(recipe_error)})


@app.post(
    "/api/v1/nutrition/recipes/substitute",
    response_model=SubstituteIngredientResponse,
)
def substitute_recipe_ingredient_endpoint(payload: SubstituteIngredientRequest):
    """Propose safe ingredient substitutes with recalculated nutrition and delta."""
    try:
        return substitute_recipe_ingredient_with_ai(payload)
    except (ValueError, NutritionToolError) as substitute_error:
        return JSONResponse(
            status_code=400, content={"error": str(substitute_error)}
        )


@app.post(
    "/api/v1/nutrition/analysis/insights",
    response_model=AnalyzeNutritionInsightsResponse,
)
def analyze_nutrition_insights_endpoint(payload: AnalyzeNutritionInsightsRequest):
    """Compute deterministic nutrition analysis and guardrailed AI insights."""
    try:
        return analyze_nutritional_intake_and_generate_insights(payload)
    except (ValueError, NutritionToolError) as analysis_error:
        return JSONResponse(status_code=400, content={"error": str(analysis_error)})
