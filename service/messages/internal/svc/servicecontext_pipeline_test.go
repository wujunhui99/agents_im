package svc

import (
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/config"
)

// TestResolvePipelineConfigStateLane pins the fix for a silent config drift: the
// yaml's State* knobs used to be parsed but never copied into pipeline.Config, so
// messages always ran the package defaults. They must now reach the pipeline (and
// the env overrides must win) so the batch size is a deploy knob, not a constant.
func TestResolvePipelineConfigStateLane(t *testing.T) {
	for _, name := range []string{
		"MESSAGES_PIPELINE_BUFFER",
		"MESSAGES_PIPELINE_WORKERS",
		"MESSAGES_PIPELINE_STATE_BUFFER",
		"MESSAGES_PIPELINE_STATE_WORKERS",
		"MESSAGES_PIPELINE_STATE_BATCH_SIZE",
		"MESSAGES_PIPELINE_STATE_ENQUEUE_TIMEOUT_MS",
	} {
		t.Setenv(name, "")
	}

	resolved := resolvePipelineConfig(config.PipelineConfig{
		Buffer:                4096,
		Workers:               8,
		StateBuffer:           8192,
		StateWorkers:          4,
		StateBatchSize:        64,
		StateEnqueueTimeoutMs: 2000,
	})
	if resolved.StateBuffer != 8192 || resolved.StateWorkers != 4 || resolved.StateBatchSize != 64 {
		t.Fatalf("state lane = %d/%d/%d, want 8192/4/64 from the yaml",
			resolved.StateBuffer, resolved.StateWorkers, resolved.StateBatchSize)
	}
	if resolved.StateEnqueueTimeout != 2*time.Second {
		t.Fatalf("StateEnqueueTimeout = %s, want 2s from StateEnqueueTimeoutMs", resolved.StateEnqueueTimeout)
	}

	t.Setenv("MESSAGES_PIPELINE_STATE_BUFFER", "16384")
	t.Setenv("MESSAGES_PIPELINE_STATE_WORKERS", "8")
	t.Setenv("MESSAGES_PIPELINE_STATE_BATCH_SIZE", "128")
	t.Setenv("MESSAGES_PIPELINE_STATE_ENQUEUE_TIMEOUT_MS", "500")
	resolved = resolvePipelineConfig(config.PipelineConfig{
		Buffer: 4096, Workers: 8,
		StateBuffer: 8192, StateWorkers: 4, StateBatchSize: 64, StateEnqueueTimeoutMs: 2000,
	})
	if resolved.StateBuffer != 16384 || resolved.StateWorkers != 8 || resolved.StateBatchSize != 128 {
		t.Fatalf("state lane after env = %d/%d/%d, want 16384/8/128",
			resolved.StateBuffer, resolved.StateWorkers, resolved.StateBatchSize)
	}
	if resolved.StateEnqueueTimeout != 500*time.Millisecond {
		t.Fatalf("StateEnqueueTimeout after env = %s, want 500ms", resolved.StateEnqueueTimeout)
	}
}
