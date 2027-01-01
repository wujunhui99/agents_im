# syntax=docker/dockerfile:1.7
#
# PR Go test recipe. The Woodpecker go-tests step only runs buildctl; the
# selector and go test execute in buildkitd and use BuildKit cache mounts.
# The PR cache IDs are kept separate from the backend image build cache IDs so
# untrusted pull-request code cannot write into the cache used by main builds.
FROM golang:1.25-bookworm AS go-test
WORKDIR /src
RUN apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends python3 \
    && rm -rf /var/lib/apt/lists/*
ENV GOPROXY=https://goproxy.cn,direct \
    GOSUMDB=sum.golang.google.cn \
    GOMAXPROCS=2
ARG CI_PIPELINE_FILES
COPY go.mod go.sum ./
RUN --mount=type=cache,id=pr-gomod,target=/go/pkg/mod go mod download
COPY . .
# scripts/ci/pr-go-tests.py reads CI_PIPELINE_FILES (the JSON changed-file
# list from Woodpecker) and falls back to the full suite when it is empty.
RUN --mount=type=cache,id=pr-gomod,target=/go/pkg/mod \
    --mount=type=cache,id=pr-gobuild,target=/root/.cache/go-build \
    env -u OTEL_TRACES_EXPORTER \
        -u OTEL_EXPORTER_OTLP_TRACES_ENDPOINT \
        -u OTEL_EXPORTER_OTLP_TRACES_PROTOCOL \
        -u OTEL_EXPORTER_OTLP_ENDPOINT \
        -u AGENTS_IM_OTLP_ENDPOINT \
    python3 scripts/ci/pr-go-tests.py \
    && touch /tmp/pr-go-tests-ok

FROM scratch AS go-test-result
COPY --from=go-test /tmp/pr-go-tests-ok /pr-go-tests-ok
