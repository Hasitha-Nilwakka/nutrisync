"""Offline text embeddings via fastembed (BAAI/bge-small-en-v1.5, 384 dimensions) — ADR-0004.

Exposes a thread-safe lazy singleton `TextEmbedding` model whose cache directory is resolved
from `FASTEMBED_CACHE_PATH` so Docker's `appuser` loads the pre-baked ONNX model with zero
network calls, plus L2-normalized float32 vector generation used consistently at seed and
query time (Slice 1B canonical embedding text format).
"""

import os
import threading

import numpy as np
from fastembed import TextEmbedding

EMBEDDING_MODEL_NAME: str = "BAAI/bge-small-en-v1.5"
EMBEDDING_DIMENSIONS: int = 384
DEFAULT_FASTEMBED_CACHE_PATH: str = "/app/.cache/fastembed"

_text_embedding_model_instance: TextEmbedding | None = None
_text_embedding_model_lock = threading.Lock()


def resolve_fastembed_cache_directory() -> str | None:
    """Return the configured FASTEMBED_CACHE_PATH, or None to use fastembed's own default."""
    raw_cache_path = os.environ.get("FASTEMBED_CACHE_PATH", "").strip()
    return raw_cache_path if raw_cache_path else None


def get_text_embedding_model() -> TextEmbedding:
    """Lazily construct and return the process-wide singleton TextEmbedding model (thread-safe)."""
    global _text_embedding_model_instance
    if _text_embedding_model_instance is None:
        with _text_embedding_model_lock:
            if _text_embedding_model_instance is None:
                cache_directory = resolve_fastembed_cache_directory()
                if cache_directory:
                    _text_embedding_model_instance = TextEmbedding(
                        model_name=EMBEDDING_MODEL_NAME,
                        cache_dir=cache_directory,
                    )
                else:
                    _text_embedding_model_instance = TextEmbedding(
                        model_name=EMBEDDING_MODEL_NAME,
                    )
    return _text_embedding_model_instance


def embed_texts_to_normalized_vectors(texts: list[str]) -> list[list[float]]:
    """Embed a batch of texts and return L2-normalized 384-dimension float32 vectors."""
    embedding_model = get_text_embedding_model()
    normalized_vectors: list[list[float]] = []
    for raw_vector in embedding_model.embed(texts):
        numpy_vector = np.asarray(raw_vector, dtype=np.float32)
        vector_norm = float(np.linalg.norm(numpy_vector))
        if vector_norm > 0.0:
            numpy_vector = numpy_vector / vector_norm
        normalized_vectors.append(numpy_vector.tolist())
    return normalized_vectors
