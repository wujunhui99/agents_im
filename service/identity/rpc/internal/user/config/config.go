// Package config 定义 identity-rpc 内 user 域的配置。
// 只声明 user 域实际使用的字段，由 internal/config 聚合后注入；不再单独加载
// yaml，也不再嵌入 zrpc.RpcServerConf（端口与 Telemetry 属于进程级配置）。
package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	// user 域已转为 Postgres-only：accounts/profiles 数据层走 goctl model
	// （service/identity/rpc/internal/user/model），不再支持 memory driver。
	DataSource string `json:",optional"`
	// ResourceRPC 用于头像 media 校验（#533，取代 internal/mediavalidate 直读 media_objects）。
	ResourceRPC zrpc.RpcClientConf
	// AgentOwnerFreeQuota is the free owned-Agent limit per human (default 3).
	AgentOwnerFreeQuota int `json:",optional"`
}
