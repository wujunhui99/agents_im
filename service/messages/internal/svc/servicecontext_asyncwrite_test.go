package svc

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/command"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
)

// TestResolveAsyncWriteConfig pins the async write switch: default off (the
// synchronous path), env overrides yaml, and the yaml knobs map onto the
// asyncwrite config.
func TestResolveAsyncWriteConfig(t *testing.T) {
	t.Setenv("MESSAGES_ASYNC_WRITE", "")

	if _, enabled := resolveAsyncWriteConfig(config.AsyncWriteConfig{}); enabled {
		t.Fatal("empty mode must keep the synchronous path")
	}

	// The env switch alone turns it on (deploy yaml keeps Mode empty).
	t.Setenv("MESSAGES_ASYNC_WRITE", "redis-stream")
	resolved, enabled := resolveAsyncWriteConfig(config.AsyncWriteConfig{})
	if !enabled {
		t.Fatal("MESSAGES_ASYNC_WRITE=redis-stream must enable the async path")
	}
	if resolved.Shards != 0 || resolved.BatchSize != 0 {
		t.Fatalf("unset yaml knobs must stay zero (package defaults apply): %+v", resolved)
	}

	// yaml values are mapped; an empty env falls back to the yaml mode.
	t.Setenv("MESSAGES_ASYNC_WRITE", "")
	resolved, enabled = resolveAsyncWriteConfig(config.AsyncWriteConfig{
		Mode:               "redis-stream",
		StreamShards:       8,
		BatchSize:          64,
		MaxLen:             5000,
		Group:              "g",
		ClaimMinIdleMillis: 1000,
		DedupeTTLSeconds:   60,
		ReadBlockMillis:    250,
		RetryAttempts:      2,
		RetryBackoffMillis: 10,
		DrainTimeoutMillis: 3000,
	})
	if !enabled {
		t.Fatal("yaml Mode=redis-stream must enable the async path")
	}
	if resolved.Shards != 8 || resolved.BatchSize != 64 || resolved.MaxLen != 5000 || resolved.Group != "g" {
		t.Fatalf("resolved config = %+v", resolved)
	}
	if resolved.ClaimMinIdle.Milliseconds() != 1000 || resolved.ReadBlock.Milliseconds() != 250 ||
		resolved.RetryAttempts != 2 || resolved.RetryBackoff.Milliseconds() != 10 ||
		resolved.DrainTimeout.Milliseconds() != 3000 || resolved.DedupeTTL.Seconds() != 60 {
		t.Fatalf("resolved durations/retries = %+v", resolved)
	}
	if resolved.ConsumerName == "" {
		t.Fatal("consumer name must be derived from the process identity")
	}
}

// TestAppWithoutAsyncProducerKeepsSyncPath guards the typed-nil trap: a nil
// *asyncwrite.Producer must stay a nil port.AsyncWriter, so the assembled send
// handler takes the synchronous path (and fails on the missing pipeline instead
// of panicking on a nil producer).
func TestAppWithoutAsyncProducerKeepsSyncPath(t *testing.T) {
	svcCtx := &ServiceContext{}
	app := svcCtx.App()
	if app == nil || app.SendMessage == nil {
		t.Fatal("App must assemble the send handler")
	}
	_, err := app.SendMessage.Handle(context.Background(), command.SendMessage{
		SenderID:    "usr_alice",
		ReceiverID:  "usr_bob",
		ChatType:    "single",
		ClientMsgID: "cmid-1",
		ContentType: "text",
		Content:     "hello",
	})
	if err == nil {
		t.Fatal("a service context without a pipeline must reject the send")
	}
}
