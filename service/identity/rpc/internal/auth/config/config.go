// Package config 定义 identity-rpc 内 auth 域的配置。
// 只声明 auth 域实际使用的字段，由 internal/config 聚合后注入；不再单独加载
// yaml，也不再嵌入 zrpc.RpcServerConf（端口与 Telemetry 属于进程级配置）。
package config

import (
	commonconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	// TokenAuth 用于签发/校验 JWT 与计算会话过期时间。
	TokenAuth commonconfig.JWTAuthConfig
	// SessionMaxPerUser bounds the retained login sessions per account. New
	// logins evict the oldest session once the bound is exceeded; the session
	// being created is never evicted. 0 falls back to the store default (20).
	SessionMaxPerUser int `json:",default=20"`
	// auth 域仅 Postgres 持久化（退役 internal/auth 后无 memory 路径）。
	DataSource string
	// SessionRedis (not "Redis") avoids colliding with zrpc.RpcServerConf.Redis
	// (redis.RedisKeyConf) in the aggregate config, which go-zero would otherwise
	// populate from this block and reject for a missing required Host. Holds the
	// active-session store conn.
	SessionRedis commonconfig.RedisConfig `json:",optional"`
	// ResourceRPC 用于注册验证码邮件（mail 域）。（tracing 用 go-zero 自带 Telemetry。）
	ResourceRPC zrpc.RpcClientConf `json:",optional"`
	// UserRPC：auth 注册/登录读用户资料经 user.v1.User（#551，脱 internal/logic.UserLogic）。
	// 合并进 identity-rpc 后仍指向本进程监听端口。
	UserRPC zrpc.RpcClientConf `json:",optional"`
}
