//go:build integration

package postgres_test

import (
	"context"
	"os"
	"testing"

	zeropostgres "github.com/zeromicro/go-zero/core/stores/postgres"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	msgpostgres "github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/postgres"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/storetest"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/messages/internal/stateapply"
	"github.com/wujunhui99/agents_im/service/messages/internal/writebatch"
)

// statefulStore adapts the Postgres store to the contract's optional
// StateApplier seam: production drives it from the pipeline, the contract calls
// it synchronously so the same state projections are materialised.
type statefulStore struct {
	port.Store
	applier *stateapply.Applier
}

func (s *statefulStore) ApplyBatch(ctx context.Context, events []pipeline.StateEvent) error {
	return s.applier.ApplyBatch(ctx, events)
}

// TestMessageRepositoryContractPostgres runs the SAME contract as memory and
// Redis against a real database. It needs db/migrations applied:
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/messages/internal/infrastructure/persistence/postgres/ -count=1
func TestMessageRepositoryContractPostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for messages integration tests")
	}

	conn := zeropostgres.New(dsn)
	messages := msgmodel.NewMessagesModel(conn)
	threads := msgmodel.NewConversationThreadsModel(conn)
	states := msgmodel.NewUserConversationStatesModel(conn)
	batcher, err := writebatch.New(messages, threads, writebatch.Config{MaxBatch: 32})
	if err != nil {
		t.Fatalf("build write batcher: %v", err)
	}
	store := &statefulStore{
		Store:   msgpostgres.NewStore(messages, threads, states, batcher),
		applier: stateapply.New(messages, threads, states),
	}

	// The contract's conversations all use the "single:ct-*" user prefix.
	cleanup := func() {
		ctx := context.Background()
		for _, prefix := range []string{"single:ct-%", "group:ct-contract-group-%"} {
			_, _ = conn.ExecCtx(ctx, `delete from messages where conversation_id like $1`, prefix)
			_, _ = conn.ExecCtx(ctx, `delete from user_conversation_states where conversation_id like $1`, prefix)
			_, _ = conn.ExecCtx(ctx, `delete from conversation_threads where conversation_id like $1`, prefix)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	storetest.Run(t, func(t *testing.T) port.Store {
		t.Cleanup(cleanup)
		return store
	})
}
