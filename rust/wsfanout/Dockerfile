# syntax=docker/dockerfile:1.7
#
# Build from the repository root:
#   docker build -f rust/wsfanout/Dockerfile -t agents-im/wsfanout:dev .
#
# The runtime stage is distroless: no shell, no package manager, runs as the
# non-root user. The binary is dynamically linked against glibc, which
# cc-debian12 provides.
FROM rust:1.88-bookworm AS builder

WORKDIR /src
ENV CARGO_REGISTRIES_CRATES_IO_PROTOCOL=sparse
RUN mkdir -p /usr/local/cargo && printf '[source.crates-io]\nreplace-with = "rsproxy"\n[source.rsproxy]\nregistry = "sparse+https://rsproxy.cn/index/"\n' > /usr/local/cargo/config.toml
RUN sed -i 's|deb.debian.org|mirrors.cloud.tencent.com|g; s|security.debian.org|mirrors.cloud.tencent.com|g' /etc/apt/sources.list.d/debian.sources 2>/dev/null || true
RUN apt-get update \
    && apt-get install -y --no-install-recommends protobuf-compiler \
    && rm -rf /var/lib/apt/lists/*

COPY rust/wsfanout/Cargo.toml rust/wsfanout/Cargo.lock ./
COPY rust/wsfanout/build.rs ./
COPY rust/wsfanout/proto ./proto
COPY rust/wsfanout/src ./src

RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/src/target \
    cargo build --release --locked --bin wsfanout \
    && cp target/release/wsfanout /usr/local/bin/wsfanout

FROM debian:bookworm-slim

LABEL org.opencontainers.image.title="agents-im wsfanout" \
      org.opencontainers.image.description="Rust WebSocket fanout + client command proxy (Phase 1 + Phase A)" \
      org.opencontainers.image.source="https://github.com/wujunhui99/agents_im"

COPY --from=builder /usr/local/bin/wsfanout /usr/local/bin/wsfanout

USER 65532:65532

EXPOSE 8085 9102
ENTRYPOINT ["/usr/local/bin/wsfanout"]
