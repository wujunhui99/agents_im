package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	// msg-rpc 数据层走 goctl model（Postgres-only），不再支持 memory driver。
	// tracing 用 go-zero 自带 Telemetry（在 RpcServerConf.ServiceConf 内，由 yaml 配置）。
	DataSource string `json:",optional"`

	// ResourceRPC：SendMessage 写路径的图片/文件附件校验经属主 media-rpc
	// （#533，脱 internal/mediavalidate 直读 media_objects）。
	ResourceRPC zrpc.RpcClientConf `json:",optional"`

	// GroupsRPC：群成员鉴权（读访问控制 + SendMessage 写路径群成员解析）经属主
	// groups-rpc ListMembers（#617，脱 internal GroupsLogic 直读；单向叶子调用，不成环）。
	GroupsRPC zrpc.RpcClientConf `json:",optional"`

	// Gateway 是进程内投递管道的下行推送目标（target-architecture-v2 §5.2）：
	// worker 调 gateway.v1.GatewayService/BatchPushOneMsg，headless Service 全实例广播。
	// 缺失时启动失败（失败优先）；env MESSAGES_GATEWAY_TARGET 可覆盖。
	Gateway GatewayConfig `json:",optional"`

	// Pipeline 是进程内异步投递管道参数；零值走 pipeline 包默认值（4096/8/2s/10s）。
	Pipeline PipelineConfig `json:",optional"`

	// Snowflake 配置 message_id 雪花生成器的机器位（EPIC #527 §0：多副本同毫秒不碰撞）。
	Snowflake SnowflakeConfig `json:",optional"`
}

// GatewayConfig 配置 gateway 下行推送客户端（target-architecture-v2 §5.2）。
type GatewayConfig struct {
	// Target 是 gateway 的下行推送 gRPC 入口：单个 host:port（k8s headless Service，
	// DNS A 记录列出每个实例）或逗号分隔的 host:port 列表。
	Target string `json:",optional"`
	// RefreshSeconds 是重新解析 DNS / 收敛连接的周期（默认 30s）。
	RefreshSeconds int `json:",optional"`
	// DialTimeoutSeconds 是单实例建连超时（默认 5s）。
	DialTimeoutSeconds int `json:",optional"`
	// PushTimeoutSeconds 是单次 BatchPushOneMsg 超时（默认 5s）。
	PushTimeoutSeconds int `json:",optional"`
}

// PipelineConfig 配置进程内投递管道；容量/worker 数可用 MESSAGES_PIPELINE_BUFFER /
// MESSAGES_PIPELINE_WORKERS 覆盖（target-architecture-v2 §8）。
type PipelineConfig struct {
	Buffer               int `json:",optional"`
	Workers              int `json:",optional"`
	EnqueueTimeoutMillis int `json:",optional"`
	DrainTimeoutMillis   int `json:",optional"`
}

// SnowflakeConfig 配置 message_id 的 RoutedFlake 生成器。msg HintBits=1（中段最高位单/群区分）。
type SnowflakeConfig struct {
	// MachineBits 是机器号位宽（中段 12 位的低端）；0 时 svc 取默认值。
	MachineBits uint `json:",optional"`
	// MachineID 是本实例机器号。运行期优先用 idgen.ResolveMachineID()（env
	// AGENTS_IM_SNOWFLAKE_MACHINE_ID 或 StatefulSet pod ordinal）；解析不到时回退到本值
	// （默认 0，适用单副本 Deployment）。多副本必须经 env/ordinal 注入唯一机器号。
	MachineID int64 `json:",optional"`
}
