package redisstore_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/redisstore"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/storetest"
)

const testPrefix = "agents_im:test:msg:"

func newTestStore(t *testing.T) (*redisstore.Store, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store, err := redisstore.NewStore(client, testPrefix)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store, server
}

// TestRedisStoreContract runs the backend-agnostic repository contract against
// a real Redis protocol implementation (miniredis), so the Lua scripts, the
// seq/index layout and the state projections are exercised end to end.
func TestRedisStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) port.Store {
		store, _ := newTestStore(t)
		return store
	})
}

func TestNormalizeKeyPrefix(t *testing.T) {
	cases := map[string]string{
		"":                   redisstore.DefaultKeyPrefix,
		"   ":                redisstore.DefaultKeyPrefix,
		"agents_im:msg":      "agents_im:msg:",
		"agents_im:msg:":     "agents_im:msg:",
		"  bench:run1:  ":    "bench:run1:",
		"bench:run2":         "bench:run2:",
		"weird/prefix":       "weird/prefix:",
		"a:b:c":              "a:b:c:",
		"single-char-prefix": "single-char-prefix:",
	}
	for input, want := range cases {
		if got := redisstore.NormalizeKeyPrefix(input); got != want {
			t.Fatalf("NormalizeKeyPrefix(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCleanupDeletesOnlyPrefix(t *testing.T) {
	ctx := context.Background()
	store, server := newTestStore(t)

	conversation := storetest.NewSingleConversation(t, "redis-clean")
	message := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "clean-1", "hello")
	if _, err := store.Messages().Append(ctx, message, conversation); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := store.States().RepairDirect(ctx, conversation.SingleUserA, conversation.ID); err != nil {
		t.Fatalf("RepairDirect: %v", err)
	}
	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	// A key from another namespace must survive the cleanup.
	if err := server.Set("other:namespace:key", "keep"); err != nil {
		t.Fatalf("seed foreign key: %v", err)
	}
	if len(server.Keys()) < 2 {
		t.Fatalf("expected storage keys, got %v", server.Keys())
	}
	for _, key := range server.Keys() {
		if key == "other:namespace:key" {
			continue
		}
		if !strings.HasPrefix(key, testPrefix) {
			t.Fatalf("storage key %q escaped the configured prefix %q", key, testPrefix)
		}
	}

	deleted, err := store.Cleanup(ctx)
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if deleted == 0 {
		t.Fatal("Cleanup must delete at least one key")
	}
	if count, err := store.Messages().Count(ctx); err != nil || count != 0 {
		t.Fatalf("message count after cleanup = %d, err=%v", count, err)
	}
	if conversationCount, err := store.Conversations().Count(ctx); err != nil || conversationCount != 0 {
		t.Fatalf("conversation count after cleanup = %d, err=%v", conversationCount, err)
	}
	keys := server.Keys()
	if len(keys) != 1 || keys[0] != "other:namespace:key" {
		t.Fatalf("keys after cleanup = %v, want only the foreign key", keys)
	}
}

// TestMultipleInstancesShareOneRedis verifies the documented multi-instance
// read model: two Store instances over the same Redis see each other's writes
// and never allocate a duplicate seq.
func TestMultipleInstancesShareOneRedis(t *testing.T) {
	ctx := context.Background()
	server := miniredis.RunT(t)
	clientA := redis.NewClient(&redis.Options{Addr: server.Addr()})
	clientB := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = clientA.Close(); _ = clientB.Close() })
	storeA, err := redisstore.NewStore(clientA, testPrefix)
	if err != nil {
		t.Fatalf("NewStore(A): %v", err)
	}
	storeB, err := redisstore.NewStore(clientB, testPrefix)
	if err != nil {
		t.Fatalf("NewStore(B): %v", err)
	}

	conversation := storetest.NewSingleConversation(t, "redis-multi")
	first := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "multi-1", "one")
	appended, err := storeA.Messages().Append(ctx, first, conversation)
	if err != nil {
		t.Fatalf("Append(A): %v", err)
	}
	if appended.Message.Seq != 1 {
		t.Fatalf("first seq = %d, want 1", appended.Message.Seq)
	}
	found, err := storeB.Messages().FindBySenderClient(ctx, first.SenderID, "multi-1")
	if err != nil {
		t.Fatalf("FindBySenderClient(B): %v", err)
	}
	if found.Seq != 1 || found.Content.ClientValue() != "one" {
		t.Fatalf("cross-instance read = %+v", found)
	}

	const perStore = 24
	var wg sync.WaitGroup
	seqs := make([]int64, perStore*2)
	errs := make([]error, perStore*2)
	for i := 0; i < perStore; i++ {
		wg.Add(2)
		go func(index int) {
			defer wg.Done()
			message := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), fmt.Sprintf("multi-a-%d", index), "a")
			result, err := storeA.Messages().Append(ctx, message, conversation)
			if err != nil {
				errs[index] = err
				return
			}
			seqs[index] = result.Message.Seq.Int64()
		}(i)
		go func(index int) {
			defer wg.Done()
			message := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), fmt.Sprintf("multi-b-%d", index), "b")
			result, err := storeB.Messages().Append(ctx, message, conversation)
			if err != nil {
				errs[perStore+index] = err
				return
			}
			seqs[perStore+index] = result.Message.Seq.Int64()
		}(i)
	}
	wg.Wait()

	seen := make(map[int64]bool, len(seqs))
	for i, err := range errs {
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		if seqs[i] <= 1 {
			t.Fatalf("append %d got seq %d, want > 1", i, seqs[i])
		}
		if seen[seqs[i]] {
			t.Fatalf("duplicate seq %d across two Store instances", seqs[i])
		}
		seen[seqs[i]] = true
	}
	if len(seen) != len(seqs) {
		t.Fatalf("unique seqs = %d, want %d", len(seen), len(seqs))
	}
}
