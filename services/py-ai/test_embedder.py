"""Unit and FastAPI integration tests for Slice 1B RAG text embeddings (ADR-0004).

Covers the EmbedTextsRequest/EmbedTextsResponse contracts, batch validation (1-128 texts,
blank rejection, 4000-char cap), the lazy thread-safe TextEmbedding singleton, FASTEMBED_CACHE_PATH
resolution, L2-normalized 384-dim vector output, and the `POST /api/v1/nutrition/embed` endpoint.

TextEmbedding is mocked throughout so pytest stays fast and fully offline (no model download).
"""

from typing import Any, ClassVar

import numpy as np
import pytest
from fastapi.testclient import TestClient
from main import app
from rag.embedder import (
    EMBEDDING_DIMENSIONS,
    EMBEDDING_MODEL_NAME,
    embed_texts_to_normalized_vectors,
    get_text_embedding_model,
    resolve_fastembed_cache_directory,
)
from schemas.nutrition_schemas import EmbedTextsRequest

client = TestClient(app)

_EMBEDDING_VECTOR_DIMENSIONS = 384


class FakeTextEmbedding:
    """Deterministic in-memory stand-in for fastembed.TextEmbedding (offline tests only)."""

    constructed_instances: ClassVar[list["FakeTextEmbedding"]] = []

    def __init__(self, model_name: str, cache_dir: str | None = None, **kwargs: Any) -> None:
        self.model_name = model_name
        self.cache_dir = cache_dir
        FakeTextEmbedding.constructed_instances.append(self)

    def embed(self, documents: list[str], **kwargs: Any):
        """Yield a deterministic 384-dim float32 vector per document (3-4-5 triple norm)."""
        for index, document in enumerate(documents):
            vector = np.zeros(_EMBEDDING_VECTOR_DIMENSIONS, dtype=np.float32)
            # Norm = 5 * (index + 1); normalization yields [0.6, 0.8, 0, ...] for index 0.
            vector[0] = 3.0 * (index + 1)
            vector[1] = 4.0 * (index + 1)
            yield vector


@pytest.fixture(autouse=True)
def _reset_embedding_model_singleton(monkeypatch: pytest.MonkeyPatch) -> None:
    """Reset the module singleton and fake construction log before every test."""
    monkeypatch.setattr("rag.embedder._text_embedding_model_instance", None)
    FakeTextEmbedding.constructed_instances.clear()
    yield


def _build_valid_embed_payload(texts: list[str]) -> dict[str, Any]:
    return {"texts": texts}


def test_embed_texts_request_accepts_one_to_128_texts_and_strips_whitespace():
    single = EmbedTextsRequest.model_validate(_build_valid_embed_payload(["  white rice  "]))
    assert single.texts == ["white rice"]

    maximum_batch = EmbedTextsRequest.model_validate(
        _build_valid_embed_payload([f"text-{index}" for index in range(128)])
    )
    assert len(maximum_batch.texts) == 128


@pytest.mark.parametrize(
    "invalid_texts",
    [
        [],
        [""],
        ["   "],
        ["valid text", ""],
        [f"text-{index}" for index in range(129)],
        ["x" * 4001],
    ],
)
def test_embed_texts_request_rejects_empty_blank_oversized_or_overlong_texts(invalid_texts):
    with pytest.raises(ValueError):
        EmbedTextsRequest.model_validate(_build_valid_embed_payload(invalid_texts))


def test_resolve_fastembed_cache_directory_returns_none_when_unset(monkeypatch):
    monkeypatch.delenv("FASTEMBED_CACHE_PATH", raising=False)
    assert resolve_fastembed_cache_directory() is None


def test_resolve_fastembed_cache_directory_respects_fastembed_cache_path(monkeypatch):
    monkeypatch.setenv("FASTEMBED_CACHE_PATH", "/app/.cache/fastembed")
    assert resolve_fastembed_cache_directory() == "/app/.cache/fastembed"

    monkeypatch.setenv("FASTEMBED_CACHE_PATH", "   ")
    assert resolve_fastembed_cache_directory() is None


def test_get_text_embedding_model_lazily_constructs_singleton_once_with_cache_dir(monkeypatch):
    monkeypatch.setenv("FASTEMBED_CACHE_PATH", "/custom/cache/fastembed")
    monkeypatch.setattr("rag.embedder.TextEmbedding", FakeTextEmbedding)

    first_model = get_text_embedding_model()
    second_model = get_text_embedding_model()

    assert first_model is second_model
    assert len(FakeTextEmbedding.constructed_instances) == 1
    assert first_model.model_name == EMBEDDING_MODEL_NAME
    assert first_model.cache_dir == "/custom/cache/fastembed"


def test_embed_texts_to_normalized_vectors_returns_l2_normalized_384_dim_vectors(monkeypatch):
    monkeypatch.setattr("rag.embedder.TextEmbedding", FakeTextEmbedding)

    vectors = embed_texts_to_normalized_vectors(["first text", "second text"])

    assert len(vectors) == 2
    for vector in vectors:
        assert len(vector) == _EMBEDDING_VECTOR_DIMENSIONS
        assert np.linalg.norm(np.asarray(vector, dtype=np.float32)) == pytest.approx(1.0)

    # index 0 vector: [0.6, 0.8, 0, ...]
    assert vectors[0][0] == pytest.approx(0.6)
    assert vectors[0][1] == pytest.approx(0.8)


def test_embed_endpoint_returns_exact_contract_with_mocked_text_embedding(monkeypatch):
    monkeypatch.setattr("rag.embedder.TextEmbedding", FakeTextEmbedding)

    http_response = client.post(
        "/api/v1/nutrition/embed",
        json=_build_valid_embed_payload(["white rice (grains-bakery)", "Mediterranean Quinoa Bowl"]),
    )

    assert http_response.status_code == 200
    body = http_response.json()
    assert body["model"] == EMBEDDING_MODEL_NAME
    assert body["dimensions"] == EMBEDDING_DIMENSIONS
    assert len(body["embeddings"]) == 2
    for embedding in body["embeddings"]:
        assert len(embedding) == _EMBEDDING_VECTOR_DIMENSIONS


@pytest.mark.parametrize(
    "invalid_payload",
    [
        {"texts": []},
        {"texts": [""]},
        {"texts": ["   "]},
        {"texts": [f"text-{index}" for index in range(129)]},
        {"texts": ["x" * 4001]},
        {},
    ],
)
def test_embed_endpoint_rejects_invalid_batches_with_422(invalid_payload):
    http_response = client.post("/api/v1/nutrition/embed", json=invalid_payload)
    assert http_response.status_code == 422


def test_embed_endpoint_returns_500_when_embedding_generation_fails(monkeypatch):
    def _raise_embedding_failure(texts: list[str]) -> list[list[float]]:
        raise RuntimeError("simulated ONNX runtime failure")

    monkeypatch.setattr("main.embed_texts_to_normalized_vectors", _raise_embedding_failure)

    http_response = client.post(
        "/api/v1/nutrition/embed",
        json=_build_valid_embed_payload(["a valid text"]),
    )

    assert http_response.status_code == 500
    assert http_response.json() == {"error": "Embedding generation failed"}
