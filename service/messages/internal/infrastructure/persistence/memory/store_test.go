package memory_test

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/memory"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/storetest"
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

type recordingPublicIDs struct {
	pairs map[string]string
}

func (r *recordingPublicIDs) RegisterMessagePublicID(internal, public string) {
	r.pairs[internal] = public
}

// TestMemoryStoreRegistersMintedPublicID pins the registrar hook: the memory
// public-id directory must be able to reverse a message id this process minted.
func TestMemoryStoreRegistersMintedPublicID(t *testing.T) {
	ctx := context.Background()
	registrar := &recordingPublicIDs{pairs: map[string]string{}}
	store := memory.NewStore(memory.WithPublicIDRegistrar(registrar))

	conversation := storetest.NewSingleConversation(t, "registrar")
	message := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "registrar-1", "hello")
	result, err := store.Messages().Append(ctx, message, conversation)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if result.Message.PublicID == "" {
		t.Fatal("Append must mint a public id")
	}
	if got := registrar.pairs[result.Message.ID.String()]; got != result.Message.PublicID {
		t.Fatalf("registered %q = %q, want %q", result.Message.ID.String(), got, result.Message.PublicID)
	}
}

// TestMemoryStoreReplayDoesNotOverwritePublicID pins the registrar's fresh-write
// contract: an idempotent replay mints a throwaway public id but must not replace
// the committed row's mapping.
func TestMemoryStoreReplayDoesNotOverwritePublicID(t *testing.T) {
	ctx := context.Background()
	registrar := &recordingPublicIDs{pairs: map[string]string{}}
	store := memory.NewStore(memory.WithPublicIDRegistrar(registrar))

	conversation := storetest.NewSingleConversation(t, "replay-registrar")
	first := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "replay-1", "hello")
	result, err := store.Messages().Append(ctx, first, conversation)
	if err != nil {
		t.Fatalf("Append(first): %v", err)
	}
	committedPublicID := result.Message.PublicID

	replay := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "replay-1", "hello")
	replayed, err := store.Messages().Append(ctx, replay, conversation)
	if err != nil {
		t.Fatalf("Append(replay): %v", err)
	}
	if !replayed.Deduplicated {
		t.Fatal("the replay must be deduplicated")
	}
	if got := registrar.pairs[result.Message.ID.String()]; got != committedPublicID {
		t.Fatalf("registrar overwritten by replay: %q, want %q", got, committedPublicID)
	}
}
