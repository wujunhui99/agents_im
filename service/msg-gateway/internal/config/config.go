// Package config is the msg-gateway (WebSocket / real-time gateway) configuration.
//
// The process owns the stateful real-time edge:
//   - WebSocket (RestConf.Host:RestConf.Port, 8084): /ws upgrade, connection
//     registry, presence heartbeat and the internal delivery/presence routes;
//   - downstream-push gRPC (GatewayGRPC.ListenOn, 9101):
//     gateway.v1.GatewayService consumed by messages via the headless Service.
//
// JWT and Redis are shared with api-gateway through pkg/gateway/auth so a login
// that rotates jti invalidates old HTTP requests and old WS connections alike.
// The HTTP BFF domain configs intentionally do not exist here.
package config

import (
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/gateway"
	"github.com/wujunhui99/agents_im/pkg/observability"
)

type Config struct {
	rest.RestConf

	// Auth / Redis back the WS handshake JWT + jti validation. The same Auth
	// block and Redis session store semantics are used by api-gateway.
	Auth  appconfig.JWTAuthConfig
	Redis appconfig.RedisConfig `json:",optional"`

	// SessionCache is the process-local positive jti cache (see pkg/gateway).
	SessionCache gateway.SessionCacheConfig

	// Tracing is driven by AGENTS_IM_* env injected by the ConfigMap.
	Tracing observability.TracingConfig `json:",optional"`

	// Presence is the connection heartbeat store (Redis in production).
	Presence appconfig.PresenceConfig

	// MsgRPC is the command/query backend used by the WS command proxy and the
	// pull/read paths.
	MsgRPC zrpc.RpcClientConf

	// GatewayWS / GatewayGRPC configure the real-time faces.
	GatewayWS   GatewayWSConfig
	GatewayGRPC GatewayGRPCConfig
}
