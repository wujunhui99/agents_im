// Package config is the api-gateway (edge gateway) configuration.
//
// api-gateway owns only edge concerns: routing, JWT/jti authentication,
// rate limiting, timeouts, access logging and probes. Domain HTTP handlers live
// in their owning domain services and are reached through the proxy table.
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

	// RoutesFile is the edge route-table YAML. GATEWAY_ROUTES_FILE wins when set;
	// otherwise this value, then /config/routes.yaml (the K8s ConfigMap mount).
	RoutesFile string `json:",optional"`

	// Auth / Redis back the shared JWT + jti session validation.
	Auth  appconfig.JWTAuthConfig
	Redis appconfig.RedisConfig `json:",optional"`

	// SessionCache is the process-local positive jti cache (see pkg/gateway).
	SessionCache gateway.SessionCacheConfig

	// Readiness controls the real dependency checks behind GET /readyz.
	Readiness ReadinessConfig `json:",optional"`

	// Tracing is driven by AGENTS_IM_* env injected by the ConfigMap.
	Tracing observability.TracingConfig `json:",optional"`

	// Domains maps logical domain names to their internal HTTP base URLs
	// (for example auth: http://auth:8089).
	Domains map[string]string `json:",optional"`

	// AdminRPC is used only for route-role checks (edge authz); the gateway no
	// longer proxies business RPCs itself.
	AdminRPC zrpc.RpcClientConf `json:",optional"`
}

// ReadinessConfig tunes the /readyz dependency probe.
type ReadinessConfig struct {
	TimeoutMillis int `json:",default=400"`

	// OptionalDependencies names domain/redis checks whose failure is reported
	// but does not turn the report into 503.
	OptionalDependencies []string `json:",optional"`
}
