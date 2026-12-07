package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

// Config 让 moments 子域与 friends/groups 共用 social-rpc 进程的 DataSource；
// 不引入独立连接或额外配置。
type Config struct {
	zrpc.RpcServerConf
	// DataSource 与 social-rpc 顶层配置同一个 Postgres；moments/friendships 同库不同表。
	DataSource string `json:",optional"`
}
