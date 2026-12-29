# abox Hindsight image.
#
# The upstream slim image ships ONNX Runtime but not the `transformers`
# tokenizer package that the in-process ONNX embedding and reranker providers
# require. This thin layer adds only that package; it keeps the image at about
# 2.1 GB instead of the ~3.8 GB full image and avoids PyTorch entirely.
#
# The maintainer publishes it as ghcr.io/taseenb/abox-hindsight. Installers pull the
# published image; they do not build it and do not need PyPI access.
#
# The base image is pinned here by its digest. requirements.txt pins every added package by its sha256.
ARG HINDSIGHT_BASE_IMAGE=ghcr.io/vectorize-io/hindsight:1.2.3-slim@sha256:411820087fd3a34fa71ecbc9ca049d1f38cec0426148c801b886c07d580703d5
FROM ${HINDSIGHT_BASE_IMAGE}

# Connect the published package to this repository and replace the upstream
# labels inherited from the base image. GitHub reads the source annotation to
# link ghcr.io/<owner>/abox-hindsight to the abox repo.
ARG HINDSIGHT_IMAGE_VERSION=dev
LABEL org.opencontainers.image.source="https://github.com/taseenb/abox" \
      org.opencontainers.image.title="abox-hindsight" \
      org.opencontainers.image.description="Hindsight slim image with ONNX embeddings and reranker support for abox" \
      org.opencontainers.image.version="${HINDSIGHT_IMAGE_VERSION}"

USER root
COPY requirements.txt /tmp/requirements.txt
RUN uv pip install --python /app/api/.venv/bin/python --no-cache-dir \
      --require-hashes --only-binary :all: -r /tmp/requirements.txt \
    && rm /tmp/requirements.txt
USER hindsight
