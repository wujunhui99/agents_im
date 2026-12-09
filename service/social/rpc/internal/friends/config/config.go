package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	// friends-rpc 已转为 Postgres-only，数据层走 goctl model（service/social/rpc/internal/friends/model），
	// 不再支持 memory driver，也不再依赖顶层 internal/repository。
	DataSource string `json:",optional"`
	// FriendRequestLimitPerHour caps how many new/updated friend-request rows one
	// account may create per rolling hour. Zero uses the 20/hour default; this is
	// the anti-directory-scan guard for Agent accounts.
	FriendRequestLimitPerHour int `json:",optional"`
	// tracing 用 go-zero 自带 Telemetry（ServiceConf 内，由 yaml 配置），不再用 pkg/observability。
}
