package svc

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/config"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/groupsrpc"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/msggateway/gatewayclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/zrpc"
)

// message_id 雪花中段（12 位）布局：msg HintBits=1，最高位（bit 21）单聊=1/群聊=0（100… vs 000…）；
// 机器号靠右（低 10 位，默认 1024 实例），bit 20 为保留间隙。扩副本调 Snowflake.MachineBits
// （机器号靠右收缩、不挪位）。见 pkg/idgen/routedflake.go 与 EPIC #527 §0。
const (
	msgHintBits           = 1
	msgHintSingle         = 1 // 单聊 hint（中段最高位置 1）
	msgHintGroup          = 0 // 群聊 hint（中段最高位置 0）
	defaultMsgMachineBits = 10
)

// MsgHintForChatType 返回 message_id 中段最高位的路由 hint：单聊=1，群聊=0（EPIC #527 §0，
// 供 media 等下游无需查库即可判出单/群）。
func MsgHintForChatType(chatType string) int {
	if chatType == model.ChatTypeSingle {
		return msgHintSingle
	}
	return msgHintGroup
}

type ServiceContext struct {
	Config config.Config

	// 消息域自有数据层（goctl model，脱 internal/repository）。
	Messages model.MessagesModel
	Threads  model.ConversationThreadsModel
	States   model.UserConversationStatesModel

	// MsgIDGen 发 message_id 雪花 bigint（EPIC #527 §0：HintBits=1 区分单/群，含机器位防同毫秒碰撞）。
	MsgIDGen *idgen.RoutedFlake

	// 跨域鉴权：群成员解析经属主 groups-rpc（#617）、附件校验经属主 media-rpc（#533）。
	// 均为单向叶子调用（msg-rpc → groups/media-rpc），不成环。
	Groups groupsrpc.GroupMemberLister
	Media  MessageMediaValidator
	// MediaURLs 批量签发消息附件 presigned URL（读路径，短 TTL；失败时消息不带 URL，
	// 客户端回退到单条下载端点）。
	MediaURLs MediaURLSigner

	// Gateway 是下行推送 gRPC 客户端（headless 全实例广播）；Pipeline 是同步持久化
	// 之后的进程内异步投递队列（target-architecture-v2 §5）。
	Gateway  *gatewayclient.Client
	Pipeline *pipeline.Pipeline
}

func NewServiceContext(c config.Config) *ServiceContext {
	conn := postgres.New(c.DataSource)

	msgIDGen, err := newMsgIDGenerator(c.Snowflake)
	if err != nil {
		log.Fatalf("build message id generator: %v", err)
	}

	// 群成员鉴权经属主 groups-rpc ListMembers（#617，脱 internal GroupsLogic 直读 groups 表；
	// 单向叶子调用，不成环）。
	if !hasRPCClientConfig(c.GroupsRPC) {
		log.Fatalf("msg-rpc requires groups rpc client config (GroupsRPC)")
	}
	groupsRPCClient, err := zrpc.NewClient(c.GroupsRPC)
	if err != nil {
		log.Fatalf("build groups rpc client: %v", err)
	}
	groupsClient := groupsrpc.NewClient(groupsclient.NewGroups(groupsRPCClient))

	// 图片/文件附件校验经属主 media-rpc（#533，脱 internal/mediavalidate 直读 media_objects）。
	if !hasRPCClientConfig(c.ResourceRPC) {
		log.Fatalf("msg-rpc requires media rpc client config (ResourceRPC)")
	}
	mediaRPCClient, err := zrpc.NewClient(c.ResourceRPC)
	if err != nil {
		log.Fatalf("build media rpc client: %v", err)
	}
	mediaClient := mediaclient.NewMedia(mediaRPCClient)
	mediaValidator := newResourceRPCMessageValidator(mediaClient)

	// 下行投递：gateway 客户端（BatchPushOneMsg 全实例广播）。缺 target 启动失败（失败优先），
	// 不再回退到任何 Kafka/离线链路。
	gatewayTarget := resolveGatewayTarget(c.Gateway)
	if gatewayTarget == "" {
		log.Fatalf("msg-rpc requires gateway push target (Gateway.Target or MESSAGES_GATEWAY_TARGET)")
	}
	gateway, err := gatewayclient.New(gatewayclient.Config{
		Target:      gatewayTarget,
		Refresh:     secondsOrZero(c.Gateway.RefreshSeconds),
		DialTimeout: secondsOrZero(c.Gateway.DialTimeoutSeconds),
		PushTimeout: secondsOrZero(c.Gateway.PushTimeoutSeconds),
	})
	if err != nil {
		log.Fatalf("build gateway push client: %v", err)
	}
	if err := gateway.Start(context.Background()); err != nil {
		log.Fatalf("start gateway push client: %v", err)
	}

	pipe, err := pipeline.New(resolvePipelineConfig(c.Pipeline), gatewayPusher{client: gateway})
	if err != nil {
		log.Fatalf("build messages pipeline: %v", err)
	}
	pipe.Start()

	return &ServiceContext{
		Config:    c,
		Messages:  model.NewMessagesModel(conn),
		MsgIDGen:  msgIDGen,
		Threads:   model.NewConversationThreadsModel(conn),
		States:    model.NewUserConversationStatesModel(conn),
		Groups:    groupsClient,
		Media:     mediaValidator,
		MediaURLs: newMediaURLSigner(mediaClient),
		Gateway:   gateway,
		Pipeline:  pipe,
	}
}

// Close drains the in-process delivery pipeline (bounded by its drain timeout) and
// then closes gateway connections. Call after the gRPC server stopped accepting
// requests so already-persisted messages still get their best-effort push.
func (c *ServiceContext) Close() {
	if c == nil {
		return
	}
	if c.Pipeline != nil {
		if err := c.Pipeline.Shutdown(); err != nil {
			log.Printf("msg-rpc: messages pipeline shutdown: %v", err)
		}
	}
	if c.Gateway != nil {
		if err := c.Gateway.Close(); err != nil {
			log.Printf("msg-rpc: close gateway push client: %v", err)
		}
	}
}

// gatewayPusher adapts gatewayclient.Client to pipeline.Pusher.
type gatewayPusher struct {
	client *gatewayclient.Client
}

func (p gatewayPusher) Push(ctx context.Context, conversationID string, recipientIDs []string, payload []byte) error {
	_, err := p.client.Broadcast(ctx, gatewayclient.Request{
		ConversationID: conversationID,
		RecipientIDs:   recipientIDs,
		EventJSON:      payload,
	})
	return err
}

// resolveGatewayTarget 读取 gateway 下行推送目标：yaml 优先，env MESSAGES_GATEWAY_TARGET 兜底。
// 两者都空时返回空串，由调用方 fail-loud（禁止静默默认值）。
func resolveGatewayTarget(cfg config.GatewayConfig) string {
	return firstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.Target)), strings.TrimSpace(os.Getenv("MESSAGES_GATEWAY_TARGET")))
}

// resolvePipelineConfig 解析进程内管道参数，env MESSAGES_PIPELINE_BUFFER /
// MESSAGES_PIPELINE_WORKERS 覆盖 yaml（target-architecture-v2 §8）；非法值启动失败。
func resolvePipelineConfig(cfg config.PipelineConfig) pipeline.Config {
	out := pipeline.Config{
		Buffer:  cfg.Buffer,
		Workers: cfg.Workers,
	}
	if value := strings.TrimSpace(os.Getenv("MESSAGES_PIPELINE_BUFFER")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed <= 0 {
			log.Fatalf("invalid MESSAGES_PIPELINE_BUFFER %q: must be a positive integer", value)
		}
		out.Buffer = parsed
	}
	if value := strings.TrimSpace(os.Getenv("MESSAGES_PIPELINE_WORKERS")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed <= 0 {
			log.Fatalf("invalid MESSAGES_PIPELINE_WORKERS %q: must be a positive integer", value)
		}
		out.Workers = parsed
	}
	if cfg.EnqueueTimeoutMillis > 0 {
		out.EnqueueTimeout = time.Duration(cfg.EnqueueTimeoutMillis) * time.Millisecond
	}
	if cfg.DrainTimeoutMillis > 0 {
		out.DrainTimeout = time.Duration(cfg.DrainTimeoutMillis) * time.Millisecond
	}
	return out
}

func secondsOrZero(seconds int) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

// newMsgIDGenerator 构造 message_id 的 RoutedFlake（HintBits=1，单/群区分位）。机器号优先用
// idgen.ResolveMachineID()（env AGENTS_IM_SNOWFLAKE_MACHINE_ID 或 StatefulSet pod ordinal）；解析不到时
// 回退到配置值（默认 0，适用单副本）。多副本部署须经 env/ordinal 注入唯一机器号，否则同毫秒碰撞。
func newMsgIDGenerator(cfg config.SnowflakeConfig) (*idgen.RoutedFlake, error) {
	machineBits := cfg.MachineBits
	if machineBits == 0 {
		machineBits = defaultMsgMachineBits
	}
	machineID := cfg.MachineID
	if resolved, err := idgen.ResolveMachineID(); err == nil {
		machineID = resolved
	}
	return idgen.NewRoutedFlake(idgen.RoutedFlakeConfig{
		HintBits:    msgHintBits,
		MachineBits: machineBits,
		MachineID:   machineID,
	})
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// hasRPCClientConfig 判断 zrpc 客户端是否已配置(target / endpoints / etcd 任一)。
func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
