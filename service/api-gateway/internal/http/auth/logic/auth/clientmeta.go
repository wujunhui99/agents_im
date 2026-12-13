package auth

import (
	"context"
	"net"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/useragent"

	"google.golang.org/grpc/metadata"
)

type clientIPKey struct{}

type clientUserAgentKey struct{}

// WithClientIP 把客户端 IP 放进 context，供 RPC 做限流/审计。只能由 handler
// 从 HTTP 连接信息写入，不能来自请求体，避免客户端伪造。
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPKey{}, strings.TrimSpace(ip))
}

// WithClientUserAgent records the browser User-Agent for the login session
// record. The value is also appended as outgoing gRPC metadata so identity-rpc /
// oauth can derive the display device label when they create the session. It is
// never read from the request body, so a caller cannot spoof it through JSON.
func WithClientUserAgent(ctx context.Context, userAgent string) context.Context {
	userAgent = useragent.RawUserAgent(userAgent)
	ctx = context.WithValue(ctx, clientUserAgentKey{}, userAgent)
	if userAgent != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, useragent.MetadataKey, userAgent)
	}
	return ctx
}

func clientIP(ctx context.Context) string {
	if v, ok := ctx.Value(clientIPKey{}).(string); ok {
		return v
	}
	return ""
}

func clientUserAgent(ctx context.Context) string {
	if v, ok := ctx.Value(clientUserAgentKey{}).(string); ok {
		return v
	}
	return ""
}

// ClientMeta injects both the connection IP and the User-Agent. Every login
// handler uses it so the device list shows where the session came from.
func ClientMeta(r *http.Request) context.Context {
	if r == nil {
		return context.Background()
	}
	return WithClientUserAgent(WithClientIP(r.Context(), RequestClientIP(r)), r.UserAgent())
}

// defaultDevice maps the User-Agent to a coarse platform token when the client
// did not send one. The JWT `device_type` claim therefore stops collapsing every
// browser login into the same empty/"web" bucket while staying free of the raw
// header.
func defaultDevice(requested, userAgent string) string {
	if trimmed := strings.TrimSpace(requested); trimmed != "" {
		return trimmed
	}
	return useragent.Platform(userAgent)
}

// RequestClientIP 优先取 ingress 追加的 X-Forwarded-For 第一跳，否则用连接地址。
func RequestClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); forwarded != "" {
		first, _, _ := strings.Cut(forwarded, ",")
		return strings.TrimSpace(first)
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}
