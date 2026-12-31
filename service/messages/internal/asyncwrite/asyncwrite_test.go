package asyncwrite

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// ---- helpers --------------------------------------------------------------

func newTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return server, client
}

func testConfig() Config {
	return Config{
		Shards:          4,
		BatchSize:       16,
		MaxLen:          1000,
		Group:           "test-persist",
		ConsumerName:    "test-consumer",
		ClaimMinIdle:    time.Millisecond, // go-redis sends milliseconds; SetTime makes pending entries claimable
		ReadBlock:       5 * time.Millisecond,
		DedupeTTL:       time.Hour,
		RetryAttempts:   1,
		RetryBackoff:    time.Millisecond,
		PersistTimeout:  5 * time.Second,
		DrainTimeout:    2 * time.Second,
		MetricsInterval: time.Hour,
	}
}

func textMessage(t *testing.T, id int64, clientMsgID, sender, receiver string) *model.Message {
	t.Helper()
	content, err := model.NewContent("text", "hello async")
	if err != nil {
		t.Fatalf("content: %v", err)
	}
	conversation, err := model.NewConversation(model.ChatTypeSingle, sender, receiver, "")
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	message, err := model.NewMessage(model.NewMessageParams{
		ID:             model.MessageID(id),
		ClientMsgID:    clientMsgID,
		SenderID:       sender,
		ReceiverID:     receiver,
		ChatType:       model.ChatTypeSingle,
		ConversationID: conversation.ID,
		Content:        content,
		Origin:         model.MessageOriginHuman,
		ClientSendTime: time.UnixMilli(1700000000000).UTC(),
		Participants:   []string{sender, receiver},
	})
	if err != nil {
		t.Fatalf("message: %v", err)
	}
	// Mirrors the application handler's seq-less ACK seed.
	message.ServerReceivedAt = message.ClientSendTime
	if message.Seq != 0 {
		t.Fatalf("prepared message seq = %d, want 0", message.Seq.Int64())
	}
	return message
}

// fakePersister emulates the application's PersistBatch: contiguous seq per
// conversation, idempotent (sender, client_msg_id), ordered batches.
type fakePersister struct {
	mu           sync.Mutex
	rows         map[string]*model.Message
	maxSeq       map[string]int64
	delivered    []*model.Message
	batchSizes   []int
	batchOrder   []string
	failuresTo   int
	failuresNow  int
	permanentErr bool
	calls        int
}

func newFakePersister() *fakePersister {
	return &fakePersister{rows: map[string]*model.Message{}, maxSeq: map[string]int64{}}
}

func persistKey(senderID, clientMsgID string) string { return senderID + "\x00" + clientMsgID }

func (f *fakePersister) PersistBatch(_ context.Context, messages []*model.Message) (PersistResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failuresNow > 0 {
		f.failuresNow--
		return PersistResult{}, errors.New("injected persistence failure")
	}
	if f.permanentErr {
		return PersistResult{}, domainerrors.ErrIdempotentConflict
	}
	result := PersistResult{}
	f.batchSizes = append(f.batchSizes, len(messages))
	for _, message := range messages {
		f.batchOrder = append(f.batchOrder, message.ClientMsgID)
		key := persistKey(message.SenderID, message.ClientMsgID)
		if existing, ok := f.rows[key]; ok {
			if existing.PayloadHash != message.PayloadHash {
				return PersistResult{}, domainerrors.ErrIdempotentConflict
			}
			result.Deduplicated++
			continue
		}
		conversationID := message.ConversationID.String()
		f.maxSeq[conversationID]++
		stored := *message
		stored.Seq = model.Seq(f.maxSeq[conversationID])
		f.rows[key] = &stored
		f.delivered = append(f.delivered, &stored)
		result.Persisted++
	}
	return result, nil
}

func (f *fakePersister) row(senderID, clientMsgID string) *model.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rows[persistKey(senderID, clientMsgID)]
}

func (f *fakePersister) rowCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.rows)
}

func (f *fakePersister) deliveryCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.delivered)
}

// produce enqueues one message through the real producer.
func produce(t *testing.T, producer *Producer, message *model.Message) {
	t.Helper()
	if _, err := producer.Enqueue(context.Background(), message); err != nil {
		t.Fatalf("enqueue server_msg_id=%d: %v", message.ID.Int64(), err)
	}
}

// readNew reads up to count new entries of one shard through the consumer group.
func readNew(t *testing.T, client *redis.Client, cfg Config, shard int) []redis.XMessage {
	t.Helper()
	if err := ensureGroup(context.Background(), client, StreamKey(shard), cfg.Group); err != nil {
		t.Fatalf("ensure group: %v", err)
	}
	read, err := client.XReadGroup(context.Background(), &redis.XReadGroupArgs{
		Group:    cfg.Group,
		Consumer: cfg.consumerName(shard),
		Streams:  []string{StreamKey(shard), ">"},
		Count:    128,
	}).Result()
	if err != nil {
		t.Fatalf("read group: %v", err)
	}
	entries := make([]redis.XMessage, 0)
	for _, result := range read {
		entries = append(entries, result.Messages...)
	}
	return entries
}

// ---- tests ----------------------------------------------------------------

func TestParseModeAndShardRouting(t *testing.T) {
	for _, raw := range []string{"", "  ", "redis-stream", "REDIS-STREAM "} {
		mode, err := ParseMode(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if mode != ModeDisabled && mode != ModeRedisStream {
			t.Fatalf("parse %q = %q", raw, mode)
		}
	}
	if _, err := ParseMode("kafka"); err == nil {
		t.Fatal("unknown mode must fail at startup")
	}
	if Enabled("") || !Enabled("redis-stream") {
		t.Fatal("Enabled must only accept redis-stream")
	}

	// The same conversation always routes to the same shard; distinct
	// conversations spread over the configured shards.
	if got, want := ShardFor("single:alice:bob", 16), ShardFor("single:alice:bob", 16); got != want {
		t.Fatalf("shard = %d, want stable %d", got, want)
	}
	seen := map[int]struct{}{}
	for i := 0; i < 64; i++ {
		seen[ShardFor("group:g"+string(rune('a'+i%26))+string(rune('0'+i/26)), 16)] = struct{}{}
	}
	if len(seen) < 8 {
		t.Fatalf("shard distribution too narrow: %d distinct shards", len(seen))
	}
}

func TestWireRoundTrip(t *testing.T) {
	message := textMessage(t, 42, "cmid-wire", "usr_alice", "usr_bob")
	payload, err := encodeMessage(message)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	entry := redis.XMessage{ID: "1-0", Values: map[string]interface{}{
		fieldPayload:        string(payload),
		fieldServerMsgID:    "42",
		fieldConversationID: message.ConversationID.String(),
		fieldClientMsgID:    "cmid-wire",
	}}
	decoded, err := decodeMessage(entry)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.ID != message.ID || decoded.ClientMsgID != message.ClientMsgID {
		t.Fatalf("decoded id/client = %d/%q, want %d/%q", decoded.ID.Int64(), decoded.ClientMsgID, message.ID.Int64(), message.ClientMsgID)
	}
	if decoded.Seq != 0 {
		t.Fatalf("decoded seq = %d, want 0 (assigned by persistence)", decoded.Seq.Int64())
	}
	if decoded.PayloadHash != message.PayloadHash {
		t.Fatalf("payload hash changed across the wire: %q vs %q", decoded.PayloadHash, message.PayloadHash)
	}
	if len(decoded.Participants) != 2 || decoded.VisibleUserIDs()[0] != "usr_alice" {
		t.Fatalf("participants = %v", decoded.Participants)
	}

	// A truncated payload is rejected instead of producing a half message.
	if _, err := decodeMessage(redis.XMessage{ID: "2-0", Values: map[string]interface{}{fieldPayload: "{"}}); err == nil {
		t.Fatal("malformed payload must be rejected")
	}
}

func TestProducerEnqueueIsShardedAndIdempotent(t *testing.T) {
	server, client := newTestRedis(t)
	producer, err := NewProducer(client, testConfig())
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	message := textMessage(t, 1001, "cmid-1", "usr_alice", "usr_bob")

	enqueued, err := producer.Enqueue(context.Background(), message)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if enqueued.Deduplicated {
		t.Fatal("first enqueue must not be deduplicated")
	}
	if enqueued.ServerMsgID != message.ID {
		t.Fatalf("enqueue server_msg_id = %d, want %d", enqueued.ServerMsgID.Int64(), message.ID.Int64())
	}
	shard := ShardFor(message.ConversationID.String(), 4)
	length, err := client.XLen(context.Background(), StreamKey(shard)).Result()
	if err != nil || length != 1 {
		t.Fatalf("XLEN = %d (err %v), want 1 on shard %d", length, err, shard)
	}

	// Retry of the same idempotency key returns the original id and enqueues
	// nothing: the seq-less ACK stays stable across client retries.
	retry := textMessage(t, 1002, "cmid-1", "usr_alice", "usr_bob")
	replayed, err := producer.Enqueue(context.Background(), retry)
	if err != nil {
		t.Fatalf("retry enqueue: %v", err)
	}
	if !replayed.Deduplicated {
		t.Fatal("retry must be reported as deduplicated")
	}
	if replayed.ServerMsgID != message.ID {
		t.Fatalf("retry ACK server_msg_id = %d, want the original %d", replayed.ServerMsgID.Int64(), message.ID.Int64())
	}
	// The retry replays the ORIGINAL ACK snapshot, not the retry instant (B2).
	if replayed.Snapshot == nil {
		t.Fatal("retry must return the original ACK snapshot")
	}
	if replayed.Snapshot.ID != message.ID || replayed.Snapshot.PublicID != message.PublicID {
		t.Fatalf("retry snapshot ids = %d/%s, want %d/%s",
			replayed.Snapshot.ID.Int64(), replayed.Snapshot.PublicID, message.ID.Int64(), message.PublicID)
	}
	if !replayed.Snapshot.SendTime().Equal(message.SendTime()) {
		t.Fatalf("retry snapshot send_time = %s, want original %s", replayed.Snapshot.SendTime(), message.SendTime())
	}
	if replayed.Snapshot.Content.Raw() != message.Content.Raw() || replayed.Snapshot.ClientMsgID != message.ClientMsgID {
		t.Fatalf("retry snapshot payload differs from the original: %+v", replayed.Snapshot)
	}
	if server.TTL(SnapshotKey(message.SenderID, message.ClientMsgID)) <= 0 {
		t.Fatal("original ACK snapshot must carry the configured TTL")
	}

	// A retry with a different payload under the same key is an idempotency
	// conflict, exactly like the synchronous unique key.
	conflict := textMessage(t, 1003, "cmid-1", "usr_alice", "usr_bob")
	conflict.Content, err = model.NewContent("text", "different body")
	if err != nil {
		t.Fatalf("conflict content: %v", err)
	}
	conflict.PayloadHash = conflict.ComputePayloadHash()
	if _, err := producer.Enqueue(context.Background(), conflict); !errors.Is(err, domainerrors.ErrIdempotentConflict) {
		t.Fatalf("conflicting retry err = %v, want ErrIdempotentConflict", err)
	}
	if length, _ := client.XLen(context.Background(), StreamKey(shard)).Result(); length != 1 {
		t.Fatalf("XLEN after retry = %d, want 1 (no second entry)", length)
	}
	if server.TTL(DedupeKey(message.SenderID, message.ClientMsgID)) <= 0 {
		t.Fatal("retry mapping must carry the configured TTL")
	}

	// The stream entry carries the observable fields and the full payload.
	entries, err := client.XRange(context.Background(), StreamKey(shard), "-", "+").Result()
	if err != nil || len(entries) != 1 {
		t.Fatalf("XRANGE = %d entries (err %v), want 1", len(entries), err)
	}
	if got, _ := entries[0].Values[fieldServerMsgID].(string); got != "1001" {
		t.Fatalf("entry server_msg_id = %q, want 1001", got)
	}
	if _, err := decodeMessage(entries[0]); err != nil {
		t.Fatalf("entry payload does not decode: %v", err)
	}
}

func TestProducerRejectsWhenShardIsFull(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := testConfig()
	cfg.MaxLen = 2
	cfg.BatchSize = 2
	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	produce(t, producer, textMessage(t, 2001, "cmid-1", "usr_alice", "usr_bob"))
	produce(t, producer, textMessage(t, 2002, "cmid-2", "usr_alice", "usr_bob"))

	_, err = producer.Enqueue(context.Background(), textMessage(t, 2003, "cmid-3", "usr_alice", "usr_bob"))
	if domainerrors.CodeOf(err) != domainerrors.CodeUnavailable {
		t.Fatalf("err = %v, want domain Unavailable (mapped to 503)", err)
	}
	shard := ShardFor("single:usr_alice:usr_bob", 4)
	if length, _ := client.XLen(context.Background(), StreamKey(shard)).Result(); length != 2 {
		t.Fatalf("XLEN = %d, want 2 (rejected message must not be appended)", length)
	}
}

func TestConsumerPersistsContiguousSeqAndAcks(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := testConfig()
	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	persister := newFakePersister()
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}

	produce(t, producer, textMessage(t, 3001, "cmid-1", "usr_alice", "usr_bob"))
	produce(t, producer, textMessage(t, 3002, "cmid-2", "usr_alice", "usr_bob"))
	produce(t, producer, textMessage(t, 3003, "cmid-3", "usr_alice", "usr_bob"))

	shard := ShardFor("single:usr_alice:usr_bob", cfg.Shards)
	entries := readNew(t, client, cfg, shard)
	if len(entries) != 3 {
		t.Fatalf("read %d entries, want 3", len(entries))
	}
	consumer.handleEntries(context.Background(), StreamKey(shard), entries)

	for i, clientMsgID := range []string{"cmid-1", "cmid-2", "cmid-3"} {
		row := persister.row("usr_alice", clientMsgID)
		if row == nil {
			t.Fatalf("%s was not persisted", clientMsgID)
		}
		if want := int64(i + 1); row.Seq.Int64() != want {
			t.Fatalf("%s seq = %d, want %d (batch input order)", clientMsgID, row.Seq.Int64(), want)
		}
		visible := row.VisibleUserIDs()
		if len(visible) != 2 || visible[0] != "usr_alice" {
			t.Fatalf("%s visible users = %v, want sender included", clientMsgID, visible)
		}
	}
	if persister.deliveryCount() != 3 {
		t.Fatalf("deliveries = %d, want 3", persister.deliveryCount())
	}
	if len(persister.batchSizes) != 1 || persister.batchSizes[0] != 3 {
		t.Fatalf("persist batches = %v, want one 3-message conversation batch", persister.batchSizes)
	}
	pending, err := client.XPending(context.Background(), StreamKey(shard), cfg.Group).Result()
	if err != nil {
		t.Fatalf("XPENDING: %v", err)
	}
	if pending.Count != 0 {
		t.Fatalf("pending = %d, want 0 after XACK", pending.Count)
	}
	// Acked entries are deleted as well, so XLEN reflects only the real backlog
	// (otherwise MaxLen backpressure would eventually lock the shard).
	if length, err := client.XLen(context.Background(), StreamKey(shard)).Result(); err != nil || length != 0 {
		t.Fatalf("XLEN after ack = %d (err %v), want 0", length, err)
	}
}

func TestConsumerPerConversationOrdering(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := testConfig()
	cfg.Shards = 1 // every conversation shares one stream, so interleaving is visible
	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	persister := newFakePersister()
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}

	// Interleaved A1 B1 A2 B2 A3 B3 on one shard.
	for i, spec := range []struct{ clientID, sender, receiver string }{
		{"a-1", "usr_alice", "usr_bob"},
		{"b-1", "usr_carol", "usr_dave"},
		{"a-2", "usr_alice", "usr_bob"},
		{"b-2", "usr_carol", "usr_dave"},
		{"a-3", "usr_alice", "usr_bob"},
		{"b-3", "usr_carol", "usr_dave"},
	} {
		produce(t, producer, textMessage(t, int64(4000+i), spec.clientID, spec.sender, spec.receiver))
	}

	entries := readNew(t, client, cfg, 0)
	if len(entries) != 6 {
		t.Fatalf("read %d entries, want 6", len(entries))
	}
	consumer.handleEntries(context.Background(), StreamKey(0), entries)

	for sender, clientIDs := range map[string][]string{
		"usr_alice": {"a-1", "a-2", "a-3"},
		"usr_carol": {"b-1", "b-2", "b-3"},
	} {
		for i, clientMsgID := range clientIDs {
			row := persister.row(sender, clientMsgID)
			if row == nil {
				t.Fatalf("%s not persisted", clientMsgID)
			}
			if want := int64(i + 1); row.Seq.Int64() != want {
				t.Fatalf("%s (%s) seq = %d, want %d", clientMsgID, sender, row.Seq.Int64(), want)
			}
		}
	}
	// Both conversations were grouped separately, so each got its own batch.
	if len(persister.batchSizes) != 2 {
		t.Fatalf("persist batches = %v, want one per conversation", persister.batchSizes)
	}
}

func TestConsumerReclaimsPendingWithoutDuplicates(t *testing.T) {
	server, client := newTestRedis(t)
	cfg := testConfig()
	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	persister := newFakePersister()
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}
	produce(t, producer, textMessage(t, 5001, "cmid-1", "usr_alice", "usr_bob"))
	produce(t, producer, textMessage(t, 5002, "cmid-2", "usr_alice", "usr_bob"))

	shard := ShardFor("single:usr_alice:usr_bob", cfg.Shards)
	// A different consumer read the entries and "crashed" before persisting: the
	// entries are now in the group's PEL under consumerName(shard)? No — read as a
	// dead consumer so the reclaim path, not the normal read, must pick them up.
	if err := ensureGroup(context.Background(), client, StreamKey(shard), cfg.Group); err != nil {
		t.Fatalf("ensure group: %v", err)
	}
	if _, err := client.XReadGroup(context.Background(), &redis.XReadGroupArgs{
		Group:    cfg.Group,
		Consumer: "dead-consumer",
		Streams:  []string{StreamKey(shard), ">"},
		Count:    16,
	}).Result(); err != nil {
		t.Fatalf("dead consumer read: %v", err)
	}
	if pending, _ := client.XPending(context.Background(), StreamKey(shard), cfg.Group).Result(); pending.Count != 2 {
		t.Fatalf("pending after crash = %d, want 2", pending.Count)
	}

	// The dead consumer's entries become claimable once their idle time passes.
	server.SetTime(time.Now().UTC().Add(2 * time.Second))
	consumer.reclaim(context.Background(), shard)
	if persister.rowCount() != 2 {
		t.Fatalf("rows after reclaim = %d, want 2", persister.rowCount())
	}
	if pending, _ := client.XPending(context.Background(), StreamKey(shard), cfg.Group).Result(); pending.Count != 0 {
		t.Fatalf("pending after reclaim = %d, want 0", pending.Count)
	}

	// A second sweep finds nothing to claim: no duplicate row, no duplicate push.
	consumer.reclaim(context.Background(), shard)
	if persister.rowCount() != 2 || persister.deliveryCount() != 2 {
		t.Fatalf("rows/deliveries after second sweep = %d/%d, want 2/2", persister.rowCount(), persister.deliveryCount())
	}
}

func TestConsumerRedeliveryIsIdempotent(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := testConfig()
	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	persister := newFakePersister()
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}
	produce(t, producer, textMessage(t, 6001, "cmid-1", "usr_alice", "usr_bob"))

	shard := ShardFor("single:usr_alice:usr_bob", cfg.Shards)
	entries := readNew(t, client, cfg, shard)
	consumer.handleEntries(context.Background(), StreamKey(shard), entries)
	if persister.rowCount() != 1 {
		t.Fatalf("rows = %d, want 1", persister.rowCount())
	}

	// The same entries are replayed (XACK lost / consumer crash after commit):
	// persistence dedupes by (sender, client_msg_id), nothing new is pushed.
	consumer.handleEntries(context.Background(), StreamKey(shard), entries)
	if persister.rowCount() != 1 {
		t.Fatalf("rows after replay = %d, want 1", persister.rowCount())
	}
	if persister.deliveryCount() != 1 {
		t.Fatalf("deliveries after replay = %d, want 1", persister.deliveryCount())
	}
	if got := persister.row("usr_alice", "cmid-1").Seq.Int64(); got != 1 {
		t.Fatalf("seq after replay = %d, want the original 1", got)
	}
}

func TestConsumerRetriesThenLeavesEntriesPending(t *testing.T) {
	server, client := newTestRedis(t)
	cfg := testConfig()
	cfg.RetryAttempts = 2
	cfg.RetryBackoff = time.Millisecond
	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	persister := newFakePersister()
	persister.failuresNow = 2 // both immediate attempts fail
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}
	produce(t, producer, textMessage(t, 7001, "cmid-1", "usr_alice", "usr_bob"))

	shard := ShardFor("single:usr_alice:usr_bob", cfg.Shards)
	entries := readNew(t, client, cfg, shard)
	consumer.handleEntries(context.Background(), StreamKey(shard), entries)

	if persister.rowCount() != 0 {
		t.Fatalf("rows = %d, want 0 after exhausted retries", persister.rowCount())
	}
	pending, err := client.XPending(context.Background(), StreamKey(shard), cfg.Group).Result()
	if err != nil {
		t.Fatalf("XPENDING: %v", err)
	}
	if pending.Count != 1 {
		t.Fatalf("pending = %d, want 1 (entry left for XAUTOCLAIM, not lost)", pending.Count)
	}

	// XAUTOCLAIM then persists it: the message was never dropped.
	server.SetTime(time.Now().UTC().Add(2 * time.Second))
	consumer.reclaim(context.Background(), shard)
	if persister.rowCount() != 1 {
		t.Fatalf("rows after reclaim = %d, want 1", persister.rowCount())
	}
}

func TestConsumerAcksPermanentPersistenceFailure(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := testConfig()
	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	persister := newFakePersister()
	persister.permanentErr = true // e.g. same key replayed with a different payload
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}
	produce(t, producer, textMessage(t, 7501, "cmid-1", "usr_alice", "usr_bob"))

	shard := ShardFor("single:usr_alice:usr_bob", cfg.Shards)
	entries := readNew(t, client, cfg, shard)
	consumer.handleEntries(context.Background(), StreamKey(shard), entries)

	pending, err := client.XPending(context.Background(), StreamKey(shard), cfg.Group).Result()
	if err != nil {
		t.Fatalf("XPENDING: %v", err)
	}
	if pending.Count != 0 {
		t.Fatalf("pending = %d, want 0 (a permanent failure must not block the shard)", pending.Count)
	}
}

func TestConsumerAcksPoisonEntryWithoutBlockingShard(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := testConfig()
	persister := newFakePersister()
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}
	if err := ensureGroup(context.Background(), client, StreamKey(0), cfg.Group); err != nil {
		t.Fatalf("ensure group: %v", err)
	}
	if _, err := client.XAdd(context.Background(), &redis.XAddArgs{
		Stream: StreamKey(0),
		Values: map[string]interface{}{fieldPayload: "not-json"},
	}).Result(); err != nil {
		t.Fatalf("XADD poison: %v", err)
	}

	entries := readNew(t, client, cfg, 0)
	consumer.handleEntries(context.Background(), StreamKey(0), entries)

	if persister.calls != 0 {
		t.Fatalf("persister calls = %d, want 0", persister.calls)
	}
	pending, err := client.XPending(context.Background(), StreamKey(0), cfg.Group).Result()
	if err != nil {
		t.Fatalf("XPENDING: %v", err)
	}
	if pending.Count != 0 {
		t.Fatalf("poison entry pending = %d, want 0 (must be acked)", pending.Count)
	}
}

func TestConsumerStartDrainsAndStops(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := testConfig()
	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	persister := newFakePersister()
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}
	if err := consumer.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	produce(t, producer, textMessage(t, 8001, "cmid-1", "usr_alice", "usr_bob"))
	produce(t, producer, textMessage(t, 8002, "cmid-2", "usr_alice", "usr_bob"))

	deadline := time.Now().Add(3 * time.Second)
	for persister.rowCount() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("consumer did not persist the messages in time (rows=%d)", persister.rowCount())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := consumer.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	for _, clientMsgID := range []string{"cmid-1", "cmid-2"} {
		if row := persister.row("usr_alice", clientMsgID); row == nil || row.Seq.Int64() == 0 {
			t.Fatalf("%s not persisted with a seq", clientMsgID)
		}
	}
	// Close is idempotent.
	if err := consumer.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

func TestNewProducerAndConsumerValidateConfig(t *testing.T) {
	_, client := newTestRedis(t)
	if _, err := NewProducer(nil, testConfig()); err == nil {
		t.Fatal("producer without redis must fail")
	}
	invalid := testConfig()
	invalid.MaxLen = 4
	invalid.BatchSize = 8 // batch larger than the backlog threshold
	if _, err := NewProducer(client, invalid); err == nil {
		t.Fatal("invalid config must fail")
	}
	if _, err := NewConsumer(client, testConfig(), nil); err == nil {
		t.Fatal("consumer without a persister must fail")
	}
	if _, err := NewConsumer(nil, testConfig(), newFakePersister()); err == nil {
		t.Fatal("consumer without redis must fail")
	}
}
