package config

import (
	"fmt"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/zeromicro/go-zero/zrpc"
)

// DefaultHTTPPort is the domain HTTP API port used when HTTPPort is omitted.
const DefaultHTTPPort = 8094

type Config struct {
	zrpc.RpcServerConf
	// HTTPPort is the port of the messages domain HTTP API (listens on
	// 0.0.0.0:<HTTPPort>). 0 uses DefaultHTTPPort (8094). The edge gateway is
	// the only public ingress and proxies to this listener after authn/z.
	HTTPPort int `json:",optional"`
	// MsgRPC is the messages gRPC client used by the moved HTTP BFF handlers.
	// In-cluster it points back at this same service's gRPC listener.
	MsgRPC zrpc.RpcClientConf `json:",optional"`
	// AdminRPC is the admin gRPC client used by the feedback HTTP endpoint
	// (feedback data is owned by admin-rpc).
	AdminRPC zrpc.RpcClientConf `json:",optional"`
	// UserRPC is the identity gRPC client used by the paired-Agent HTTP
	// endpoints (user lookup + owned-agent resolution).
	UserRPC zrpc.RpcClientConf `json:",optional"`
	// messages 数据层走 goctl model（Postgres-only），不再支持 memory driver。
	// tracing 用 go-zero 自带 Telemetry（在 RpcServerConf.ServiceConf 内，由 yaml 配置）。
	DataSource string `json:",optional"`

	// ResourceRPC：SendMessage 写路径的图片/文件附件校验经属主 media-rpc
	// （#533，脱 internal/mediavalidate 直读 media_objects）。
	ResourceRPC zrpc.RpcClientConf `json:",optional"`

	// GroupsRPC：群成员鉴权（读访问控制 + SendMessage 写路径群成员解析）经属主
	// groups-rpc ListMembers（#617，脱 internal GroupsLogic 直读；单向叶子调用，不成环）。
	GroupsRPC zrpc.RpcClientConf `json:",optional"`

	// AllowNonFriendSingleChat 紧急回滚开关（默认 false=强制好友校验）。
	// 置 true（env MESSAGES_ALLOW_NON_FRIEND_SINGLE=true）可放行非好友单聊。
	AllowNonFriendSingleChat bool `json:",optional,env=MESSAGES_ALLOW_NON_FRIEND_SINGLE"`
	// FriendsRPC：单聊发送前的好友校验经属主 friends-rpc GetFriendship（issue #704 P0-3）。
	// friends.v1 与 groups.v1 同进程（social）同端口；缺省时复用 GroupsRPC 的连接配置。
	FriendsRPC zrpc.RpcClientConf `json:",optional"`

	// Gateway 是进程内投递管道的下行推送目标（target-architecture-v2 §5.2）：
	// worker 每批调一次 gateway.v1.GatewayService/BatchPushEvents（一批事件 = 每实例 1 次 RPC），
	// headless Service 全实例广播。
	// 缺失时启动失败（失败优先）；env MESSAGES_GATEWAY_TARGET 可覆盖。
	Gateway GatewayConfig `json:",optional"`

	// ShadowTarget 是 A/B 影子推送目标（Phase C）：非空时同一批下行事件在
	// 主推之后异步再推一份到该 gRPC 地址（如 wsfanout:9102），失败只记指标，
	// 永不影响主推送。env MESSAGES_GATEWAY_SHADOW_TARGET 可覆盖。
	ShadowTarget string `json:",optional,env=MESSAGES_GATEWAY_SHADOW_TARGET"`

	// Pipeline 是进程内异步投递管道参数；零值走 pipeline 包默认值（4096/8/2s/10s）。
	Pipeline PipelineConfig `json:",optional"`

	// WriteBatch 配置 SendMessage 关键路径的同会话组提交（issue #704 P1 剩余项：
	// 批量 seq 区间分配 + 多行 insert）。零值走 writebatch 包默认值（3ms/32/5s/3）。
	WriteBatch WriteBatchConfig `json:",optional"`

	// SeqAllocator 选择每条会话 seq 的分配器（issue #704 方案 B）。
	// 默认 postgres（会话行锁 `max_seq + N`，行为不变）；redis 时用
	// `INCRBY <KeyPrefix><conversation_id> N` 分配，多实例原子、不重号，
	// 但失败批次会留下空洞（见 docs/qa/msg-seq-allocator-redis.md）。
	SeqAllocator SeqAllocatorConfig `json:",optional"`

	// CacheRedis 是 messages 进程内共享的 Redis 连接（群成员 / 单聊关系缓存用）。
	// 缺省时缓存自动禁用（每次 SendMessage 仍走 RPC）。REDIS_ADDR/REDIS_PASSWORD/
	// REDIS_DB 由 env 覆盖（与其它服务同一套 env）。
	//
	// 注意不能叫 `Redis`：zrpc.RpcServerConf → service.ServiceConf 里已有同名的
	// go-zero 缓存配置（redis.RedisKeyConf，要求 Host），同名字段会被它的校验拦下
	// （`field "redis.Host" is not set`）。identity-rpc 的 SessionRedis 同理。
	CacheRedis appconfig.RedisConfig `json:",optional"`

	// GroupMemberCache 配置 SendMessage 的群成员校验缓存（issue #704 P0-2）。
	GroupMemberCache GroupMemberCacheConfig `json:",optional"`

	// RelationCache 配置单聊好友关系缓存（issue #704 P0-3）。TTL 决定"加好友后多久
	// 能发单聊"的最终一致窗口（有效值收敛到 30–300s，默认 60s）。
	RelationCache RelationCacheConfig `json:",optional"`

	// PublicMap 选择 public-id 目录的实现（issue #704 memory 端到端）。
	// postgres（默认）读共享库的 public_id 列；memory 只在 Storage.Backend=memory
	// 时允许，用进程内种子/规则映射，Send/Pull/State 热路径完全不访问 PG。
	PublicMap PublicMapConfig `json:",optional"`

	// PublicMapCache 配置 public-id enrichment 的进程内 L1 缓存（issue #704
	// publicmap-cache）。默认开启；显式 Enabled: false 回滚到每条消息一次目录查询。
	// 只在 PublicMap.Backend=postgres 时生效（memory 目录本身已是纯内存查询）。
	PublicMapCache PublicMapCacheConfig `json:",optional"`

	// Snowflake 配置 message_id 雪花生成器的机器位（EPIC #527 §0：多副本同毫秒不碰撞）。
	Snowflake SnowflakeConfig `json:",optional"`

	// AsyncWrite 配置可选的 Redis-Stream 异步写链路（issue #704，默认关闭）。
	// Mode 为空时走现有同步写路径，行为不变；redis-stream 时 SendMessage 校验后
	// 只做 XADD 并立即 ACK（seq=0），由进程内 consumer 落库 + 推送。
	// env MESSAGES_ASYNC_WRITE 覆盖 Mode（回滚：置空或删除该 env）。
	AsyncWrite AsyncWriteConfig `json:",optional"`

	// Storage 选择 messages 域的存储后端（issue #704 压测对比）。
	// 默认 postgres，行为不变；redis / memory 只用于压测与单测，不用于生产默认。
	// env MESSAGES_STORAGE_BACKEND 覆盖 Backend（回滚：置空或 postgres）。
	Storage StorageConfig `json:",optional"`

	// Probe 配置可选的 HTTP 探针监听（/healthz、/readyz）。空值表示不启动，
	// 保持 messages 现有的纯 gRPC 形态不变；压测时可通过它观察 Redis 后端健康度。
	// 字段不能叫 Health：zrpc.RpcServerConf 已有 Health bool（gRPC health check）。
	Probe ProbeConfig `json:",optional"`
}

// HTTPListenAddr returns the domain HTTP listen address, defaulting to
// 0.0.0.0:8094 when HTTPPort is not set.
func (c Config) HTTPListenAddr() string {
	port := c.HTTPPort
	if port <= 0 {
		port = DefaultHTTPPort
	}
	return fmt.Sprintf("0.0.0.0:%d", port)
}

// StorageConfig selects the messages context's persistence backend.
type StorageConfig struct {
	// Backend 是 postgres | redis | memory | discard；空值默认 postgres。
	Backend string `json:",optional"`
	// Redis 是 redis 后端的连接配置。Addr/Password/DB 留空时回落到 CacheRedis
	// （REDIS_ADDR / REDIS_PASSWORD / REDIS_DB），复用同一套部署配置。
	Redis StorageRedisConfig `json:",optional"`
	// AllowDiscard 是 discard 后端的安全门禁：discard 不持久化消息，只有显式
	// 置 true 才允许启动，否则服务拒绝启动。env：MESSAGES_STORAGE_ALLOW_DISCARD。
	AllowDiscard bool `json:",optional,env=MESSAGES_STORAGE_ALLOW_DISCARD"`
}

// StorageRedisConfig is the redis backend's connection + key namespace.
type StorageRedisConfig struct {
	Addr     string `json:",optional"`
	Password string `json:",optional"`
	DB       int    `json:",optional"`
	// KeyPrefix 是所有 storage key 的前缀，默认 "agents_im:msg:"。压测后用
	// SCAN <prefix>* + DEL 清理；每个后端实例必须使用不同的前缀以免串数据。
	KeyPrefix string `json:",optional"`
}

// ProbeConfig configures the optional HTTP probe listener.
type ProbeConfig struct {
	// ListenOn 形如 "0.0.0.0:9099"；空值不启动探针 HTTP server。
	ListenOn string `json:",optional"`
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
	// PushTimeoutSeconds 是单次 BatchPushEvents 超时（默认 5s）。
	PushTimeoutSeconds int `json:",optional"`
}

// PipelineConfig 配置进程内投递管道；容量/worker 数可用 MESSAGES_PIPELINE_BUFFER /
// MESSAGES_PIPELINE_WORKERS 覆盖（target-architecture-v2 §8）。
type PipelineConfig struct {
	Buffer               int `json:",optional"`
	Workers              int `json:",optional"`
	EnqueueTimeoutMillis int `json:",optional"`
	DrainTimeoutMillis   int `json:",optional"`

	// 两阶段写的异步状态队列（visible/read/thread 更新）。独立于投递队列：
	// 投递可丢（客户端 pull 补齐），状态行不能丢，所以它有独立容量、独立 worker
	// 与更长的 enqueue 等待；真排不进时由 logic 同步兜底执行（fail-safe）。
	StateBuffer  int `json:",optional"`
	StateWorkers int `json:",optional"`
	// StateBatchSize 是每个 state worker 一次事务折叠的最大事件数。默认 64
	// （issue #704 state-fanout 从 32 提高）；env MESSAGES_PIPELINE_STATE_BATCH_SIZE。
	StateBatchSize        int `json:",optional"`
	StateEnqueueTimeoutMs int `json:",optional"`
}

// SeqAllocatorConfig 选择 per-conversation seq 分配器（issue #704 方案 B）。
// 字段可用 env 覆盖：MESSAGES_SEQ_ALLOCATOR_BACKEND / MESSAGES_SEQ_ALLOCATOR_ON_REDIS_ERROR。
type SeqAllocatorConfig struct {
	// Backend 是 postgres | redis；空值默认 postgres（行为不变）。
	Backend string `json:",optional"`
	// Redis 是 redis 分配器的连接 + key 命名空间。Addr/Password/DB 留空时回落
	// 到 CacheRedis / REDIS_*（与 Storage.Redis 一致）。
	Redis SeqAllocatorRedisConfig `json:",optional"`
	// OnRedisError 是 Redis 分配失败时的行为：fail（默认，fail-closed，整批失败）
	// 或 fallback_postgres（回退到会话行锁分配，消息照常写入）。
	// env：MESSAGES_SEQ_ALLOCATOR_ON_REDIS_ERROR。
	OnRedisError string `json:",optional"`
}

// SeqAllocatorRedisConfig 是 redis seq 分配器的连接 + key 前缀。
type SeqAllocatorRedisConfig struct {
	Addr     string `json:",optional"`
	Password string `json:",optional"`
	DB       int    `json:",optional"`
	// KeyPrefix 是所有 seq 计数器 key 的前缀，默认 "agents_im:seq:"。
	// 压测用独立前缀，清理用 `redis-cli --scan --pattern '<prefix>*' | xargs redis-cli del`
	// 或 seqalloc.Redis.Cleanup。多实例必须用同一前缀。
	KeyPrefix string `json:",optional"`
}

// WriteBatchConfig 配置同会话组提交（批量 seq 区间 + 多行 insert，issue #704 P1）。
// 全部字段可用 env 覆盖：MESSAGES_WRITE_BATCH_WINDOW_MS / _MAX / _TX_TIMEOUT_MS / _ATTEMPTS。
type WriteBatchConfig struct {
	// WindowMillis 是「首批发散」等待更多同会话请求的最长时间：0=默认 3ms，
	// 负值=不等待（退化为逐条，作为回滚开关）。只有已经存在 ≥2 条同会话排队时
	// 才等窗口，单条消息不额外等待；回滚用 1 或 -1（perf round2：1ms -> 3ms）。
	WindowMillis int `json:",optional"`
	// MaxBatch 是一批写入的最大条数；0=默认 32，1=逐条（回滚开关）。
	MaxBatch int `json:",optional"`
	// TxTimeoutMillis 是单批事务超时；0=默认 5s。
	TxTimeoutMillis int `json:",optional"`
	// Attempts 是一批的最大尝试次数（幂等竞态/死锁重试）；0=默认 3。
	Attempts int `json:",optional"`
	// SegmentSize 开启 Postgres seq 号段预分配（issue #704，默认 0=关闭）：
	// >0 时每个会话一次领 SegmentSize 个 seq 放在进程内，后续批次从号段切分，
	// 把「每批一次 update ... max_seq + N」降到「每号段一次」。必须 ≥ MaxBatch
	// （建议 100）；小于 MaxBatch 时启动失败，包内另有按批分配的防御回退。
	// 号段只推进 conversation_threads.reserved_seq（已预留上界）；每批写完后在
	// 同一事务内把 max_seq 推进到本批最大**已写** seq，所以开启后 max_seq 仍是
	// 已写水位，unreadCount / maxSeq / 末条 / markRead 上界语义不变。崩溃/重启只
	// 会浪费未用完的号段：seq 流（和 reserved_seq）出现空洞，max_seq 连续。
	// 前提：数据库已应用 029 迁移（新增 reserved_seq 列）。
	// env：MESSAGES_WRITE_BATCH_SEGMENT_SIZE。
	SegmentSize int `json:",optional"`
}

// GroupMemberCacheConfig 配置群成员校验的 Redis 缓存（issue #704 P0-2）。
// TTL 决定成员变更的最终一致窗口（有效值收敛到 30–60s，默认 45s）。
type GroupMemberCacheConfig struct {
	// Disabled 关闭缓存（回滚开关；仍可只靠删 yaml 的 Redis 段达成）。
	Disabled bool `json:",optional"`
	// TTLSeconds 是成员集合的缓存有效期；<=0 用默认 45s，越界收敛到 [30,60]。
	TTLSeconds int `json:",optional"`
	// KeyPrefix 是缓存 key 前缀，默认 agents_im:group_members。
	KeyPrefix string `json:",optional"`
	// LocalTTLMillis 是进程内 L1 的复用窗口（部署 yaml 默认下发 1000ms）。
	// 0 关闭 L1（回滚开关，之后每次查询都回源 Redis）；L1 无跨副本失效，
	// 所以该值应远小于 TTLSeconds。
	LocalTTLMillis int `json:",optional"`
	// LocalCapacity 是 L1 的最大条目数；0 用默认 10000。
	LocalCapacity int `json:",optional"`
}

// RelationCacheConfig 配置单聊好友关系缓存（issue #704 P0-3）。
type RelationCacheConfig struct {
	// Disabled 关闭缓存（回滚开关）。
	Disabled bool `json:",optional"`
	// TTLSeconds 是关系缓存有效期；<=0 用默认 60s，越界收敛到 [30,300]。
	TTLSeconds int `json:",optional"`
	// KeyPrefix 是缓存 key 前缀，默认 agents_im:relation。
	KeyPrefix string `json:",optional"`
	// LocalTTLMillis 是进程内 L1 的复用窗口（部署 yaml 默认下发 1000ms）。
	// 0 关闭 L1（回滚开关）；L1 只缓存"是好友"，非好友结果不写 L1。
	LocalTTLMillis int `json:",optional"`
	// LocalCapacity 是 L1 的最大条目数；0 用默认 10000。
	LocalCapacity int `json:",optional"`
}

// PublicMapConfig selects the public-id directory backend.
type PublicMapConfig struct {
	// Backend 是 postgres | memory；空值时跟随 Storage.Backend（memory 存储
	// 自动用 memory 目录，其余用 postgres）。memory 必须搭配
	// Storage.Backend=memory，否则启动失败（避免生成与真实库不一致的 public id）。
	Backend string `json:",optional"`
	// SeedFile 是 memory 目录/ACL 的 JSON 种子（internal -> public、friendships、
	// group_members），只在 memory 模式使用。可用 env
	// MESSAGES_MEMORY_SEED_FILE / MESSAGES_PUBLICMAP_SEED_FILE 覆盖。
	// 空值表示不加载：目录按规则生成公开 id，ACL 默认拒绝（fail-closed）。
	SeedFile string `json:",optional"`
}

// PublicMapCacheConfig 配置跨域 public_id 解析（internal -> public）的进程内缓存。
//
// 背景：消息行只拥有自己的 public_id，sender/receiver/group/trigger 的内部 id 要经
// publicidpg.Directory 批量查 PostgreSQL。该映射一旦生成不可变（迁移 031 在建行时
// 就写入 public_id），所以适合长 TTL 缓存；"查不到"的负结果只缓存短 TTL，避免
// 新建行被挡住，也避免不存在的 id 反复穿透。
type PublicMapCacheConfig struct {
	// Enabled 默认 true（缺省即开启）。显式 false 是回滚开关：Enricher 直接查目录，
	// 行为与加缓存前完全一致。指针用于区分"未配置"和"显式关闭"。
	Enabled *bool `json:",optional"`
	// TTLSeconds 是 positive 映射的缓存时长；<=0 用默认 600s（有效范围 1s–24h）。
	// public_id 不可变，TTL 只用于限制内存，不是一致性窗口。
	TTLSeconds int `json:",optional"`
	// NegativeTTLSeconds 是"查不到"负缓存的时长；<=0 用默认 30s，且不会超过 TTL。
	NegativeTTLSeconds int `json:",optional"`
	// AccountCapacity / GroupCapacity / MessageCapacity 是三类映射的 LRU 条目上限；
	// <=0 用默认 100000 / 20000 / 20000。容量满时按 LRU 淘汰并计入 evict 指标。
	AccountCapacity int `json:",optional"`
	GroupCapacity   int `json:",optional"`
	MessageCapacity int `json:",optional"`
}

// IsEnabled reports whether the cache should be built. An omitted Enabled means
// enabled: the cache is the default and only an explicit false rolls it back.
func (c PublicMapCacheConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// AsyncWriteConfig 配置 Redis-Stream 异步写链路（issue #704，默认关闭）。
// 全部容量参数 0 表示使用 asyncwrite 包默认值（16 分片 / 128 批 / 100000 上限）。
type AsyncWriteConfig struct {
	// Mode 是开关："" = 同步写（默认，行为不变）；"redis-stream" = 异步写。
	// 打开时 Redis（CacheRedis / REDIS_ADDR）为必需依赖，缺配置直接启动失败。
	Mode string `json:",optional"`
	// StreamShards 是按 conversation_id 哈希的 persist stream 数量（默认 16）。
	// 每个分片一个 consumer goroutine，保证同会话串行。
	StreamShards int `json:",optional"`
	// BatchSize 是单次 XREADGROUP 的最大条数，也是单个 consumer pass 的消息上限
	// （默认 128）。
	BatchSize int `json:",optional"`
	// MaxLen 是单分片 stream 的积压阈值：达到后 produce 直接 503（默认 100000）。
	// stream 不做 MAXLEN 裁剪——裁剪会静默丢掉已 ACK 但尚未落库的消息。
	MaxLen int `json:",optional"`
	// Group 是 consumer group 名（默认 msg-persist）。
	Group string `json:",optional"`
	// ClaimMinIdleMillis 是 XAUTOCLAIM 的 min-idle（默认 30000）：消费者崩溃后，
	// 其 PEL 中的消息至少空闲这么久才会被接管重投。
	ClaimMinIdleMillis int `json:",optional"`
	// DedupeTTLSeconds 是 producer 侧 (sender_id, client_msg_id) → server_msg_id
	// 重试映射的 TTL（默认 86400）。只影响重试 ACK 的 server_msg_id 稳定性；
	// 真正的去重由数据库幂等键兜底。
	DedupeTTLSeconds int `json:",optional"`
	// ReadBlockMillis 是单次阻塞 XREADGROUP 的时长（默认 1000），也是关停的
	// 取消粒度。
	ReadBlockMillis int `json:",optional"`
	// RetryAttempts / RetryBackoffMillis 是单会话组落库的即时重试次数/退避
	// （默认 3 / 50ms）；仍失败时消息留在 PEL，由 XAUTOCLAIM 重投。
	RetryAttempts      int `json:",optional"`
	RetryBackoffMillis int `json:",optional"`
	// DrainTimeoutMillis 是 consumer 优雅关停的等待上限（默认 20000）。
	DrainTimeoutMillis int `json:",optional"`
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
