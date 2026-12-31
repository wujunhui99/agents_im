package config

import (
	"github.com/zeromicro/go-zero/zrpc"

	adminhttpconfig "github.com/wujunhui99/agents_im/service/admin/internal/http/admin/config"
)

type Config struct {
	zrpc.RpcServerConf
	// HTTPPort is the admin domain HTTP API listen port (issue #792). The HTTP
	// face serves the moved admin BFF handlers behind pkg/domainhttp; the edge
	// api-gateway remains the only public ingress.
	HTTPPort int `json:",default=8096"`
	// admin 是 admin 域唯一碰 DB 的服务：feedback 是唯一自有表（admin goctl
	// model，#678）；其余跨域只读全部经属主 rpc（user/msg/friends），已脱顶层
	// internal/repository（#618）。agent 时代的 task_reports 已随功能下线删除。
	DataSource string `json:",optional"`
	// tracing 用 go-zero 自带 Telemetry（ServiceConf 内，由 yaml 配置），不再用 pkg/observability。

	// UserRPC：跨域账号只读(用户详情/搜索/计数)经属主 user-rpc
	// （gate #550，脱 internal/repository accountRepo 的 avatar string scan）。
	UserRPC zrpc.RpcClientConf `json:",optional"`
	// MsgRPC：会话消息只读(会话消息列表/用户会话)经属主 messages gRPC
	// （#618，脱 internal/repository AdminMessageRepository）。
	MsgRPC zrpc.RpcClientConf `json:",optional"`
	// FriendsRPC：好友关系只读经属主 friends-rpc gRPC（#618，脱 internal/repository FriendshipRepository）。
	FriendsRPC zrpc.RpcClientConf `json:",optional"`
	// AdminRPC：admin BFF HTTP handler 访问本域 admin gRPC（自身监听地址）。
	AdminRPC zrpc.RpcClientConf `json:",optional"`
	// AuthRPC：admin bootstrap 通过 identity auth gRPC 幂等设置管理员密码凭据。
	AuthRPC zrpc.RpcClientConf `json:",optional"`
	// AdminBootstrap：admin HTTP 服务启动时幂等确保后台管理员账号（沿用原 BFF 行为）。
	AdminBootstrap adminhttpconfig.AdminBootstrapConfig
}
