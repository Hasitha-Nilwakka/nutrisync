"""Stateless Retrieval-Augmented Generation (RAG) embedding helpers for NutriSync Part 2.

Provides offline `fastembed` (`BAAI/bge-small-en-v1.5`, 384 dimensions) text embeddings per
ADR-0004, so `services/go-api` can backfill and query `pgvector` columns without any external
embedding API or network calls at runtime.
"""