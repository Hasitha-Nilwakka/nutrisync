// This file contains unit tests for HTTPNutritionEmbeddingClient, covering request/response
// encoding, dimension validation, count validation, and clean HTTP failure handling.
package nutrition

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"nutrysync/go-api/models"
)

// buildMockEmbedResponseJSON builds a valid EmbedTextsResponse JSON body with countTexts 384-dim vectors.
func buildMockEmbedResponseJSON(countTexts int) string {
	embeddings := make([][]float32, countTexts)
	for index := range embeddings {
		embeddings[index] = make([]float32, models.NutritionEmbeddingDimensionCount)
		embeddings[index][0] = float32(index + 1)
	}
	response := EmbedTextsResponse{
		Model:      "BAAI/bge-small-en-v1.5",
		Dimensions: models.NutritionEmbeddingDimensionCount,
		Embeddings: embeddings,
	}
	serialized, _ := json.Marshal(response)
	return string(serialized)
}

// TestHTTPNutritionEmbeddingClientSendsTextsAndDecodesVectors verifies the happy path request and response.
func TestHTTPNutritionEmbeddingClientSendsTextsAndDecodesVectors(testingInstance *testing.T) {
	var capturedPath string
	var capturedBody string

	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		capturedPath = request.URL.Path
		bodyBytes, _ := io.ReadAll(request.Body)
		capturedBody = string(bodyBytes)

		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(buildMockEmbedResponseJSON(2)))
	})

	client := NewHTTPNutritionEmbeddingClient("http://py-ai.test", buildInProcessHTTPClientForHandler(handler))
	vectors, callError := client.EmbedTexts(context.Background(), []string{"hello", "world"})
	if callError != nil {
		testingInstance.Fatalf("expected EmbedTexts to succeed, got: %v", callError)
	}

	if capturedPath != "/api/v1/nutrition/embed" {
		testingInstance.Errorf("expected path /api/v1/nutrition/embed, got %q", capturedPath)
	}
	if !strings.Contains(capturedBody, `"texts":["hello","world"]`) {
		testingInstance.Errorf("expected texts array in request body, got %s", capturedBody)
	}
	if len(vectors) != 2 {
		testingInstance.Fatalf("expected 2 vectors, got %d", len(vectors))
	}
	for _, vector := range vectors {
		if len(vector.Slice()) != models.NutritionEmbeddingDimensionCount {
			testingInstance.Errorf("expected %d-dim vector, got %d", models.NutritionEmbeddingDimensionCount, len(vector.Slice()))
		}
	}
}

// TestHTTPNutritionEmbeddingClientRejectsBlankTexts verifies empty input rejection.
func TestHTTPNutritionEmbeddingClientRejectsBlankTexts(testingInstance *testing.T) {
	client := NewHTTPNutritionEmbeddingClient("http://py-ai.test", buildInProcessHTTPClientForHandler(http.NotFoundHandler()))
	if _, callError := client.EmbedTexts(context.Background(), []string{"   "}); callError == nil {
		testingInstance.Fatal("expected error when all texts are blank")
	}
}

// TestHTTPNutritionEmbeddingClientRejectsDimensionMismatch verifies dimension validation.
func TestHTTPNutritionEmbeddingClientRejectsDimensionMismatch(testingInstance *testing.T) {
	handler := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(`{"model":"BAAI/bge-small-en-v1.5","dimensions":768,"embeddings":[[0.1,0.2]]}`))
	})

	client := NewHTTPNutritionEmbeddingClient("http://py-ai.test", buildInProcessHTTPClientForHandler(handler))
	if _, callError := client.EmbedTexts(context.Background(), []string{"hello"}); callError == nil {
		testingInstance.Fatal("expected error when dimensions mismatch 384")
	}
}

// TestHTTPNutritionEmbeddingClientRejectsEmbeddingCountMismatch verifies vector count validation.
func TestHTTPNutritionEmbeddingClientRejectsEmbeddingCountMismatch(testingInstance *testing.T) {
	handler := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(buildMockEmbedResponseJSON(1)))
	})

	client := NewHTTPNutritionEmbeddingClient("http://py-ai.test", buildInProcessHTTPClientForHandler(handler))
	if _, callError := client.EmbedTexts(context.Background(), []string{"one", "two"}); callError == nil {
		testingInstance.Fatal("expected error when embedding count does not match text count")
	}
}

// TestHTTPNutritionEmbeddingClientRejectsHTTPFailure verifies non-2xx responses produce errors.
func TestHTTPNutritionEmbeddingClientRejectsHTTPFailure(testingInstance *testing.T) {
	handler := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusServiceUnavailable)
	})

	client := NewHTTPNutritionEmbeddingClient("http://py-ai.test", buildInProcessHTTPClientForHandler(handler))
	if _, callError := client.EmbedTexts(context.Background(), []string{"hello"}); callError == nil {
		testingInstance.Fatal("expected error when py-ai returns HTTP 503")
	}
}
