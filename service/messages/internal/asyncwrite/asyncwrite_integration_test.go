//go:build integration

package asyncwrite

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// TestRealRedisProducerConsumerDrains runs the whole async path against a real
// Redis (streams, consumer group, XAUTOCLAIM-capable server), unlike the
// miniredis unit tests. Opt in explicitly and point it at a throwaway DB:
//
//	ASYNC_WRITE_TEST_REDIS_ADDR=127.0.0.1:6379 ASYNC_WRITE_TEST_REDIS_DB=15 \
//	  go test -tags integration ./service/messages/internal/asyncwrite/ -count=1
//
// It uses a unique consumer group and deletes only the stream/dedupe keys it
// created, so a shared Redis is safe as long as the DB is dedicated.
func TestRealRedisProducerConsumerDrains(t *testing.T) {
	addr := os.Getenv("ASYNC_WRITE_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("ASYNC_WRITE_TEST_REDIS_ADDR is required for the real-Redis async write test")
	}
	db := 0
	if raw := os.Getenv("ASYNC_WRITE_TEST_REDIS_DB"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("invalid ASYNC_WRITE_TEST_REDIS_DB %q: %v", raw, err)
		}
		db = parsed
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: db})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("redis ping %s/%d: %v", addr, db, err)
	}

	cfg := testConfig()
	unique := time.Now().UnixNano()
	cfg.Group = fmt.Sprintf("it-msg-persist-%d", unique)
	cfg.ConsumerName = fmt.Sprintf("it-consumer-%d", unique)
	message := textMessage(t, unique, fmt.Sprintf("cmid-%d", unique), "usr_alice", "usr_bob")
	shard := ShardFor(message.ConversationID.String(), cfg.Shards)
	stream := StreamKey(shard)
	dedupe := DedupeKey(message.SenderID, message.ClientMsgID)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Del(cleanupCtx, stream, dedupe, SnapshotKey(message.SenderID, message.ClientMsgID)).Err()
	})

	producer, err := NewProducer(client, cfg)
	if err != nil {
		t.Fatalf("new producer: %v", err)
	}
	persister := newFakePersister()
	consumer, err := NewConsumer(client, cfg, persister)
	if err != nil {
		t.Fatalf("new consumer: %v", err)
	}
	if err := consumer.Start(ctx); err != nil {
		t.Fatalf("start consumer: %v", err)
	}

	if _, err := producer.Enqueue(ctx, message); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for persister.rowCount() < 1 {
		if time.Now().After(deadline) {
			t.Fatalf("real Redis consumer did not persist the message in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := consumer.Close(); err != nil {
		t.Fatalf("close consumer: %v", err)
	}

	row := persister.row("usr_alice", fmt.Sprintf("cmid-%d", unique))
	if row == nil || row.Seq.Int64() != 1 {
		t.Fatalf("persisted row = %+v, want seq 1", row)
	}
	if length, err := client.XLen(ctx, stream).Result(); err != nil || length != 0 {
		t.Fatalf("XLEN = %d (err %v), want 0 after XACK+XDEL", length, err)
	}
	if len(persister.delivered) != 1 || len(persister.delivered[0].VisibleUserIDs()) != 2 {
		t.Fatalf("delivered = %d, want the message with sender+peer", len(persister.delivered))
	}
}
