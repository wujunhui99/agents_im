// Package config 定义 identity-rpc 的聚合配置：一个进程同时承载 user 与 auth 两个
// 业务域（各自保留独立的 config/logic/model/server/svc），共享同一个 gRPC 端口与
// Telemetry。字段来自原 user-rpc 与 auth-rpc 配置的并集，不新增占位项。
package config

import (
	commonconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	// DataSource 是两个域共用的 Postgres 连接串：accounts/profiles 与
	// auth_credentials/auth_email_verification_tokens 同库不同表（表结构不变）。
	DataSource string `json:",optional"`
	// TokenAuth 用于 auth 域签发/校验 JWT。
	TokenAuth commonconfig.JWTAuthConfig
	// SessionMaxPerUser bounds how many login sessions an account keeps. It is
	// read by the auth domain only; 0 falls back to the store default (20).
	SessionMaxPerUser int `json:",default=20"`
	// SessionRedis (not "Redis") avoids colliding with zrpc.RpcServerConf.Redis
	// (redis.RedisKeyConf), which go-zero would otherwise populate from this block
	// and reject for a missing required Host. Holds auth 域的活跃会话存储连接。
	SessionRedis commonconfig.RedisConfig `json:",optional"`
	// ResourceRPC 是 resource-rpc 客户端：user 域校验头像 media，auth 域发送
	// 注册验证码邮件（#533 起经 resource-rpc 的 media / mail 服务，不再直读数据表）。
	ResourceRPC zrpc.RpcClientConf
	// UserRPC 保留给 auth 域读取用户资料（auth 注册/登录控制流耦合，见 #551）。
	// 合并后指向本进程监听端口，仍走 user.v1.User 契约。
	UserRPC zrpc.RpcClientConf `json:",optional"`
	// tracing 用 go-zero 自带 Telemetry（ServiceConf 内，由 yaml 配置），不再用 pkg/observability。
}
