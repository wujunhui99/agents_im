// Package config 是 gateway 单一进程的聚合配置。
//
// 合并后一个进程同时承载三张面：
//   - HTTP（RestConf.Host:RestConf.Port，8080）：原 apigateway 的全部域路由；
//   - WebSocket（RestConf.Host:WSPort，8084）：/ws 升级、连接表、presence、内部下行；
//   - 下行推送 gRPC（GatewayGRPC.ListenOn，9101）：gateway.v1.GatewayService。
//
// 鉴权与 Redis 在顶层共享：HTTP 中间件与 WS 握手使用同一份 Auth 与同一个 Redis
// 会话存储（见 internal/auth）。各 HTTP 域只保留自己的下游 RPC 客户端配置。
package config

import (
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
	adminconfig "github.com/wujunhui99/agents_im/service/gateway/internal/http/admin/config"
	authconfig "github.com/wujunhui99/agents_im/service/gateway/internal/http/auth/config"
	friendsconfig "github.com/wujunhui99/agents_im/service/gateway/internal/http/friends/config"
	groupsconfig "github.com/wujunhui99/agents_im/service/gateway/internal/http/groups/config"
	mediaconfig "github.com/wujunhui99/agents_im/service/gateway/internal/http/media/config"
	msgconfig "github.com/wujunhui99/agents_im/service/gateway/internal/http/msg/config"
	userconfig "github.com/wujunhui99/agents_im/service/gateway/internal/http/user/config"
)

type Config struct {
	rest.RestConf

	// WSPort 是 WebSocket 面（含 /healthz /readyz /metrics 与内部下行路由）的监听端口，
	// 与原 msggateway 的 8084 对齐；Host 复用 RestConf.Host。
	WSPort int `json:",default=8084"`

	// RoutesFile 是 HTTP 路由表 YAML。缺省读环境变量 GATEWAY_ROUTES_FILE，
	// 仍为空时用 /config/routes.yaml（K8s ConfigMap agents-im-routes 的挂载点）。
	// 相对路径按 -f 传入的配置文件所在目录解析，便于本地 go run。
	RoutesFile string `json:",optional"`

	// Auth / Redis 由 HTTP 与 WS 共享：一套 JWT 校验 + 一个 Redis 会话存储。
	Auth  appconfig.JWTAuthConfig
	Redis appconfig.RedisConfig `json:",optional"`

	// SessionCache 是 jti 活跃会话校验的进程内正向缓存（issue #704 perf round2）。
	// 只缓存校验通过的结果；TTL 内登出/踢人可能延迟生效，详见
	// service/gateway/internal/auth/session_cache.go 与 docs/qa/msg-write-optimization.md §18。
	SessionCache SessionCacheConfig

	// Tracing 由 ConfigMap 注入的 AGENTS_IM_* 环境变量驱动，yaml 可不带 Tracing 块。
	Tracing observability.TracingConfig `json:",optional"`

	// WS / 下行链路配置。
	Presence    appconfig.PresenceConfig
	MsgRPC      zrpc.RpcClientConf
	GatewayWS   GatewayWSConfig
	GatewayGRPC GatewayGRPCConfig

	// HTTP 域配置（下游 RPC 客户端）。
	User    userconfig.Config
	AuthAPI authconfig.Config
	Friends friendsconfig.Config
	Groups  groupsconfig.Config
	Msg     msgconfig.Config
	Admin   adminconfig.Config
	Media   mediaconfig.Config
}

// SessionCacheConfig 配置 gateway 的 jti 会话校验缓存。
// 两个字段都可被 env 覆盖（conf.UseEnv()），TTLMillis=0 关闭缓存（回滚开关）。
type SessionCacheConfig struct {
	// TTLMillis 是正向校验结果的最大复用窗口；默认 2000ms，上限 3000ms，
	// 0/负值关闭缓存（每次请求都回源 Redis）。
	TTLMillis int `json:",default=2000,env=GATEWAY_SESSION_CACHE_TTL_MS"`
	// MaxEntries 是缓存条目上限（LRU），默认 20000；<=0 用默认值。
	MaxEntries int `json:",default=20000,env=GATEWAY_SESSION_CACHE_MAX_ENTRIES"`
}
