package svc

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

type countingPusher struct {
	calls atomic.Int64
	err   error
}

func (p *countingPusher) PushBatch(ctx context.Context, events []pipeline.Event) error {
	p.calls.Add(1)
	return p.err
}

func TestShadowPusherMirrorsBatchAndIgnoresShadowFailure(t *testing.T) {
	primary := &countingPusher{}
	shadow := &countingPusher{err: errors.New("shadow down")}
	p := shadowPusher{primary: primary, shadow: shadow}

	events := []pipeline.Event{{ConversationID: "c1", RecipientIDs: []string{"u1"}}}
	if err := p.PushBatch(context.Background(), events); err != nil {
		t.Fatalf("primary error must not surface: %v", err)
	}
	if primary.calls.Load() != 1 {
		t.Fatalf("primary calls = %d, want 1", primary.calls.Load())
	}

	deadline := time.Now().Add(time.Second)
	for shadow.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if shadow.calls.Load() != 1 {
		t.Fatalf("shadow calls = %d, want 1", shadow.calls.Load())
	}
}

func TestShadowPusherReturnsPrimaryError(t *testing.T) {
	boom := errors.New("primary down")
	p := shadowPusher{primary: &countingPusher{err: boom}, shadow: &countingPusher{}}
	if err := p.PushBatch(context.Background(), []pipeline.Event{{ConversationID: "c1"}}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}
