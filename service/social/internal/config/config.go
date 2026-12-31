// Package config 定义 social 的聚合配置：一个进程同时承载 friends 与 groups 两个
// 业务域（各自保留独立的 config/logic/model/server/svc），共享同一个 gRPC 端口与 Telemetry。
package config

import (
	friendsconfig "github.com/wujunhui99/agents_im/service/social/internal/http/friends/config"
	groupsconfig "github.com/wujunhui99/agents_im/service/social/internal/http/groups/config"
	organizationsconfig "github.com/wujunhui99/agents_im/service/social/internal/http/organizations/config"
	organizationconfig "github.com/wujunhui99/agents_im/service/social/internal/organizations/config"
	"github.com/zeromicro/go-zero/zrpc"
)

// DefaultHTTPPort 是领域 HTTP API（friends/groups/organizations BFF handler）的默认监听端口。
const DefaultHTTPPort = 8093

type Config struct {
	zrpc.RpcServerConf
	// DataSource 是两个域共用的 Postgres 连接串：friendships 与 groups/group_members
	// 同库不同表（表结构不变）。数据层走 goctl model，不再支持 memory driver。
	DataSource string `json:",optional"`
	// 目前 friends / groups 都没有领域专属的 Redis 或开关（鉴权与限流在 BFF/中间件层完成），
	// 因此聚合配置只保留共享字段。若后续某个域新增专属配置，在该域的 domain config 中加字段，
	// 由 internal/svc 从本结构注入，避免 yaml 顶层字段分叉。
	// Organization 是组织子域专属配置（默认成员上限 / 硬顶）；不配置时使用
	// 200 / 1000 的默认值。
	Organization organizationconfig.Config `json:",optional"`
	// HTTPPort 是本进程暴露领域 HTTP API 的端口（0 表示默认 8093）。
	HTTPPort int `json:",default=8093"`
	// Friends / Groups / Organizations 是迁入本进程的 BFF handler 所需的
	// 领域 gRPC 与 identity 客户端配置（结构沿用 api-gateway 的同名配置）。
	Friends       friendsconfig.Config       `json:",optional"`
	Groups        groupsconfig.Config        `json:",optional"`
	Organizations organizationsconfig.Config `json:",optional"`
	// tracing 用 go-zero 自带 Telemetry（ServiceConf 内，由 yaml 配置），不用 pkg/observability。
}
