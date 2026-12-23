// This file provides the HTTP client that calls py-ai's POST /api/v1/nutrition/embed endpoint
// to convert catalog text chunks into 384-dimension pgvector embeddings.
package nutrition

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/pgvector/pgvector-go"
	"nutrysync/go-api/models"
)

const (
	defaultPyAINutritionEmbeddingHTTPTimeout = 30 * time.Second
	nutritionEmbeddingEndpointPath           = "/api/v1/nutrition/embed"
)

// EmbedTextsRequest is the snake_case request payload sent to POST /api/v1/nutrition/embed.
type EmbedTextsRequest struct {
	Texts []string `json:"texts"`
}

// EmbedTextsResponse represents the response returned by py-ai's embedding endpoint.
type EmbedTextsResponse struct {
	Model      string      `json:"model"`
	Dimensions int         `json:"dimensions"`
	Embeddings [][]float32 `json:"embeddings"`
}

// NutritionEmbeddingClient defines the contract for embedding catalog text chunks via py-ai.
type NutritionEmbeddingClient interface {
	EmbedTexts(ctx context.Context, texts []string) ([]pgvector.Vector, error)
}

// HTTPNutritionEmbeddingClient implements NutritionEmbeddingClient over HTTP against py-ai.
type HTTPNutritionEmbeddingClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHTTPNutritionEmbeddingClient constructs an HTTPNutritionEmbeddingClient using baseURL
// (falling back to PY_AI_URL or http://localhost:8000 when blank).
func NewHTTPNutritionEmbeddingClient(baseURL string, httpClient *http.Client) *HTTPNutritionEmbeddingClient {
	resolvedBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if resolvedBaseURL == "" {
		resolvedBaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("PY_AI_URL")), "/")
	}
	if resolvedBaseURL == "" {
		resolvedBaseURL = defaultPyAINutritionBaseURL
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultPyAINutritionEmbeddingHTTPTimeout}
	}

	return &HTTPNutritionEmbeddingClient{
		baseURL:    resolvedBaseURL,
		httpClient: httpClient,
	}
}

// EmbedTexts sends the provided texts to py-ai and returns one normalized 384-dimension vector per input text.
// It validates that the response dimension count and vector count match the request.
func (client *HTTPNutritionEmbeddingClient) EmbedTexts(
	ctx context.Context,
	texts []string,
) ([]pgvector.Vector, error) {
	if client == nil {
		return nil, errors.New("nutrition embedding client must not be nil")
	}

	trimmedTexts := trimAndFilterBlankEmbeddingTexts(texts)
	if len(trimmedTexts) == 0 {
		return nil, errors.New("at least one non-empty text is required for embedding")
	}

	requestBodyBytes, marshalError := json.Marshal(EmbedTextsRequest{Texts: trimmedTexts})
	if marshalError != nil {
		return nil, marshalError
	}

	endpointURL := strings.TrimRight(client.baseURL, "/") + nutritionEmbeddingEndpointPath
	httpRequest, requestBuildError := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		endpointURL,
		bytes.NewReader(requestBodyBytes),
	)
	if requestBuildError != nil {
		return nil, requestBuildError
	}
	httpRequest.Header.Set("Content-Type", "application/json")

	activeHTTPClient := client.httpClient
	if activeHTTPClient == nil {
		activeHTTPClient = &http.Client{Timeout: defaultPyAINutritionEmbeddingHTTPTimeout}
	}

	httpResponse, requestExecutionError := activeHTTPClient.Do(httpRequest)
	if requestExecutionError != nil {
		return nil, requestExecutionError
	}
	defer httpResponse.Body.Close()

	if httpResponse.StatusCode < http.StatusOK || httpResponse.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("py-ai nutrition embed endpoint returned HTTP status %d", httpResponse.StatusCode)
	}

	var parsedResponse EmbedTextsResponse
	if decodeError := json.NewDecoder(httpResponse.Body).Decode(&parsedResponse); decodeError != nil {
		return nil, decodeError
	}

	if parsedResponse.Dimensions != models.NutritionEmbeddingDimensionCount {
		return nil, fmt.Errorf(
			"py-ai nutrition embed returned unexpected dimensions %d (expected %d)",
			parsedResponse.Dimensions,
			models.NutritionEmbeddingDimensionCount,
		)
	}

	if len(parsedResponse.Embeddings) != len(trimmedTexts) {
		return nil, fmt.Errorf(
			"py-ai nutrition embed returned %d embeddings for %d input texts",
			len(parsedResponse.Embeddings),
			len(trimmedTexts),
		)
	}

	vectors := make([]pgvector.Vector, 0, len(parsedResponse.Embeddings))
	for _, embedding := range parsedResponse.Embeddings {
		if len(embedding) != models.NutritionEmbeddingDimensionCount {
			return nil, fmt.Errorf(
				"py-ai nutrition embed returned a vector with %d dimensions (expected %d)",
				len(embedding),
				models.NutritionEmbeddingDimensionCount,
			)
		}
		vectors = append(vectors, pgvector.NewVector(embedding))
	}

	return vectors, nil
}

// trimAndFilterBlankEmbeddingTexts trims whitespace and drops blank entries while preserving order.
func trimAndFilterBlankEmbeddingTexts(texts []string) []string {
	trimmedTexts := make([]string, 0, len(texts))
	for _, text := range texts {
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			trimmedTexts = append(trimmedTexts, trimmed)
		}
	}
	return trimmedTexts
}
