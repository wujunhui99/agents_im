# syntax=docker/dockerfile:1.7
# Build context: repository root (this Dockerfile depends on go.mod/go.sum and
# the generated creditv1 protobuf package). CI:
#   buildctl build --local context=. --opt filename=service/payment/Dockerfile
FROM golang:1.25-alpine AS builder
WORKDIR /src
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.aliyun.com#g' /etc/apk/repositories \
    && apk add --no-cache ca-certificates
ENV GOPROXY=https://goproxy.cn,direct \
    GOSUMDB=sum.golang.google.cn
COPY go.mod go.sum ./
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod go mod download
# Payment imports the repo-internal payment.v1 pb plus credit.v1 pb (the
# payment -> credit gRPC client). Keep the context small so stale web assets or
# node_modules never enter the builder cache key.
COPY service/payment ./service/payment
COPY service/credit/pb ./service/credit/pb
COPY pkg/health ./pkg/health
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -buildvcs=false -trimpath -ldflags='-s -w' -o /out/payment ./service/payment

FROM alpine:3.22
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.aliyun.com#g' /etc/apk/repositories \
    && apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/payment /app/payment
EXPOSE 8788 9095
USER 65532:65532
ENTRYPOINT ["/app/payment"]
