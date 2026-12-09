# UAT-only image recipe for social-rpc when the root multi-stage Dockerfile's
# full-repo context is not available. It packages a locally cross-built
# linux/amd64 binary:
#
#   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags no_k8s \
#     -trimpath -ldflags='-s -w' -o /tmp/social-rpc-image/service ./service/social/rpc
#   cp deploy/k8s/uat/social-rpc.Dockerfile /tmp/social-rpc-image/Dockerfile
#
# The runtime config is mounted from the `agents-im-etc-uat` ConfigMap at
# /config/social-rpc.yaml, exactly like the normal deployment.
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY service /app/service
EXPOSE 9092
ENTRYPOINT ["/app/service"]
