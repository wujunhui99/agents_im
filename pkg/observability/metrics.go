package observability

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	MetricMessageSends     = "agents_im_message_sends_total"
	MetricDeliveryAttempts = "agents_im_delivery_attempts_total"
	MetricTransferEvents   = "agents_im_transfer_events_total"
	MetricWebSocketCurrent = "agents_im_websocket_connections"
	MetricWebSocketEvents  = "agents_im_websocket_connection_events_total"
	MetricHTTPRequests     = "agents_im_http_requests_total"
	MetricPushOnline       = "agents_im_push_online_total"
	MetricPushOffline      = "agents_im_push_offline_total"

	// In-process messages delivery pipeline (messages): admission depth + enqueue
	// outcomes + per-message gateway delivery result.
	MetricPipelineDepth    = "agents_im_messages_pipeline_depth"
	MetricPipelineEnqueued = "agents_im_messages_pipeline_enqueued_total"
	MetricPipelineDropped  = "agents_im_messages_pipeline_dropped_total"
	MetricMessageDelivery  = "agents_im_messages_delivery_total"
	// 群成员校验缓存（messages SendMessage）：hit/miss/error。error 表示 Redis 不可用
	// 后回退到 groups-rpc（fail-open，不拒绝消息）。
	MetricGroupMemberCache = "agents_im_group_member_cache_total"
	// 两阶段写的异步状态落库（可见态/已读态/会话末条消息）结果。
	MetricMessageStateApply = "agents_im_messages_state_apply_total"
	// 状态 lane 的队列深度 + 每次 ApplyBatch 的规模/耗时/结果（issue #704
	// state-fanout）。rows 是去重后的 user_conversation_states 行数，
	// update_conversations 是合并后 conversation_threads UPDATE 的条数（每会话 1 条），
	// fanout_recipients 是每条消息的 VisibleUserIDs 数。
	MetricStateDepth               = "agents_im_messages_state_depth"
	MetricStateBatchEvents         = "agents_im_messages_state_batch_events"
	MetricStateBatchRows           = "agents_im_messages_state_batch_rows"
	MetricStateApplyDuration       = "agents_im_messages_state_apply_duration_seconds"
	MetricFanoutRecipients         = "agents_im_messages_fanout_recipients"
	MetricStateUpdateConversations = "agents_im_messages_state_update_conversations"
	// 单聊好友关系缓存（messages SendMessage）：hit/miss/error。
	MetricRelationCache = "agents_im_relation_cache_total"
	// messages 群成员 / 单聊关系的进程内 L1 缓存：kind=group|relation，result=hit|miss。
	// miss 表示该次查询回源 Redis（L2），因此 hit/miss 直接反映被省掉的 Redis GET。
	MetricLocalCache = "agents_im_msg_cache_l1_total"
	// 批量推送（issue #704 P1）每一批的事件数：push batch size / write batch size。
	// 前者验证下行 RPC 合并效果（1 批 = 1 次 BatchPushEvents），后者验证同会话组提交。
	MetricPushBatchSize  = "agents_im_messages_push_batch_size"
	MetricWriteBatchSize = "agents_im_messages_write_batch_size"
	// 可选的 Redis-Stream 异步写链路（issue #704，MESSAGES_ASYNC_WRITE=redis-stream）。
	// enqueued/persisted/failed 是消息条数；lag 是 16 个分片的 XINFO GROUPS lag 之和
	// （无法计算时退回 XLEN；ack 后条目会被 XDEL，所以 XLEN 也是真实积压），
	// pending 是各分片 PEL 条数之和。
	MetricAsyncWriteEnqueued     = "agents_im_async_write_enqueued_total"
	MetricAsyncWritePersisted    = "agents_im_async_write_persisted_total"
	MetricAsyncWriteDeduplicated = "agents_im_async_write_deduplicated_total"
	MetricAsyncWriteFailed       = "agents_im_async_write_failed_total"
	MetricAsyncWriteLag          = "agents_im_async_write_lag"
	MetricAsyncWritePending      = "agents_im_async_write_pending"

	// Postgres seq 号段预分配（issue #704，writebatch.Config.SegmentSize）：每成功
	// 领到一个新号段 +1。关闭时恒为 0；开启后 ≈ 消息数 / SegmentSize，也就是每
	// SegmentSize 条消息才做一次 `update ... max_seq + N returning max_seq`。
	MetricSeqSegmentAlloc = "agents_im_messages_seq_segment_alloc_total"

	// Redis seq 分配器（issue #704 方案 B，SeqAllocator.Backend=redis）：
	//   redis_total     每成功从 Redis 领到一个 seq 区间 +1（按批，不按消息）；
	//   fallback_total  OnRedisError=fallback_postgres 时每次回退到 PG 行锁分配 +1；
	//   errors_total    每次 Redis 分配失败 +1（fail 和 fallback 都计）；
	//   wasted_seqs_total  Redis 已分配、但对应批次事务回滚而未写入的 seq 条数
	//                   （INCRBY 不回滚，这些号成为空洞）。
	MetricSeqAllocatorRedis      = "agents_im_seq_allocator_redis_total"
	MetricSeqAllocatorFallback   = "agents_im_seq_allocator_fallback_total"
	MetricSeqAllocatorErrors     = "agents_im_seq_allocator_errors_total"
	MetricSeqAllocatorWastedSeqs = "agents_im_seq_allocator_wasted_seqs_total"

	// WebSocket 二进制协议（issue #704 P2）：帧计数按方向/编码拆分，
	// events_per_frame 直方图验证下行合并窗口的实际批大小。
	MetricWSFrames         = "agents_im_ws_frames_total"
	MetricWSEventsPerFrame = "agents_im_ws_events_per_frame"

	// Gateway jti 会话校验的进程内正向缓存（issue #704 perf round2）：hit/miss。
	// miss 表示回源 Redis；负结果不缓存，所以该比例也反映真实 Redis 校验量。
	MetricGatewaySessionCache = "gateway_session_cache_total"

	// public_id enrichment 的进程内缓存（issue #704 publicmap-cache）：messages 读/投递
	// 路径把 sender/receiver/group/trigger 的内部 id 映射成 public_id，未命中时一次批量
	// 查询 PostgreSQL 的 accounts/groups/messages。hit/miss 按实体种类计，hit 直接被省掉
	// 的目录查询；negative 是"查不到"的短 TTL 负缓存命中（避免不存在的 id 反复穿透）。
	// size 是当前条目数（含未惰性清理的过期条目，仅用于容量观测）。
	MetricPublicMapCacheHit      = "agents_im_publicmap_cache_hit_total"
	MetricPublicMapCacheMiss     = "agents_im_publicmap_cache_miss_total"
	MetricPublicMapCacheNegative = "agents_im_publicmap_cache_negative_total"
	MetricPublicMapCacheEvict    = "agents_im_publicmap_cache_evict_total"
	MetricPublicMapCacheSize     = "agents_im_publicmap_cache_size"

	defaultUnknownLabelValue = "unknown"

	// LocalCacheKindGroup / LocalCacheKindRelation are the "kind" label values of
	// MetricLocalCache, one per messages L1 cache.
	LocalCacheKindGroup    = "group"
	LocalCacheKindRelation = "relation"

	// PublicMapCacheKindAccount / Group / Message are the "kind" label values of
	// the public-map enrichment cache metrics, one per cached Directory lookup.
	PublicMapCacheKindAccount = "account"
	PublicMapCacheKindGroup   = "group"
	PublicMapCacheKindMessage = "message"
)

// registry holds only the agents_im business metrics so /metrics output stays
// equivalent to the previous self-implemented exposition (no default Go/process
// collectors). promhttp serves it in the standard Prometheus text format.
var registry = prometheus.NewRegistry()

var (
	messageSends = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricMessageSends,
		Help: "Message send attempts by status and chat type.",
	}, []string{"status", "chat_type"})

	deliveryAttempts = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricDeliveryAttempts,
		Help: "Gateway delivery attempts by result status.",
	}, []string{"status"})

	transferEvents = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricTransferEvents,
		Help: "Message transfer worker events by processing result.",
	}, []string{"result"})

	websocketConnections = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: MetricWebSocketCurrent,
		Help: "Current WebSocket connection count in this process.",
	})

	websocketEvents = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricWebSocketEvents,
		Help: "WebSocket connection lifecycle events.",
	}, []string{"event"})

	httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricHTTPRequests,
		Help: "HTTP requests by method, path, and status code.",
	}, []string{"method", "path", "status"})

	shadowPush = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agents_im_shadow_push_total",
		Help: "Shadow fanout pushes by result (ok/error).",
	}, []string{"result"})
	pushOnline = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricPushOnline,
		Help: "Online push recipients by gateway broadcast result (delivered/offline).",
	}, []string{"result"})

	pushOffline = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricPushOffline,
		Help: "Offline (vendor) push recipients by channel and result.",
	}, []string{"channel", "result"})

	pipelineDepth = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: MetricPipelineDepth,
		Help: "Current number of delivery events waiting in the messages pipeline admission queue.",
	})

	pipelineEnqueued = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricPipelineEnqueued,
		Help: "Delivery events accepted into the messages pipeline.",
	})

	pipelineDropped = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricPipelineDropped,
		Help: "Delivery events dropped after persistence (enqueue timeout or shutdown); clients recover via PullMessages.",
	})

	messageDelivery = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricMessageDelivery,
		Help: "Messages pipeline gateway delivery attempts by result (delivered/failed).",
	}, []string{"result"})

	groupMemberCache = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricGroupMemberCache,
		Help: "Group member set cache lookups by result (hit/miss/error).",
	}, []string{"result"})

	messageStateApply = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricMessageStateApply,
		Help: "Async message state applications by result (applied/inline/retried/failed).",
	}, []string{"result"})

	stateDepth = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: MetricStateDepth,
		Help: "Current number of deferred state events waiting in the messages state lane admission queue.",
	})

	stateBatchEvents = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    MetricStateBatchEvents,
		Help:    "Deferred state events carried by one ApplyBatch transaction.",
		Buckets: []float64{1, 2, 4, 8, 16, 32, 64, 128},
	})

	stateBatchRows = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    MetricStateBatchRows,
		Help:    "Distinct user_conversation_states rows one ApplyBatch writes (after per-user dedupe).",
		Buckets: []float64{1, 8, 32, 64, 128, 256, 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536},
	})

	stateApplyDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    MetricStateApplyDuration,
		Help:    "Wall-clock duration of one ApplyBatch attempt, by result (applied/failed).",
		Buckets: []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
	}, []string{"result"})

	fanoutRecipients = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    MetricFanoutRecipients,
		Help:    "VisibleUserIDs carried by one fanout message (recipient count of the state write).",
		Buckets: []float64{1, 2, 4, 8, 16, 32, 64, 128, 200, 256, 512, 1024},
	})

	stateUpdateConversations = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    MetricStateUpdateConversations,
		Help:    "conversation_threads UPDATE statements issued by one ApplyBatch (one per distinct conversation).",
		Buckets: []float64{1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024},
	})

	relationCache = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricRelationCache,
		Help: "Single-chat friendship cache lookups by result (hit/miss/error).",
	}, []string{"result"})

	localCache = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricLocalCache,
		Help: "In-process L1 cache lookups for membership and relation checks by kind and result (hit/miss).",
	}, []string{"kind", "result"})

	gatewaySessionCache = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricGatewaySessionCache,
		Help: "Gateway jti session validation cache lookups by result (hit/miss).",
	}, []string{"result"})

	publicMapCacheHit = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricPublicMapCacheHit,
		Help: "public id enrichment cache hits by entity kind (account/group/message); a hit avoids the PostgreSQL directory query.",
	}, []string{"kind"})

	publicMapCacheMiss = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricPublicMapCacheMiss,
		Help: "public id enrichment cache misses by entity kind (not served from the cache; concurrent identical misses collapse into one PostgreSQL query, and negative results are cached briefly).",
	}, []string{"kind"})

	publicMapCacheNegative = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricPublicMapCacheNegative,
		Help: "public id enrichment negative cache hits by entity kind (the id was looked up, found absent, and served from the short negative TTL).",
	}, []string{"kind"})

	publicMapCacheEvict = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricPublicMapCacheEvict,
		Help: "public id enrichment cache entries dropped by the LRU capacity bound, by entity kind (TTL expiry is not an eviction).",
	}, []string{"kind"})

	publicMapCacheSize = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: MetricPublicMapCacheSize,
		Help: "Current number of entries in the public id enrichment cache by entity kind.",
	}, []string{"kind"})

	pushBatchSize = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    MetricPushBatchSize,
		Help:    "Delivery events carried by one gateway push RPC (issue #704 P1 batch push).",
		Buckets: []float64{1, 2, 4, 8, 16, 32, 64},
	})

	writeBatchSize = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    MetricWriteBatchSize,
		Help:    "Messages rows committed by one write-path transaction (per-conversation group commit).",
		Buckets: []float64{1, 2, 4, 8, 16, 32, 64},
	})

	seqSegmentAlloc = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricSeqSegmentAlloc,
		Help: "Seq segments reserved from Postgres by the messages write path (writebatch.Config.SegmentSize; one update per segment).",
	})

	seqAllocatorRedis = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricSeqAllocatorRedis,
		Help: "Seq ranges (not messages) allocated from Redis INCRBY by the messages write path.",
	})

	seqAllocatorFallback = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricSeqAllocatorFallback,
		Help: "Batches whose Redis seq allocation failed and fell back to the Postgres conversation-row allocator (OnRedisError=fallback_postgres).",
	})

	seqAllocatorErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricSeqAllocatorErrors,
		Help: "Redis seq allocation failures (counted for both fail-closed and fallback modes).",
	})

	seqAllocatorWastedSeqs = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricSeqAllocatorWastedSeqs,
		Help: "Seqs allocated from Redis INCRBY whose batch transaction rolled back (permanent holes; INCRBY is not rolled back).",
	})

	asyncWriteEnqueued = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricAsyncWriteEnqueued,
		Help: "Messages accepted by the Redis-Stream async write producer (acked with seq 0).",
	})

	asyncWritePersisted = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricAsyncWritePersisted,
		Help: "Messages committed to Postgres by the Redis-Stream async write consumer.",
	})

	asyncWriteDeduplicated = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricAsyncWriteDeduplicated,
		Help: "Async write consumer deliveries resolved by the idempotency key (at-least-once replay, nothing written).",
	})

	asyncWriteFailed = prometheus.NewCounter(prometheus.CounterOpts{
		Name: MetricAsyncWriteFailed,
		Help: "Messages the async write consumer could not persist (left pending for XAUTOCLAIM) or could not decode.",
	})

	asyncWriteLag = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: MetricAsyncWriteLag,
		Help: "Approximate async write backlog: sum of XLEN over the per-conversation streams.",
	})

	asyncWritePending = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: MetricAsyncWritePending,
		Help: "Async write consumer pending entries (PEL) across all stream shards.",
	})

	wsFrames = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricWSFrames,
		Help: "WebSocket frames by direction (inbound/outbound) and wire encoding (json/pb).",
	}, []string{"direction", "encoding"})

	wsEventsPerFrame = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    MetricWSEventsPerFrame,
		Help:    "Server events carried by one WebSocket frame (binary frames coalesce a flush window).",
		Buckets: []float64{1, 2, 3, 4, 8, 16, 32, 64, 128},
	})
)

func init() {
	registry.MustRegister(
		messageSends,
		deliveryAttempts,
		transferEvents,
		websocketConnections,
		websocketEvents,
		httpRequests,
		pushOnline,
		shadowPush,
		pushOffline,
		pipelineDepth,
		pipelineEnqueued,
		pipelineDropped,
		messageDelivery,
		groupMemberCache,
		messageStateApply,
		stateDepth,
		stateBatchEvents,
		stateBatchRows,
		stateApplyDuration,
		fanoutRecipients,
		stateUpdateConversations,
		relationCache,
		localCache,
		gatewaySessionCache,
		publicMapCacheHit,
		publicMapCacheMiss,
		publicMapCacheNegative,
		publicMapCacheEvict,
		publicMapCacheSize,
		pushBatchSize,
		writeBatchSize,
		seqSegmentAlloc,
		seqAllocatorRedis,
		seqAllocatorFallback,
		seqAllocatorErrors,
		seqAllocatorWastedSeqs,
		asyncWriteEnqueued,
		asyncWritePersisted,
		asyncWriteDeduplicated,
		asyncWriteFailed,
		asyncWriteLag,
		asyncWritePending,
		wsFrames,
		wsEventsPerFrame,
	)
}

// RegisterCollectors adds collectors to the shared business-metrics registry so a
// service can expose its own domain metrics without teaching this package about
// them. Registered collectors show up on the same /metrics endpoint.
func RegisterCollectors(collectors ...prometheus.Collector) {
	for _, collector := range collectors {
		if collector == nil {
			continue
		}
		registry.MustRegister(collector)
	}
}

// SetPipelineDepth publishes the current admission-queue length.
func SetPipelineDepth(depth int) {
	if depth < 0 {
		depth = 0
	}
	pipelineDepth.Set(float64(depth))
}

// RecordPipelineEnqueued counts one delivery event accepted into the pipeline.
func RecordPipelineEnqueued() {
	pipelineEnqueued.Inc()
}

// RecordPipelineDropped counts one persisted message whose delivery event was
// dropped (enqueue timeout or shutdown). The message stays durable; clients
// reconcile through pull_messages.
func RecordPipelineDropped() {
	pipelineDropped.Inc()
}

// RecordGroupMemberCache counts one group member cache lookup by result
// (hit / miss / error). error means Redis was unusable and the write path fell
// back to groups-rpc.
func RecordGroupMemberCache(result string) {
	groupMemberCache.WithLabelValues(labelValue(result)).Inc()
}

// RecordRelationCache counts one single-chat friendship cache lookup by result
// (hit / miss / error). error means Redis was unusable and the write path fell
// back to friends-rpc.
func RecordRelationCache(result string) {
	relationCache.WithLabelValues(labelValue(result)).Inc()
}

// RecordLocalCache counts one process-local L1 lookup for kind (group / relation)
// by result (hit / miss). miss means membership/relation was read from Redis.
func RecordLocalCache(kind, result string) {
	localCache.WithLabelValues(labelValue(kind), labelValue(result)).Inc()
}

// RecordGatewaySessionCache counts one jti session validation cache lookup by
// result (hit / miss). miss means the validation went to Redis.
func RecordGatewaySessionCache(result string) {
	gatewaySessionCache.WithLabelValues(labelValue(result)).Inc()
}

// RecordPublicMapCacheHit counts one public-id enrichment lookup served from the
// process cache, so the equivalent PostgreSQL directory query did not run.
func RecordPublicMapCacheHit(kind string) {
	publicMapCacheHit.WithLabelValues(labelValue(kind)).Inc()
}

// RecordPublicMapCacheMiss counts one public-id enrichment lookup that had to go
// to the PostgreSQL directory.
func RecordPublicMapCacheMiss(kind string) {
	publicMapCacheMiss.WithLabelValues(labelValue(kind)).Inc()
}

// RecordPublicMapCacheNegative counts one negative (id not found) cache hit. It is
// also counted as a hit: both avoid the directory query.
func RecordPublicMapCacheNegative(kind string) {
	publicMapCacheNegative.WithLabelValues(labelValue(kind)).Inc()
}

// RecordPublicMapCacheEvict counts entries dropped by the public-id cache's LRU
// capacity bound. A steadily growing value means the configured capacity is
// below the working set; TTL expiries are deliberately not counted here.
func RecordPublicMapCacheEvict(kind string, count int) {
	if count <= 0 {
		return
	}
	publicMapCacheEvict.WithLabelValues(labelValue(kind)).Add(float64(count))
}

// SetPublicMapCacheSize publishes the current entry count of one public-id cache.
func SetPublicMapCacheSize(kind string, size int) {
	if size < 0 {
		size = 0
	}
	publicMapCacheSize.WithLabelValues(labelValue(kind)).Set(float64(size))
}

// RecordMessageStateApply counts one application of the messages write path's
// deferred state rows by result (applied / retried / failed / inline).
func RecordMessageStateApply(result string) {
	messageStateApply.WithLabelValues(labelValue(result)).Inc()
}

// SetStatePipelineDepth publishes the current deferred-state admission queue
// length (issue #704 state-fanout).
func SetStatePipelineDepth(depth int) {
	if depth < 0 {
		depth = 0
	}
	stateDepth.Set(float64(depth))
}

// ObserveStateBatch records one ApplyBatch attempt: how many state events it
// carried, how many distinct state rows survived the per-user dedupe, and how
// many conversation_threads UPDATEs the per-conversation fold produced.
func ObserveStateBatch(events, rows, conversations int) {
	if events > 0 {
		stateBatchEvents.Observe(float64(events))
	}
	if rows > 0 {
		stateBatchRows.Observe(float64(rows))
	}
	if conversations > 0 {
		stateUpdateConversations.Observe(float64(conversations))
	}
}

// ObserveStateApplyDuration records the wall-clock cost of one ApplyBatch
// attempt. result is applied or failed.
func ObserveStateApplyDuration(duration time.Duration, result string) {
	stateApplyDuration.WithLabelValues(labelValue(result)).Observe(duration.Seconds())
}

// ObserveFanoutRecipients records the recipient count of one fanout message
// (len(VisibleUserIDs)), which is also the number of state rows a first send has
// to create.
func ObserveFanoutRecipients(count int) {
	if count <= 0 {
		return
	}
	fanoutRecipients.Observe(float64(count))
}

// RecordMessageDelivery counts one pipeline delivery attempt by result
// (delivered / failed).
// RecordShadowPush counts a shadow fanout attempt (Phase C A/B).
func RecordShadowPush(result string) {
	shadowPush.WithLabelValues(labelValue(result)).Inc()
}

func RecordMessageDelivery(result string) {
	messageDelivery.WithLabelValues(labelValue(result)).Inc()
}

// ObservePushBatch records how many delivery events one gateway push RPC carried
// (issue #704 P1: 1 batch = 1 BatchPushEvents per gateway instance).
func ObservePushBatch(size int) {
	if size <= 0 {
		return
	}
	pushBatchSize.Observe(float64(size))
}

// ObserveWriteBatch records how many messages rows one write-path transaction
// committed (1 = no batching, >1 = per-conversation group commit).
func ObserveWriteBatch(size int) {
	if size <= 0 {
		return
	}
	writeBatchSize.Observe(float64(size))
}

// RecordSeqSegmentAlloc counts one Postgres seq segment reservation (the
// allocation statement succeeded; a later rollback of the batch does not
// decrement it).
// With writebatch.Config.SegmentSize = 100 it grows roughly once per 100
// messages instead of once per batch; a process that is restarted before
// exhausting a segment reserves a new one on its first write (the unused seqs of
// the old segment become holes).
func RecordSeqSegmentAlloc() {
	seqSegmentAlloc.Inc()
}

// RecordSeqAllocatorRedis counts one successfully allocated Redis seq range.
// The label-free counter mirrors the Postgres seq segment counter: with the
// default 3ms/32 write batch it grows once per batch, not once per message.
func RecordSeqAllocatorRedis() {
	seqAllocatorRedis.Inc()
}

// RecordSeqAllocatorFallback counts one batch that fell back to the Postgres
// conversation-row allocator because Redis could not allocate
// (SeqAllocator.OnRedisError=fallback_postgres).
func RecordSeqAllocatorFallback() {
	seqAllocatorFallback.Inc()
}

// RecordSeqAllocatorError counts one failed Redis seq allocation, regardless of
// whether the batch then failed (fail) or fell back to Postgres.
func RecordSeqAllocatorError() {
	seqAllocatorErrors.Inc()
}

// RecordSeqAllocatorWastedSeqs counts seqs that Redis allocated but whose batch
// transaction rolled back. INCRBY has no rollback (rolling it back would let a
// concurrent writer reuse the numbers), so these seqs are permanent holes.
func RecordSeqAllocatorWastedSeqs(n int64) {
	if n <= 0 {
		return
	}
	seqAllocatorWastedSeqs.Add(float64(n))
}

// RecordAsyncWriteEnqueued counts messages accepted by the async write producer.
func RecordAsyncWriteEnqueued() {
	asyncWriteEnqueued.Inc()
}

// RecordAsyncWritePersisted counts messages the async write consumer committed.
func RecordAsyncWritePersisted(n int) {
	if n <= 0 {
		return
	}
	asyncWritePersisted.Add(float64(n))
}

// RecordAsyncWriteDeduplicated counts replayed async messages resolved by the
// idempotency key (no new row written).
func RecordAsyncWriteDeduplicated(n int) {
	if n <= 0 {
		return
	}
	asyncWriteDeduplicated.Add(float64(n))
}

// RecordAsyncWriteFailed counts async messages that could not be persisted or
// decoded. Failed entries stay in the consumer group's PEL (except poison
// entries, which are acked) and are retried by XAUTOCLAIM.
func RecordAsyncWriteFailed(n int) {
	if n <= 0 {
		return
	}
	asyncWriteFailed.Add(float64(n))
}

// SetAsyncWriteLag publishes the approximate stream backlog (sum of XLEN).
func SetAsyncWriteLag(lag int64) {
	if lag < 0 {
		lag = 0
	}
	asyncWriteLag.Set(float64(lag))
}

// SetAsyncWritePending publishes the consumer group's pending-entry count.
func SetAsyncWritePending(pending int64) {
	if pending < 0 {
		pending = 0
	}
	asyncWritePending.Set(float64(pending))
}

// RecordWSFrame counts one WebSocket frame by direction (inbound/outbound) and
// wire encoding (json legacy text / pb binary protobuf).
func RecordWSFrame(direction, encoding string) {
	wsFrames.WithLabelValues(labelValue(direction), labelValue(encoding)).Inc()
}

// ObserveWSEventsPerFrame records how many server events one outbound frame
// carried; JSON frames always carry one, binary frames carry a coalesced batch.
func ObserveWSEventsPerFrame(size int) {
	if size <= 0 {
		return
	}
	wsEventsPerFrame.Observe(float64(size))
}

// RecordPushOnline counts online push recipients by broadcast result
// (result: delivered / offline).
func RecordPushOnline(result string, n int) {
	if n <= 0 {
		return
	}
	pushOnline.WithLabelValues(labelValue(result)).Add(float64(n))
}

// RecordPushOffline counts offline (vendor) push recipients by channel + result.
func RecordPushOffline(channel, result string, n int) {
	if n <= 0 {
		return
	}
	pushOffline.WithLabelValues(labelValue(channel), labelValue(result)).Add(float64(n))
}

func MetricsHandler() http.HandlerFunc {
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP
}

func RecordMessageSend(status string, chatType string) {
	messageSends.WithLabelValues(labelValue(status), labelValue(chatType)).Inc()
}

func RecordDeliveryAttempt(status string) {
	deliveryAttempts.WithLabelValues(labelValue(status)).Inc()
}

func SetWebSocketConnections(count int) {
	if count < 0 {
		count = 0
	}
	websocketConnections.Set(float64(count))
}

func RecordWebSocketConnectionEvent(event string) {
	websocketEvents.WithLabelValues(labelValue(event)).Inc()
}

func RecordHTTPRequest(method string, path string, status int) {
	httpRequests.WithLabelValues(strings.ToUpper(labelValue(method)), metricPath(path), strconv.Itoa(status)).Inc()
}

func labelValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultUnknownLabelValue
	}
	value = strings.ToLower(value)
	replacer := strings.NewReplacer(" ", "_", "-", "_", ".", "_", "/", "_")
	return replacer.Replace(value)
}

func metricPath(path string) string {
	path = strings.TrimSpace(path)
	switch path {
	case "", "/":
		return "root"
	case "/healthz", "/readyz", "/metrics", "/ws":
		return strings.TrimPrefix(path, "/")
	}

	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
		return defaultUnknownLabelValue
	}
	return strings.ToLower(parts[0])
}
