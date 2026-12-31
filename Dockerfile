# Production CI trigger: main deploy workflow.
# Builds one backend service per image (--build-arg SERVICE=<name>) using the
# registry in scripts/services.json. Public HTTP APIs are same-origin: /c/<domain>
# for humans and /agent/<domain> for agents.
# syntax=docker/dockerfile:1.7
FROM golang:1.25-alpine AS backend-builder
WORKDIR /src
# This CI host cannot reach dl-cdn.alpinelinux.org or proxy.golang.org.
# Build-only mirrors keep cold builds working; the runtime stages are unchanged.
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.aliyun.com#g' /etc/apk/repositories \
    && apk add --no-cache git python3
ENV GOPROXY=https://goproxy.cn,direct \
    GOSUMDB=sum.golang.google.cn
COPY go.mod go.sum ./
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod go mod download
COPY . .
ARG SERVICE
RUN test -n "$SERVICE"
# Build only the detector-selected service for this image. The package mapping
# stays in scripts/services.json so Docker, local tooling, and deploy selection
# share one service registry.
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build <<'EOF'
set -eu
pkg="$(python3 - "$SERVICE" <<'PY'
import json
import sys
from pathlib import Path

registry = json.loads(Path("scripts/services.json").read_text())
for service in registry["backend"]:
    if service["name"] == sys.argv[1]:
        print(service["package"])
        break
else:
    raise SystemExit(f"unknown backend service: {sys.argv[1]}")
PY
)"
echo "building ${SERVICE} from ${pkg}"
CGO_ENABLED=0 GOOS=linux go build -tags no_k8s -trimpath -ldflags='-s -w' -o /out/service "${pkg}"
EOF

FROM alpine:3.22 AS backend
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.aliyun.com#g' /etc/apk/repositories \
    && apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=backend-builder /out/service /app/service
COPY etc /app/etc
EXPOSE 8080 8081 8082 8083 8084 8085 8086 8088 8089 8090 8091 8092 8788 9090 9091 9092 9093 9094 9095 9097 9098 9099 9100
ENTRYPOINT ["/app/service"]

FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package*.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web ./
ARG VITE_API_BASE_URL=
ENV VITE_API_BASE_URL=$VITE_API_BASE_URL
ARG WEB_ASSET_BASE=/
ENV WEB_ASSET_BASE=$WEB_ASSET_BASE
RUN npm run build

FROM node:22-alpine AS mail-web-builder
WORKDIR /src/mail-web
COPY mail-web/package*.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY mail-web ./
ARG VITE_API_BASE_URL=
ENV VITE_API_BASE_URL=$VITE_API_BASE_URL
RUN npm run build

FROM node:22-alpine AS console-web-builder
WORKDIR /src/console-web
COPY console-web/package*.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY console-web ./
ARG VITE_API_BASE_URL=
ENV VITE_API_BASE_URL=$VITE_API_BASE_URL
RUN npm run build

FROM nginx:1.29-alpine AS web
COPY deploy/web/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=web-builder /src/web/dist /usr/share/nginx/html
COPY --from=mail-web-builder /src/mail-web/dist /usr/share/nginx/mail
COPY --from=console-web-builder /src/console-web/dist /usr/share/nginx/console
EXPOSE 80
