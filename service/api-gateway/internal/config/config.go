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
}
