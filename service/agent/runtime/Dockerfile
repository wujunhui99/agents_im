# Build from a prebuilt linux/amd64 binary.
#
# The runtime is not in scripts/services.json (production deployments are out of
# scope for this UAT change), so it cannot use the root Dockerfile's
# SERVICE-selection stage. Build the binary and this image with:
#
#   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
#     go build -trimpath -ldflags='-s -w' -o /tmp/agent-runtime ./service/agent/runtime
#   cp service/agent/runtime/Dockerfile /tmp/agent-runtime.Dockerfile
#
# See deploy/k8s/agent-runtime-uat.yaml and docs/design-docs/agent-runtime-eino.md.
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY agent-runtime /app/service
EXPOSE 8095
ENTRYPOINT ["/app/service"]
