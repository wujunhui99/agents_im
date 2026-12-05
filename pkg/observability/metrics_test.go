package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricsHandlerExposesPrometheusText(t *testing.T) {
	RecordMessageSend("accepted", "single")
	RecordDeliveryAttempt("delivered")
	RecordDeliveryAttempt("delivered")
	SetWebSocketConnections(3)
	SetPipelineDepth(42)
	RecordPipelineEnqueued()
	RecordPipelineDropped()
	RecordMessageDelivery("delivered")
	RecordMessageDelivery("failed")
	RecordLocalCache(LocalCacheKindGroup, "hit")
	RecordLocalCache(LocalCacheKindGroup, "hit")
	RecordLocalCache(LocalCacheKindRelation, "miss")
	RecordPublicMapCacheHit(PublicMapCacheKindAccount)
	RecordPublicMapCacheHit(PublicMapCacheKindAccount)
	RecordPublicMapCacheMiss(PublicMapCacheKindGroup)
	RecordPublicMapCacheNegative(PublicMapCacheKindMessage)
	RecordPublicMapCacheEvict(PublicMapCacheKindGroup, 3)
	SetPublicMapCacheSize(PublicMapCacheKindAccount, 42)
	RecordSeqSegmentAlloc()
	RecordSeqAllocatorRedis()
	RecordSeqAllocatorError()
	RecordSeqAllocatorFallback()
	RecordSeqAllocatorWastedSeqs(7)
	SetStatePipelineDepth(12)
	ObserveStateBatch(32, 200, 1)
	ObserveStateApplyDuration(12*time.Millisecond, "applied")
	ObserveFanoutRecipients(200)

	rec := httptest.NewRecorder()
	MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	body := rec.Body.String()
	for _, expected := range []string{
		"# TYPE agents_im_message_sends_total counter",
		`agents_im_message_sends_total{chat_type="single",status="accepted"} 1`,
		`agents_im_delivery_attempts_total{status="delivered"} 2`,
		"agents_im_websocket_connections 3",
		"# TYPE agents_im_messages_pipeline_depth gauge",
		"agents_im_messages_pipeline_depth 42",
		"agents_im_messages_pipeline_enqueued_total 1",
		"agents_im_messages_pipeline_dropped_total 1",
		`agents_im_messages_delivery_total{result="delivered"} 1`,
		`agents_im_messages_delivery_total{result="failed"} 1`,
		"# TYPE agents_im_msg_cache_l1_total counter",
		`agents_im_msg_cache_l1_total{kind="group",result="hit"} 2`,
		`agents_im_msg_cache_l1_total{kind="relation",result="miss"} 1`,
		"# TYPE agents_im_publicmap_cache_hit_total counter",
		`agents_im_publicmap_cache_hit_total{kind="account"} 2`,
		`agents_im_publicmap_cache_miss_total{kind="group"} 1`,
		`agents_im_publicmap_cache_negative_total{kind="message"} 1`,
		`agents_im_publicmap_cache_evict_total{kind="group"} 3`,
		"# TYPE agents_im_publicmap_cache_size gauge",
		`agents_im_publicmap_cache_size{kind="account"} 42`,
		"# TYPE agents_im_messages_seq_segment_alloc_total counter",
		"agents_im_messages_seq_segment_alloc_total 1",
		"# TYPE agents_im_seq_allocator_redis_total counter",
		"agents_im_seq_allocator_redis_total 1",
		"# TYPE agents_im_seq_allocator_fallback_total counter",
		"agents_im_seq_allocator_fallback_total 1",
		"# TYPE agents_im_seq_allocator_errors_total counter",
		"agents_im_seq_allocator_errors_total 1",
		"# TYPE agents_im_seq_allocator_wasted_seqs_total counter",
		"agents_im_seq_allocator_wasted_seqs_total 7",
		"# TYPE agents_im_messages_state_depth gauge",
		"agents_im_messages_state_depth 12",
		"# TYPE agents_im_messages_state_batch_events histogram",
		"agents_im_messages_state_batch_events_count 1",
		"agents_im_messages_state_batch_events_sum 32",
		"# TYPE agents_im_messages_state_batch_rows histogram",
		"agents_im_messages_state_batch_rows_count 1",
		"agents_im_messages_state_batch_rows_sum 200",
		"# TYPE agents_im_messages_state_update_conversations histogram",
		"agents_im_messages_state_update_conversations_count 1",
		"agents_im_messages_state_update_conversations_sum 1",
		"# TYPE agents_im_messages_fanout_recipients histogram",
		"agents_im_messages_fanout_recipients_count 1",
		"agents_im_messages_fanout_recipients_sum 200",
		"# TYPE agents_im_messages_state_apply_duration_seconds histogram",
		`agents_im_messages_state_apply_duration_seconds_count{result="applied"} 1`,
		`agents_im_messages_state_apply_duration_seconds_sum{result="applied"} 0.012`,
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("metrics output missing %q:\n%s", expected, body)
		}
	}
}
