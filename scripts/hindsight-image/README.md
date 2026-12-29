# The image of the Memory extension

The recipe of `ghcr.io/taseenb/abox/hindsight`, the image that Memory runs. Nothing here goes to a box: a box only pulls the published
image, which `extensions/hindsight/extension.json` pins by its digest. It never builds one and never needs PyPI.

- `Dockerfile`: the upstream slim image of [Hindsight](https://github.com/vectorize-io/hindsight), pinned by its digest, plus the
  `transformers` package. The tokenizer in it is what the ONNX embedding and reranking need. The slim image brings ONNX Runtime but not
  this package, and the full image is 3.8 GB with PyTorch, against about 2.1 GB here.
- `requirements.txt`: `transformers` and all that it needs, each file pinned by its sha256.

To build it for your own machine:

```sh
docker build -t abox-hindsight scripts/hindsight-image
```

The maintainer publishes it for amd64 and arm64 as `VERSION-slim-onnx`, with the version of Hindsight. For another version, change the
base in the Dockerfile's `ARG` line with its digest (`docker buildx imagetools inspect ghcr.io/vectorize-io/hindsight:VERSION-slim`), and check that
`requirements.txt` still agrees with Hindsight's lock.
