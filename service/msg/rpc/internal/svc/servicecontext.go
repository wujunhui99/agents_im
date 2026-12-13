package svc

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/gateway/gatewayclient"
	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/application/port"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/asyncwrite"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/config"
	domainerrors "github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/friendsrpc"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/groupsrpc"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/infrastructure/persistence/memory"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/membercache"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/publicmap"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/rediscache"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/relationcache"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/seqalloc"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/writebatch"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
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

// PublicIDDirectory is the msg-rpc view of the shared public-id read model: it
// resolves foreign refs (account/group/message) and batch-maps internal ids to
// public ids. An interface keeps hand-built test contexts free of a real DB.
type PublicIDDirectory interface {
	publicmap.Directory
	Account(ctx context.Context, ref string) (publicidpg.Resolved, error)
	Group(ctx context.Context, ref string) (publicidpg.Resolved, error)
	Message(ctx context.Context, ref string) (publicidpg.Resolved, error)
	Media(ctx context.Context, ref string) (publicidpg.Resolved, error)
}

type ServiceContext struct {
	Config config.Config

	// 消息域自有数据层（goctl model，脱 internal/repository）。
	Messages model.MessagesModel
	Threads  model.ConversationThreadsModel
	States   model.UserConversationStatesModel

	// MsgIDGen 发 message_id 雪花 bigint（EPIC #527 §0：HintBits=1 区分单/群，含机器位防同毫秒碰撞）。
	MsgIDGen *idgen.RoutedFlake

	// 跨域鉴权：群成员解析经属主 groups-rpc（#617）、单聊好友校验经属主 friends-rpc
	//（#704 P0-3）、附件校验经属主 media-rpc（#533）。均为单向叶子调用
	// （msg-rpc → social/resource-rpc），不成环。
	Groups  groupsrpc.GroupMemberLister
	Friends friendsrpc.FriendshipChecker
	Media   MessageMediaValidator
	// MediaURLs 批量签发消息附件 presigned URL（读路径，短 TTL；失败时消息不带 URL，
	// 客户端回退到单条下载端点）。
	MediaURLs MediaURLSigner

	// Gateway 是下行推送 gRPC 客户端（headless 全实例广播）；Pipeline 是同步持久化
	// 之后的进程内异步投递队列（target-architecture-v2 §5）。
	Gateway  *gatewayclient.Client
	Pipeline *pipeline.Pipeline

	// StateApplier 是两阶段写的异步状态落库实现（issue #704 P1）。它是 Pipeline 的
	// state lane 后端，同时在 state lane 排不进时被 logic 同步调用（fail-safe）。
	// Postgres 后端用 stateapply.Applier；memory/redis/discard 后端由存储实现自己
	// 承接（与 messaging 的 Append 共用同一份数据）。
	StateApplier pipeline.StateApplier

	// Storage 是按 Storage.Backend 选中的持久化后端（postgres|redis|memory|discard）。
	// 默认 postgres；非 postgres 时应用层只经由它读写，不再直连 goctl model。
	Storage port.Store
	// StorageBackend 是解析后的后端名（启动日志与 /readyz 用）。
	StorageBackend string
	// storageRedis 是 redis 后端独享的连接（复用 CacheRedis 配置，但单独持有，
	// 避免与缓存共用池/生命周期）；Close 时只关闭它。
	storageRedis *redis.Client
	// ProbeServer 是可选 /healthz + /readyz HTTP 监听（Probe.ListenOn 非空时）。
	ProbeServer *http.Server

	// WriteBatcher 是写关键路径的同会话组提交实现（issue #704 P1 剩余项）：
	// 一批并发发送共用一次 seq 区间分配 + 一条多行 insert。
	WriteBatcher *writebatch.Batcher

	// seqAllocator 是 Redis seq 分配器（SeqAllocator.Backend=redis）；postgres
	// 后端为 nil。/readyz 用它 PING Redis，Close 时关闭它的连接池。
	seqAllocator *seqalloc.Redis
	// seqAllocatorFallback 为 true 表示 Redis 故障时回退 PG（Redis 因此是可选依赖，
	// /readyz 把它标成 optional）。
	seqAllocatorFallback bool

	// 进程内共享的 Redis 连接（群成员 / 单聊关系缓存）。未配置时为 nil，缓存禁用。
	RedisClient *redis.Client

	// AsyncWrite（issue #704，MESSAGES_ASYNC_WRITE=redis-stream）：
	// AsyncProducer 是 SendMessage 的 seq-less 生产端（nil = 同步路径）；
	// AsyncConsumer 是每分片一个 goroutine 的落库/推送消费者。
	AsyncProducer *asyncwrite.Producer
	AsyncConsumer *asyncwrite.Consumer

	// PublicIDs 是 issue #704 的过渡读模型：把消息里的跨域内部 id（sender/
	// receiver/group/trigger）映射成对外 public_id。所有服务共用一个 Postgres，
	// 这里只读 accounts/groups/messages 的 public_id 列，不写、不成环。
	Directory PublicIDDirectory
	PublicMap *publicmap.Enricher

	// app 是懒组装的 application 层（composition root，见 App）。
	appMu sync.Mutex
	app   *Application
}

func NewServiceContext(c config.Config) *ServiceContext {
	msgIDGen, err := newMsgIDGenerator(c.Snowflake)
	if err != nil {
		log.Fatalf("build message id generator: %v", err)
	}

	// 异步写开关（issue #704）：默认关闭。开关解析放在最前面，配置写错立即失败，
	// 不会在连完 gateway / DB 之后才发现。
	asyncConfig, asyncEnabled := resolveAsyncWriteConfig(c.AsyncWrite)

	// 存储后端开关（issue #704 压测对比）：默认 postgres，配置写错/未开 discard
	// 门禁时启动失败，不会带着错误后端静默运行。
	backend, err := resolveStorageBackend(c.Storage)
	if err != nil {
		log.Fatalf("messages storage: %v", err)
	}

	// public-id 目录后端（issue #704 memory 端到端）：默认跟随存储后端。memory
	// 目录/ACL 只在 Storage.Backend=memory 时允许，避免合成 id 与真实库不一致。
	publicMap, err := resolvePublicMapBackend(c.PublicMap, backend)
	if err != nil {
		log.Fatalf("public id directory: %v", err)
	}

	// conn 是惰性连接（pgx 在第一次查询时才拨号）：memory 模式下 Send/Pull/State
	// 不会触达它，但 admin / get_message_ref 仍按原有语义读写 PG。
	conn := postgres.New(c.DataSource)

	memoryRuntime, err := buildMemoryRuntime(c.PublicMap, backend, publicMap)
	if err != nil {
		log.Fatalf("memory mode seed: %v", err)
	}
	var directory PublicIDDirectory
	if memoryRuntime.directory != nil {
		directory = memoryRuntime.directory
	} else {
		directory = publicidpg.New(conn)
	}

	// 跨域鉴权：postgres 模式仍经 groups-rpc / friends-rpc（单向叶子）；
	// Storage.Backend=memory 时改用进程内 ACL（同一份 seed，不发 social RPC）。
	var groupLister groupsrpc.GroupMemberLister
	var friendshipChecker friendsrpc.FriendshipChecker
	if memoryRuntime.social != nil {
		groupLister = memoryRuntime.social
		friendshipChecker = memoryRuntime.social
	} else {
		// 群成员鉴权经属主 groups-rpc ListMembers（#617，脱 internal GroupsLogic 直读 groups 表；
		// 单向叶子调用，不成环）。
		if !hasRPCClientConfig(c.GroupsRPC) {
			log.Fatalf("msg-rpc requires groups rpc client config (GroupsRPC)")
		}
		groupsRPCClient, clientErr := zrpc.NewClient(c.GroupsRPC)
		if clientErr != nil {
			log.Fatalf("build groups rpc client: %v", clientErr)
		}
		groupLister = groupsrpc.NewClient(groupsclient.NewGroups(groupsRPCClient))

		// friends.v1 由 social-rpc 同进程提供（与 groups.v1 同端口）；未单独配置时复用
		// GroupsRPC 的连接参数，避免多一份端点漂移（issue #704 P0-3）。
		friendsRPCConf := c.FriendsRPC
		if !hasRPCClientConfig(friendsRPCConf) {
			friendsRPCConf = c.GroupsRPC
		}
		if !hasRPCClientConfig(friendsRPCConf) {
			log.Fatalf("msg-rpc requires friends rpc client config (FriendsRPC or GroupsRPC)")
		}
		friendsRPCClient, clientErr := zrpc.NewClient(friendsRPCConf)
		if clientErr != nil {
			log.Fatalf("build friends rpc client: %v", clientErr)
		}
		friendshipChecker = friendsrpc.NewClient(friendsclient.NewFriends(friendsRPCClient))
	}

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

	// 下行投递：gateway 客户端（BatchPushEvents 批量全实例广播）。缺 target 启动失败（失败优先），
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
	// msg-gateway-headless 在 msg-gateway 滚动期间可能暂时没有就绪端点（headless DNS
	// 返回 NXDOMAIN），这里重试等待而不是直接退出，避免 msg-rpc 跟着 crashloop。
	var startErr error
	for attempt := 1; attempt <= 30; attempt++ {
		if startErr = gateway.Start(context.Background()); startErr == nil {
			break
		}
		log.Printf("gateway push client not ready (attempt %d/30): %v", attempt, startErr)
		time.Sleep(2 * time.Second)
	}
	if startErr != nil {
		log.Fatalf("start gateway push client: %v", startErr)
	}

	messagesModel := model.NewMessagesModel(conn)
	threadsModel := model.NewConversationThreadsModel(conn)
	statesModel := model.NewUserConversationStatesModel(conn)

	// seq 分配器（issue #704 方案 B）：默认 postgres（会话行锁，行为不变）；
	// redis 时写批次用 INCRBY 领号。非 postgres 存储后端自己分配 seq，不使用
	// WriteBatcher，所以此时 Redis 分配器也没有作用（仅告警，不建立连接）。
	seqConfig, err := resolveSeqAllocatorConfig(c.SeqAllocator, c.CacheRedis)
	if err != nil {
		log.Fatalf("messages seq allocator: %v", err)
	}
	var seqRedis *seqalloc.Redis
	if backend == backendPostgres {
		seqRedis, err = buildSeqAllocator(seqConfig)
		if err != nil {
			log.Fatalf("build redis seq allocator: %v", err)
		}
	} else if seqConfig.Backend == seqalloc.BackendRedis {
		log.Printf("WARNING: SeqAllocator.Backend=redis is ignored because Storage.Backend=%s allocates seq itself", backend)
	}
	logSeqAllocatorBackend(seqConfig)

	// 写关键路径：同会话组提交（批量 seq 区间 + 多行 insert，issue #704 P1）。
	// 非 postgres 后端不使用它（seq 由后端自己分配），但仍保留 model 供 admin 只读
	// 投影与 public-id 目录使用。
	writeBatchConfig := resolveWriteBatchConfig(c.WriteBatch)
	if seqRedis != nil {
		writeBatchConfig.SeqAllocator = seqRedis
		writeBatchConfig.SeqAllocatorFallback = seqConfig.OnRedisError == seqalloc.OnRedisErrorFallbackPostgres
	}
	writeBatcher, err := writebatch.New(messagesModel, threadsModel, writeBatchConfig)
	if err != nil {
		log.Fatalf("build message write batcher: %v", err)
	}

	// 选择并构造持久化后端。Postgres 的 state applier 仍是 stateapply（goctl
	// model）；其余后端的 state applier 就是 store 自身。memory 后端挂上目录
	// registrar，使本进程铸造的 msg_ id 能被后续 trigger 引用反查。
	var publicIDRegistrar memory.PublicIDRegistrar
	if memoryRuntime.directory != nil {
		publicIDRegistrar = memoryRuntime.directory
	}
	storage, stateApplier, storageRedis, err := buildStorage(backend, c.Storage, c.CacheRedis, messagesModel, threadsModel, statesModel, writeBatcher, publicIDRegistrar)
	if err != nil {
		log.Fatalf("build %s message storage: %v", backend, err)
	}
	logStorageBackend(backend, c.Storage)
	logMemoryRuntime(memoryRuntime, backend)

	var pusher pipeline.Pusher = gatewayPusher{client: gateway}
	if shadowTarget := strings.TrimSpace(c.ShadowTarget); shadowTarget != "" {
		shadow, err := gatewayclient.New(gatewayclient.Config{
			Target:      shadowTarget,
			Refresh:     secondsOrZero(c.Gateway.RefreshSeconds),
			DialTimeout: secondsOrZero(c.Gateway.DialTimeoutSeconds),
			PushTimeout: secondsOrZero(c.Gateway.PushTimeoutSeconds),
		})
		if err != nil {
			log.Fatalf("build shadow push client: %v", err)
		}
		if err := shadow.Start(context.Background()); err != nil {
			log.Fatalf("start shadow push client: %v", err)
		}
		pusher = shadowPusher{primary: pusher, shadow: gatewayPusher{client: shadow}}
		log.Printf("shadow push enabled -> %s", shadowTarget)
	}
	pipe, err := pipeline.New(resolvePipelineConfig(c.Pipeline), pusher, stateApplier)
	if err != nil {
		log.Fatalf("build messages pipeline: %v", err)
	}
	pipe.Start()

	// Redis 缓存（群成员集合 / 单聊好友关系）：连不上或未配置时缓存自动禁用并
	// fail-open 回源 RPC，绝不让缓存故障拒绝消息（issue #704 P0-2 / P0-3）。
	// 前置的进程内 L1（默认 1s / 10000 条）让热群、热好友对不再每条消息一次 Redis GET；
	// LocalTTLMillis=0 时 L1 关闭，退回纯 Redis 行为（回滚开关）。
	// memory ACL 是进程内 map，不需要也不创建这层缓存。
	redisClient := newCacheRedisClient(c.CacheRedis)
	if memoryRuntime.social == nil {
		groupCache := membercache.New(redisStoreOrNil(redisClient), c.GroupMemberCache.KeyPrefix,
			cacheTTL(c.GroupMemberCache.TTLSeconds, membercache.DefaultTTL),
			membercache.WithLocalCache(localCacheTTL(c.GroupMemberCache.LocalTTLMillis), c.GroupMemberCache.LocalCapacity))
		relationCache := relationcache.New(redisStoreOrNil(redisClient), c.RelationCache.KeyPrefix,
			cacheTTL(c.RelationCache.TTLSeconds, relationcache.DefaultTTL),
			relationcache.WithLocalCache(localCacheTTL(c.RelationCache.LocalTTLMillis), c.RelationCache.LocalCapacity))
		if !c.GroupMemberCache.Disabled && groupCache.Enabled() {
			groupLister = groupsrpc.NewCachedMemberLister(groupLister, groupCache)
		}
		if !c.RelationCache.Disabled && relationCache.Enabled() {
			friendshipChecker = friendsrpc.NewCachedChecker(friendshipChecker, relationCache)
		}
	}

	svcCtx := &ServiceContext{
		Config:               c,
		Messages:             messagesModel,
		MsgIDGen:             msgIDGen,
		Threads:              threadsModel,
		States:               statesModel,
		Groups:               groupLister,
		Friends:              friendshipChecker,
		Media:                mediaValidator,
		MediaURLs:            newMediaURLSigner(mediaClient),
		Gateway:              gateway,
		Pipeline:             pipe,
		StateApplier:         stateApplier,
		Storage:              storage,
		StorageBackend:       string(backend),
		storageRedis:         storageRedis,
		WriteBatcher:         writeBatcher,
		seqAllocator:         seqRedis,
		seqAllocatorFallback: seqRedis != nil && seqConfig.OnRedisError == seqalloc.OnRedisErrorFallbackPostgres,
		RedisClient:          redisClient,
		Directory:            directory,
		PublicMap:            newPublicMapEnricher(directory, memoryRuntime, c.PublicMapCache),
	}

	// 异步写链路：producer 把 SendMessage 变成 XADD + 立即 ACK；consumer 每分片一个
	// goroutine，复用 App().SendMessage.PersistBatch 落库并走现有 state/delivery lane。
	// Redis 是该模式的硬依赖：缺配置或 group 建不出来都启动失败（失败优先）。
	if asyncEnabled {
		if redisClient == nil {
			log.Fatalf("MESSAGES_ASYNC_WRITE=redis-stream requires CacheRedis/REDIS_ADDR")
		}
		producer, err := asyncwrite.NewProducer(redisClient, asyncConfig)
		if err != nil {
			log.Fatalf("build async write producer: %v", err)
		}
		svcCtx.AsyncProducer = producer

		consumer, err := asyncwrite.NewConsumer(redisClient, asyncConfig, asyncPersister{service: svcCtx})
		if err != nil {
			log.Fatalf("build async write consumer: %v", err)
		}
		if err := consumer.Start(context.Background()); err != nil {
			log.Fatalf("start async write consumer: %v", err)
		}
		svcCtx.AsyncConsumer = consumer
		log.Printf("messages write path: async (redis-stream, shards=%d batch=%d max_len=%d group=%q consumer=%q)",
			producer.Config().Shards, producer.Config().BatchSize, producer.Config().MaxLen,
			producer.Config().Group, producer.Config().ConsumerName)
	}

	// 可选探针监听（Probe.ListenOn）；空值保持纯 gRPC 形态。
	if err := svcCtx.startProbeServer(); err != nil {
		log.Fatalf("start msg-rpc probe server: %v", err)
	}
	return svcCtx
}

// asyncPersister adapts the application command to asyncwrite.Persister: the
// consumer's conversation group becomes one PersistBatch call, so persistence,
// state projection and delivery are the same code as the synchronous path.
type asyncPersister struct {
	service *ServiceContext
}

func (p asyncPersister) PersistBatch(ctx context.Context, messages []*domainmodel.Message) (asyncwrite.PersistResult, error) {
	app := p.service.App()
	if app == nil || app.SendMessage == nil {
		return asyncwrite.PersistResult{}, domainerrors.Internal("messages application is not configured")
	}
	results, err := app.SendMessage.PersistBatch(ctx, messages)
	if err != nil {
		return asyncwrite.PersistResult{}, err
	}
	var out asyncwrite.PersistResult
	for _, result := range results {
		if result.Deduplicated {
			out.Deduplicated++
		} else {
			out.Persisted++
		}
	}
	return out, nil
}

// resolvePublicMapCacheConfig maps the yaml block onto publicmap.CacheConfig.
// Seconds are converted here (the yaml stays human-readable) and a disabled block
// is passed through as Enabled=false so NewCached builds no cache at all.
func resolvePublicMapCacheConfig(cfg config.PublicMapCacheConfig) publicmap.CacheConfig {
	return publicmap.CacheConfig{
		Enabled:         cfg.IsEnabled(),
		TTL:             time.Duration(cfg.TTLSeconds) * time.Second,
		NegativeTTL:     time.Duration(cfg.NegativeTTLSeconds) * time.Second,
		AccountCapacity: cfg.AccountCapacity,
		GroupCapacity:   cfg.GroupCapacity,
		MessageCapacity: cfg.MessageCapacity,
	}
}

// resolveAsyncWriteConfig reads the async write mode (env overrides yaml) and
// maps the yaml knobs onto asyncwrite.Config. It returns enabled=false for the
// default (empty) mode without validating the rest of the block, so an unused
// AsyncWrite section can never change behaviour.
func resolveAsyncWriteConfig(cfg config.AsyncWriteConfig) (asyncwrite.Config, bool) {
	rawMode := strings.TrimSpace(os.Getenv("MESSAGES_ASYNC_WRITE"))
	if rawMode == "" {
		rawMode = strings.TrimSpace(cfg.Mode)
	}
	mode, err := asyncwrite.ParseMode(rawMode)
	if err != nil {
		log.Fatalf("messages async write: %v", err)
	}
	if !asyncwrite.Enabled(mode) {
		return asyncwrite.Config{}, false
	}
	out := asyncwrite.Config{
		Shards:       cfg.StreamShards,
		BatchSize:    cfg.BatchSize,
		MaxLen:       cfg.MaxLen,
		Group:        strings.TrimSpace(cfg.Group),
		ConsumerName: resolveAsyncConsumerName(),
	}
	if cfg.ClaimMinIdleMillis > 0 {
		out.ClaimMinIdle = time.Duration(cfg.ClaimMinIdleMillis) * time.Millisecond
	}
	if cfg.DedupeTTLSeconds > 0 {
		out.DedupeTTL = time.Duration(cfg.DedupeTTLSeconds) * time.Second
	}
	if cfg.ReadBlockMillis > 0 {
		out.ReadBlock = time.Duration(cfg.ReadBlockMillis) * time.Millisecond
	}
	if cfg.RetryAttempts > 0 {
		out.RetryAttempts = cfg.RetryAttempts
	}
	if cfg.RetryBackoffMillis > 0 {
		out.RetryBackoff = time.Duration(cfg.RetryBackoffMillis) * time.Millisecond
	}
	if cfg.DrainTimeoutMillis > 0 {
		out.DrainTimeout = time.Duration(cfg.DrainTimeoutMillis) * time.Millisecond
	}
	return out, true
}

// resolveAsyncConsumerName returns a stable per-process consumer identity: the
// pod name when injected, the hostname otherwise. Restarting a process reuses
// the name, which lets it reclaim its predecessor's PEL entries deterministically.
func resolveAsyncConsumerName() string {
	for _, key := range []string{"POD_NAME", "HOSTNAME"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return "msg-rpc"
}

// Close drains the in-process delivery pipeline (bounded by its drain timeout) and
// then closes gateway connections. Call after the gRPC server stopped accepting
// requests so already-persisted messages still get their best-effort push.
func (c *ServiceContext) Close() {
	if c == nil {
		return
	}
	// Stop the probe listener first: a shutting-down process must stop reporting
	// ready while the consumers/pipeline drain.
	if c.ProbeServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := c.ProbeServer.Shutdown(ctx); err != nil {
			log.Printf("msg-rpc: probe server shutdown: %v", err)
		}
		cancel()
	}
	// Stop the persist consumers first: their in-flight groups must finish writing
	// and enqueue state/delivery into the pipeline BEFORE the pipeline drains.
	if c.AsyncConsumer != nil {
		if err := c.AsyncConsumer.Close(); err != nil {
			log.Printf("msg-rpc: async write consumer shutdown: %v", err)
		}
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
	if c.seqAllocator != nil {
		if err := c.seqAllocator.Close(); err != nil {
			log.Printf("msg-rpc: close redis seq allocator: %v", err)
		}
	}
	if c.RedisClient != nil {
		if err := c.RedisClient.Close(); err != nil {
			log.Printf("msg-rpc: close redis client: %v", err)
		}
	}
	if c.storageRedis != nil && c.storageRedis != c.RedisClient {
		if err := c.storageRedis.Close(); err != nil {
			log.Printf("msg-rpc: close redis storage client: %v", err)
		}
	}
}

// newCacheRedisClient builds the process-wide Redis client used by the best-effort
// caches. It returns nil when Redis is not configured (缓存禁用) and never dials at
// startup: an unreachable Redis surfaces as a per-request miss, not a boot failure.
func newCacheRedisClient(cfg appconfig.RedisConfig) *redis.Client {
	addr := firstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.Addr)), strings.TrimSpace(os.Getenv("REDIS_ADDR")), strings.TrimSpace(os.Getenv("AGENTS_IM_REDIS_ADDR")))
	if addr == "" {
		return nil
	}
	return redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: cfg.Password,
		DB:       cfg.DB,
		// 异步写的 16 个分片消费者会长期占用连接（XREADGROUP BLOCK），
		// 默认池大小是 10×GOMAXPROCS；容器 CPU limit 下 GOMAXPROCS=1 时池只有 10，
		// producer 的 EVAL 会因拿不到连接而超时。显式放大连接池。
		PoolSize:     128,
		MinIdleConns: 16,
	})
}

// redisStoreOrNil adapts a possibly-nil client: the cache constructors treat a nil
// store as "disabled" so call sites stay nil-safe.
func redisStoreOrNil(client *redis.Client) rediscache.Store {
	store := rediscache.NewRedisStore(client)
	if store == nil {
		return nil
	}
	return store
}

// cacheTTL converts a configured second count into a duration, 0 meaning "use the
// cache's default" (the cache clamps the result).
func cacheTTL(seconds int, fallback time.Duration) time.Duration {
	if seconds <= 0 {
		return fallback
	}
	return time.Duration(seconds) * time.Second
}

// localCacheTTL converts the L1 TTL knob (milliseconds) into a duration. <=0 means
// L1 is off — that is the documented rollback switch, so no default is applied
// here; the deployed yaml ships 1000ms explicitly.
func localCacheTTL(millis int) time.Duration {
	if millis <= 0 {
		return 0
	}
	return time.Duration(millis) * time.Millisecond
}

// shadowPusher mirrors every batch to a second fanout endpoint (Phase C A/B).
// The primary result is returned untouched; the shadow call is fire-and-forget
// so a slow or broken shadow can never add latency or fail a send.
type shadowPusher struct {
	primary pipeline.Pusher
	shadow  pipeline.Pusher
}

func (p shadowPusher) PushBatch(ctx context.Context, events []pipeline.Event) error {
	err := p.primary.PushBatch(ctx, events)
	if p.shadow != nil && len(events) > 0 {
		cp := append([]pipeline.Event(nil), events...)
		go func() {
			sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if serr := p.shadow.PushBatch(sctx, cp); serr != nil {
				observability.RecordShadowPush("error")
			} else {
				observability.RecordShadowPush("ok")
			}
		}()
	}
	return err
}

// gatewayPusher adapts gatewayclient.Client to pipeline.Pusher: one pipeline
// batch becomes ONE BatchPushEvents RPC per gateway instance (issue #704 P1).
type gatewayPusher struct {
	client *gatewayclient.Client
}

func (p gatewayPusher) PushBatch(ctx context.Context, events []pipeline.Event) error {
	if len(events) == 0 {
		return nil
	}
	requests := make([]gatewayclient.Request, len(events))
	for i, event := range events {
		requests[i] = gatewayclient.Request{
			ConversationID: event.ConversationID,
			RecipientIDs:   event.RecipientIDs,
			EventJSON:      event.Payload,
			EventType:      event.EventType,
			TraceID:        event.TraceID,
		}
	}
	_, err := p.client.BroadcastBatch(ctx, requests)
	return err
}

// resolveGatewayTarget 读取 gateway 下行推送目标：env MESSAGES_GATEWAY_TARGET
// 优先，yaml 兜底。两者都空时返回空串，由调用方 fail-loud（禁止静默默认值）。
//
// env 优先是刻意的：同一套 etc/*.yaml 既用于生产也用于 UAT，UAT 的 configmap
// 是服务端按 *-uat 改名后的副本，像 Gateway.Target 这种 DNS 值很容易在复制时
// 漏改，继续指向生产 gateway。UAT 的 msg-rpc 一旦把下行推送广播到生产
// gateway，recipient 只会在生产 Pod 上得到 routed/offline（RPC 仍成功），
// 用户的 WS 连接却在 msg-gateway-uat 上，于是消息已落库、页面却收不到实时帧。
// 把 env 作为权威覆盖后，每个环境的 Deployment 清单（deploy/k8s/uat.yaml）
// 才是该环境推送目标的唯一真源，configmap 副本再次漂移也不会静默丢推送。
func resolveGatewayTarget(cfg config.GatewayConfig) string {
	return firstNonEmpty(strings.TrimSpace(os.Getenv("MESSAGES_GATEWAY_TARGET")), strings.TrimSpace(os.ExpandEnv(cfg.Target)))
}

// resolvePipelineConfig 解析进程内管道参数，env MESSAGES_PIPELINE_BUFFER /
// MESSAGES_PIPELINE_WORKERS 覆盖 yaml（target-architecture-v2 §8）；非法值启动失败。
//
// state lane（issue #704 state-fanout）的容量/worker/批大小此前只存在于 yaml，
// 没有接入 pipeline.Config，等于始终跑包内默认值。这里一并接入，并支持
// MESSAGES_PIPELINE_STATE_{BUFFER,WORKERS,BATCH_SIZE,ENQUEUE_TIMEOUT_MS} 覆盖，
// 让「把 batch 调到 64/128」成为部署配置而不是改代码。
func resolvePipelineConfig(cfg config.PipelineConfig) pipeline.Config {
	out := pipeline.Config{
		Buffer:         cfg.Buffer,
		Workers:        cfg.Workers,
		StateBuffer:    cfg.StateBuffer,
		StateWorkers:   cfg.StateWorkers,
		StateBatchSize: cfg.StateBatchSize,
	}
	out.Buffer = positiveIntEnv("MESSAGES_PIPELINE_BUFFER", out.Buffer)
	out.Workers = positiveIntEnv("MESSAGES_PIPELINE_WORKERS", out.Workers)
	out.StateBuffer = positiveIntEnv("MESSAGES_PIPELINE_STATE_BUFFER", out.StateBuffer)
	out.StateWorkers = positiveIntEnv("MESSAGES_PIPELINE_STATE_WORKERS", out.StateWorkers)
	out.StateBatchSize = positiveIntEnv("MESSAGES_PIPELINE_STATE_BATCH_SIZE", out.StateBatchSize)
	stateEnqueueTimeoutMs := positiveIntEnv("MESSAGES_PIPELINE_STATE_ENQUEUE_TIMEOUT_MS", cfg.StateEnqueueTimeoutMs)
	if stateEnqueueTimeoutMs > 0 {
		out.StateEnqueueTimeout = time.Duration(stateEnqueueTimeoutMs) * time.Millisecond
	}
	if cfg.EnqueueTimeoutMillis > 0 {
		out.EnqueueTimeout = time.Duration(cfg.EnqueueTimeoutMillis) * time.Millisecond
	}
	if cfg.DrainTimeoutMillis > 0 {
		out.DrainTimeout = time.Duration(cfg.DrainTimeoutMillis) * time.Millisecond
	}
	return out
}

// positiveIntEnv returns the positive integer in name when set, and current
// otherwise. An invalid or non-positive value aborts startup (configuration
// errors must be loud, not silently fall back to a default).
func positiveIntEnv(name string, current int) int {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return current
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		log.Fatalf("invalid %s %q: must be a positive integer", name, value)
	}
	return parsed
}

// resolveWriteBatchConfig 解析同会话组提交参数；env 覆盖 yaml（非法值启动失败）。
// 回滚开关：MESSAGES_WRITE_BATCH_MAX=1（逐条）与 MESSAGES_WRITE_BATCH_WINDOW_MS=-1
// （不等窗口）可以分开使用，两者都只影响批量，不改变 SQL 语义。
// 号段开关：MESSAGES_WRITE_BATCH_SEGMENT_SIZE（0=关闭，默认；>0 必须 ≥ MaxBatch）。
func resolveWriteBatchConfig(cfg config.WriteBatchConfig) writebatch.Config {
	out := writebatch.Config{
		MaxBatch:    cfg.MaxBatch,
		Attempts:    cfg.Attempts,
		SegmentSize: cfg.SegmentSize,
	}
	if cfg.WindowMillis != 0 {
		out.Window = time.Duration(cfg.WindowMillis) * time.Millisecond
	}
	if cfg.TxTimeoutMillis > 0 {
		out.TxTimeout = time.Duration(cfg.TxTimeoutMillis) * time.Millisecond
	}

	if value := strings.TrimSpace(os.Getenv("MESSAGES_WRITE_BATCH_WINDOW_MS")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			log.Fatalf("invalid MESSAGES_WRITE_BATCH_WINDOW_MS %q: must be an integer (negative disables waiting)", value)
		}
		out.Window = time.Duration(parsed) * time.Millisecond
	}
	if value := strings.TrimSpace(os.Getenv("MESSAGES_WRITE_BATCH_MAX")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed <= 0 {
			log.Fatalf("invalid MESSAGES_WRITE_BATCH_MAX %q: must be a positive integer", value)
		}
		out.MaxBatch = parsed
	}
	if value := strings.TrimSpace(os.Getenv("MESSAGES_WRITE_BATCH_TX_TIMEOUT_MS")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed <= 0 {
			log.Fatalf("invalid MESSAGES_WRITE_BATCH_TX_TIMEOUT_MS %q: must be a positive integer", value)
		}
		out.TxTimeout = time.Duration(parsed) * time.Millisecond
	}
	if value := strings.TrimSpace(os.Getenv("MESSAGES_WRITE_BATCH_ATTEMPTS")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed <= 0 {
			log.Fatalf("invalid MESSAGES_WRITE_BATCH_ATTEMPTS %q: must be a positive integer", value)
		}
		out.Attempts = parsed
	}
	if value := strings.TrimSpace(os.Getenv("MESSAGES_WRITE_BATCH_SEGMENT_SIZE")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 {
			log.Fatalf("invalid MESSAGES_WRITE_BATCH_SEGMENT_SIZE %q: must be a non-negative integer (0 disables seq segments)", value)
		}
		out.SegmentSize = parsed
	}
	// 校验必须在所有 env 覆盖之后：MaxBatch 可能来自 yaml、env 或包默认值。
	if out.SegmentSize < 0 {
		log.Fatalf("invalid WriteBatch.SegmentSize %d: must be 0 (disabled) or a positive integer", out.SegmentSize)
	}
	maxBatch := out.MaxBatch
	if maxBatch <= 0 {
		maxBatch = writebatch.DefaultMaxBatch
	}
	if out.SegmentSize > 0 && out.SegmentSize < maxBatch {
		log.Fatalf("invalid WriteBatch.SegmentSize %d (MESSAGES_WRITE_BATCH_SEGMENT_SIZE): must be 0 (disabled) or >= MaxBatch %d", out.SegmentSize, maxBatch)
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
