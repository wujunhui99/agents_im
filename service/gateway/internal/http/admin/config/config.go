// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	// AdminRPC：admin-api 改纯 BFF 后，所有 DB 访问都走 admin-rpc（admin 域唯一碰 DB 的服务）。
	AdminRPC zrpc.RpcClientConf
	// UserRPC / AuthRPC：BFF 编排「创建测试账户」——user-rpc 建号（type=test），
	// auth-rpc 设登录凭据；跨域写不进 admin-rpc。
	UserRPC zrpc.RpcClientConf
	AuthRPC zrpc.RpcClientConf
	// AdminBootstrap：admin-api 启动时幂等确保后台管理员账号和首次登录凭据（#663：本域属主）。
	// #664：不标 optional，让 go-zero 在 yaml 缺整块时仍下钻填子字段 tag 默认值（env 裸名覆盖）。
	AdminBootstrap AdminBootstrapConfig
}
