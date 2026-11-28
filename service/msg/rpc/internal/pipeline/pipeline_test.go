package pipeline

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

// recordingPusher captures delivered events and can block on demand.
type recordingPusher struct {
	mu      sync.Mutex
	events  map[string][]string // conversation_id -> payloads in delivery order
	release chan struct{}
	started chan struct{}
	once    sync.Once
}

func newRecordingPusher() *recordingPusher {
	return &recordingPusher{events: map[string][]string{}}
}

func (p *recordingPusher) Push(_ context.Context, conversationID string, _ []string, payload []byte) error {
	if p.started != nil {
		p.once.Do(func() { close(p.started) })
	}
	if p.release != nil {
		<-p.release
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events[conversationID] = append(p.events[conversationID], string(payload))
	return nil
}

func (p *recordingPusher) delivered(conversationID string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.events[conversationID]...)
}

func TestCheckAdmissionRejectsAtNinetyPercent(t *testing.T) {
	p, err := New(Config{Buffer: 10, Workers: 2, EnqueueTimeout: time.Second}, newRecordingPusher())
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	t.Cleanup(func() { _ = p.Close(context.Background()) })

	// 80% full: still admitting.
	for i := 0; i < 8; i++ {
		if err := p.Enqueue(context.Background(), Event{ConversationID: "conv", Payload: []byte("x")}); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}
	if err := p.CheckAdmission(); err != nil {
		t.Fatalf("80%% depth must still admit, got %v", err)
	}

	// 90% full: admission rejects BEFORE any write.
	if err := p.Enqueue(context.Background(), Event{ConversationID: "conv", Payload: []byte("x")}); err != nil {
		t.Fatalf("enqueue to 90%%: %v", err)
	}
	if err := p.CheckAdmission(); !errors.Is(err, ErrBackpressure) {
		t.Fatalf("90%% depth must reject with ErrBackpressure, got %v", err)
	}
	if p.Depth() != 9 {
		t.Fatalf("depth = %d, want 9", p.Depth())
	}
}

func TestEnqueueTimesOutAndDropsAfterPersistence(t *testing.T) {
	p, err := New(Config{Buffer: 1, Workers: 1, EnqueueTimeout: 20 * time.Millisecond}, newRecordingPusher())
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	t.Cleanup(func() { _ = p.Close(context.Background()) })

	if err := p.Enqueue(context.Background(), Event{ConversationID: "conv", Payload: []byte("1")}); err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	start := time.Now()
	err = p.Enqueue(context.Background(), Event{ConversationID: "conv", Payload: []byte("2")})
	if !errors.Is(err, ErrEnqueueTimeout) {
		t.Fatalf("second enqueue = %v, want ErrEnqueueTimeout", err)
	}
	if elapsed := time.Since(start); elapsed < 15*time.Millisecond {
		t.Fatalf("enqueue timeout returned after %s, want >= ~20ms", elapsed)
	}
}

func TestEnqueueRejectsEmptyEvent(t *testing.T) {
	p, err := New(Config{}, newRecordingPusher())
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	if err := p.Enqueue(context.Background(), Event{Payload: []byte("x")}); err == nil {
		t.Fatal("expected validation error for empty conversation_id")
	}
	if err := p.Enqueue(context.Background(), Event{ConversationID: "conv"}); err == nil {
		t.Fatal("expected validation error for empty payload")
	}
}

// TestSameConversationStaysOrderedAcrossShards is the ordering contract: all
// events of one conversation land on the same shard, so they are delivered in
// enqueue order even with 8 concurrent workers.
func TestSameConversationStaysOrderedAcrossShards(t *testing.T) {
	pusher := newRecordingPusher()
	p, err := New(Config{Buffer: 4096, Workers: 8}, pusher)
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	p.Start()

	conversations := []string{"single:alice:bob", "group:g1", "group:g2", "single:carol:dave"}
	const perConversation = 50
	for i := 0; i < perConversation; i++ {
		for _, conversationID := range conversations {
			if err := p.Enqueue(context.Background(), Event{
				ConversationID: conversationID,
				RecipientIDs:   []string{"alice", "bob"},
				Payload:        []byte(strconv.Itoa(i)),
			}); err != nil {
				t.Fatalf("enqueue %s #%d: %v", conversationID, i, err)
			}
		}
	}
	if err := p.Shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	for _, conversationID := range conversations {
		got := pusher.delivered(conversationID)
		if len(got) != perConversation {
			t.Fatalf("%s delivered %d events, want %d", conversationID, len(got), perConversation)
		}
		for i, payload := range got {
			if payload != strconv.Itoa(i) {
				t.Fatalf("%s out of order at %d: got %q, want %q (full: %v)",
					conversationID, i, payload, strconv.Itoa(i), got)
			}
		}
	}
}

// TestDifferentConversationsDeliverConcurrently proves events for distinct
// conversations are not serialized behind one another (fixed sharding, 8 workers).
func TestDifferentConversationsDeliverConcurrently(t *testing.T) {
	var mu sync.Mutex
	active := 0
	maxActive := 0
	const conversations = 4
	arrived := make(chan string, conversations)
	release := make(chan struct{})

	pusher := pusherFunc(func(_ context.Context, conversationID string, _ []string, _ []byte) error {
		mu.Lock()
		active++
		if active > maxActive {
			maxActive = active
		}
		mu.Unlock()
		arrived <- conversationID
		<-release
		mu.Lock()
		active--
		mu.Unlock()
		return nil
	})

	p, err := New(Config{Buffer: 64, Workers: 8}, pusher)
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	p.Start()
	// Pick one conversation per distinct shard so each event has its own worker
	// parked in the pusher (otherwise two colliding conversations serialize).
	byShard := map[int]string{}
	for i := 0; len(byShard) < conversations; i++ {
		id := "conv-" + strconv.Itoa(i)
		shard := shardIndex(id, 8)
		if _, ok := byShard[shard]; ok {
			continue
		}
		byShard[shard] = id
	}
	for _, conversationID := range byShard {
		if err := p.Enqueue(context.Background(), Event{ConversationID: conversationID, Payload: []byte("x")}); err != nil {
			t.Fatalf("enqueue %s: %v", conversationID, err)
		}
	}

	seen := map[string]struct{}{}
	for i := 0; i < conversations; i++ {
		select {
		case id := <-arrived:
			seen[id] = struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatalf("only %d/%d conversations were delivered concurrently: %v", len(seen), conversations, seen)
		}
	}
	close(release)
	if err := p.Shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if maxActive < 2 {
		t.Fatalf("distinct conversations must run in parallel, max concurrent deliveries = %d", maxActive)
	}
}

func TestCloseDrainsQueuedEvents(t *testing.T) {
	pusher := newRecordingPusher()
	p, err := New(Config{Buffer: 100, Workers: 2}, pusher)
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	p.Start()
	for i := 0; i < 10; i++ {
		if err := p.Enqueue(context.Background(), Event{ConversationID: "conv", Payload: []byte(strconv.Itoa(i))}); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := p.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	if got := len(pusher.delivered("conv")); got != 10 {
		t.Fatalf("drained %d events, want 10", got)
	}
	if err := p.Enqueue(context.Background(), Event{ConversationID: "conv", Payload: []byte("late")}); !errors.Is(err, ErrClosed) {
		t.Fatalf("enqueue after close = %v, want ErrClosed", err)
	}
}

func TestShutdownTimeoutReportsUndrained(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	pusher := pusherFunc(func(context.Context, string, []string, []byte) error {
		once.Do(func() { close(started) })
		<-release
		return nil
	})
	p, err := New(Config{Buffer: 8, Workers: 1, DrainTimeout: 20 * time.Millisecond}, pusher)
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	p.Start()
	if err := p.Enqueue(context.Background(), Event{ConversationID: "conv", Payload: []byte("x")}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	<-started
	if err := p.Shutdown(); err == nil {
		t.Fatal("expected drain timeout error while a delivery is blocked")
	}
	close(release)
}

// Ensure the pipeline does not silently reorder: same conversation must map to
// one stable shard regardless of how many workers are configured.
func TestShardIndexIsStablePerConversation(t *testing.T) {
	first := shardIndex("single:alice:bob", 8)
	for i := 0; i < 100; i++ {
		if got := shardIndex("single:alice:bob", 8); got != first {
			t.Fatalf("shard index changed: %d vs %d", got, first)
		}
	}
}

type pusherFunc func(ctx context.Context, conversationID string, recipientIDs []string, payload []byte) error

func (f pusherFunc) Push(ctx context.Context, conversationID string, recipientIDs []string, payload []byte) error {
	return f(ctx, conversationID, recipientIDs, payload)
}

// Compile-time guard that recordingPusher satisfies the delivery contract.
var _ Pusher = (*recordingPusher)(nil)
