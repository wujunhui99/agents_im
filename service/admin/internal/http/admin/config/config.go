// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	// DataSource reads the admin signup-attribution/funnel read model
	// (accounts + account_signup_attribution + agent_owners + messages + mail).
	DataSource string
	// AdminRPC：admin-api 改纯 BFF 后，所有 DB 访问都走 admin（admin 域唯一碰 DB 的服务）。
	AdminRPC zrpc.RpcClientConf
	// UserRPC：BFF 编排「创建测试账户」——仅 user-rpc 建号（type=test），
	// 人类密码登录移除后不再调用 auth-rpc 写密码凭据。
	UserRPC zrpc.RpcClientConf
	// AuthRPC：保留给 gateway readiness 检查 identity 依赖；admin 不再用它写凭据。
	AuthRPC zrpc.RpcClientConf
	// AdminBootstrap：admin-api 启动时幂等确保后台管理员账号（不再写密码凭据，#729）。
	// #664：不标 optional，让 go-zero 在 yaml 缺整块时仍下钻填子字段 tag 默认值（env 裸名覆盖）。
	AdminBootstrap AdminBootstrapConfig
}
