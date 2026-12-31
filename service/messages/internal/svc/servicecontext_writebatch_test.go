package svc

import (
	"testing"

	"github.com/wujunhui99/agents_im/service/messages/internal/config"
)

// TestResolveWriteBatchConfigSegment pins the env wiring of the optional seq
// segment size (issue #704). The deploy yaml ships 0 (disabled); the A/B flips
// it with MESSAGES_WRITE_BATCH_SEGMENT_SIZE without rebuilding.
func TestResolveWriteBatchConfigSegment(t *testing.T) {
	t.Setenv("MESSAGES_WRITE_BATCH_SEGMENT_SIZE", "100")

	resolved := resolveWriteBatchConfig(config.WriteBatchConfig{MaxBatch: 32})
	if resolved.SegmentSize != 100 {
		t.Fatalf("SegmentSize = %d, want 100 from MESSAGES_WRITE_BATCH_SEGMENT_SIZE", resolved.SegmentSize)
	}

	// env 覆盖 yaml 的默认 0；显式 0 也来自 env（回滚路径）。
	t.Setenv("MESSAGES_WRITE_BATCH_SEGMENT_SIZE", "0")
	resolved = resolveWriteBatchConfig(config.WriteBatchConfig{SegmentSize: 100, MaxBatch: 32})
	if resolved.SegmentSize != 0 {
		t.Fatalf("SegmentSize = %d, want 0 from the env rollback switch", resolved.SegmentSize)
	}
}
