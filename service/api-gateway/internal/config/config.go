// Package config is the api-gateway (REST BFF) configuration.
//
// The process owns only the HTTP API face (port 8080): the seven domain BFFs,
// the config-driven route table, JWT middleware, CORS, rate limiting and error
// mapping. It is stateless apart from the Redis session store (jti) and can run
// with multiple replicas.
//
// WebSocket, presence and the downstream-push gRPC surface live in the separate
// msg-gateway service and are intentionally absent here.
package config

import (
	"github.com/zeromicro/go-zero/rest"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/gateway"
	"github.com/wujunhui99/agents_im/pkg/observability"
	adminconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/config"
	authconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/config"
	friendsconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/config"
	groupsconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/config"
	mediaconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/media/config"
	momentsconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/config"
	msgconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/config"
	organizationsconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/config"
	userconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/config"
)

type Config struct {
	rest.RestConf

	// RoutesFile is the HTTP route-table YAML. GATEWAY_ROUTES_FILE wins when set;
	// otherwise this value, then /config/routes.yaml (the K8s ConfigMap mount).
	// Relative paths resolve against the -f config file so local go run works.
	RoutesFile string `json:",optional"`

	// Auth / Redis back the shared JWT + jti session validation. HTTP middleware
	// only; the WS handshake in msg-gateway uses the same secret/Redis semantics.
	Auth  appconfig.JWTAuthConfig
	Redis appconfig.RedisConfig `json:",optional"`

	// SessionCache is the process-local positive jti cache (see pkg/gateway).
	SessionCache gateway.SessionCacheConfig

	// Readiness controls the real dependency checks behind GET /readyz.
	Readiness ReadinessConfig `json:",optional"`

	// Tracing is driven by AGENTS_IM_* env injected by the ConfigMap.
	Tracing observability.TracingConfig `json:",optional"`

	// HTTP domain configs (downstream RPC clients).
	User          userconfig.Config
	AuthAPI       authconfig.Config
	Friends       friendsconfig.Config
	Groups        groupsconfig.Config
	Organizations organizationsconfig.Config
	Msg           msgconfig.Config
	Admin         adminconfig.Config
	Media         mediaconfig.Config
	// Moments is the「朋友动态」BFF (moments.v1 + user profile + media presign).
	Moments momentsconfig.Config
}

// ReadinessConfig tunes the /readyz dependency probe (issue #704 L6).
//
// The gateway never owns PostgreSQL, so readiness only probes what the process
// actually uses: one TCP dial per distinct downstream RPC address plus a Redis
// PING for the jti session store. Dial/ping attempts run concurrently and are
// capped by TimeoutMillis; /healthz stays a pure process-liveness probe.
type ReadinessConfig struct {
	// TimeoutMillis caps each TCP dial and the Redis PING (default 400ms).
	TimeoutMillis int `json:",default=400"`

	// OptionalDependencies names dependencies whose failure is reported in the
	// /readyz checks but does not turn the report into 503. Names are the
	// logical domains used in the check names: identity, social, messages,
	// admin, resource, redis. Everything not listed here is required.
	OptionalDependencies []string `json:",optional"`
}
