package memory_test

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/application/port"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/infrastructure/persistence/memory"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/infrastructure/persistence/storetest"
)

// TestMemoryStoreContract runs the backend-agnostic repository contract against
// the in-process store.
func TestMemoryStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) port.Store {
		return memory.NewStore()
	})
}

func TestMemoryCleanup(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore()

	conversation := storetest.NewSingleConversation(t, "cleanup")
	message := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "cleanup-1", "hello")
	if _, err := store.Messages().Append(ctx, message, conversation); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := store.States().RepairDirect(ctx, conversation.SingleUserA, conversation.ID); err != nil {
		t.Fatalf("RepairDirect: %v", err)
	}

	cleared, err := store.Cleanup(ctx)
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if cleared == 0 {
		t.Fatal("Cleanup must report the cleared entity count")
	}
	count, err := store.Messages().Count(ctx)
	if err != nil {
		t.Fatalf("Count after cleanup: %v", err)
	}
	if count != 0 {
		t.Fatalf("message count after cleanup = %d, want 0", count)
	}
	conversations, err := store.Conversations().Count(ctx)
	if err != nil {
		t.Fatalf("conversation Count after cleanup: %v", err)
	}
	if conversations != 0 {
		t.Fatalf("conversation count after cleanup = %d, want 0", conversations)
	}
	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
