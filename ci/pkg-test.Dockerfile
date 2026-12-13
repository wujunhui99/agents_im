# syntax=docker/dockerfile:1.7
#
# Shared `pkg` test stage. The Woodpecker `shared` workflow builds this target
# through buildkitd so it reuses the daemon's persistent `gomod` / `gobuild`
# cache mounts (the same IDs as the backend image Dockerfile) instead of
# downloading 100+ modules and recompiling the dependency graph in a fresh
# container on every pipeline.
FROM golang:1.25-alpine AS pkg-test
WORKDIR /src
# This CI host cannot reach dl-cdn.alpinelinux.org; the build-only mirror keeps
# cold builds working.
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.aliyun.com#g' /etc/apk/repositories \
    && apk add --no-cache git
ENV GOPROXY=https://goproxy.cn,direct \
    GOSUMDB=sum.golang.google.cn \
    GOMAXPROCS=1
COPY go.mod go.sum ./
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod go mod download
COPY . .
# Keep the existing -p=1 / GOMAXPROCS=1 single-worker behavior; only the module
# and build caches become persistent.
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build \
    go test -p=1 ./pkg/... \
    && touch /tmp/pkg-test-ok

# Tiny exported stage so `--output type=local` writes one marker file instead
# of exporting the whole golang image filesystem.
FROM scratch AS pkg-test-result
COPY --from=pkg-test /tmp/pkg-test-ok /pkg-test-ok
