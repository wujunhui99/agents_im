//go:build integration

package feedbackstore_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/feedbackstore"
)

func TestPostgresFeedbackIdempotencyQuotaAndConcurrentRetry(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for feedbackstore integration tests")
	}

	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	base := time.Now().UnixNano() % 1_000_000_000
	users := []string{fmt.Sprintf("acct_fbi_a_%d", base), fmt.Sprintf("acct_fbi_b_%d", base)}
	for i, userID := range users {
		if _, err := db.ExecContext(ctx,
			"insert into accounts (account_id, email_normalized) values ($1, $2)",
			userID, fmt.Sprintf("fb-int-idem-%d-%d@test.local", base, i)); err != nil {
			t.Fatalf("seed account: %v", err)
		}
		defer db.ExecContext(ctx, "delete from accounts where account_id = $1", userID)
	}

	store := feedbackstore.NewModelStore(dsn)
	since := time.Now().Add(-time.Hour)
	quota := feedbackstore.Quota{Max: 2, Since: since}
	feedback := func(userID, key, title string) model.Feedback {
		return model.Feedback{
			UserID:          userID,
			Category:        model.FeedbackCategoryBug,
			Status:          model.FeedbackStatusNew,
			Title:           title,
			Content:         "integration details",
			ClientRequestID: key,
			ClientMeta:      map[string]any{"source": "mcp"},
		}
	}

	first, dedup, err := store.CreateFeedbackIdempotent(ctx, feedback(users[0], "k1", "first"), quota)
	if err != nil || dedup {
		t.Fatalf("first idempotent create = %+v dedup:%v err:%v", first, dedup, err)
	}
	replay, dedup, err := store.CreateFeedbackIdempotent(ctx, feedback(users[0], "k1", "changed"), quota)
	if err != nil || !dedup || replay.FeedbackID != first.FeedbackID {
		t.Fatalf("idempotent replay = %+v dedup:%v err:%v", replay, dedup, err)
	}
	stored, err := store.GetFeedback(ctx, first.FeedbackID)
	if err != nil || stored.Title != "first" {
		t.Fatalf("replay changed stored row: %+v err=%v", stored, err)
	}
	if _, dedup, err := store.CreateFeedbackIdempotent(ctx, feedback(users[0], "k2", "second"), quota); err != nil || dedup {
		t.Fatalf("second create = dedup:%v err:%v", dedup, err)
	}
	if _, _, err := store.CreateFeedbackIdempotent(ctx, feedback(users[0], "k3", "third"), quota); apperror.From(err).Code != apperror.CodeRateLimited {
		t.Fatalf("third create = %v, want RATE_LIMITED", err)
	}
	if other, dedup, err := store.CreateFeedbackIdempotent(ctx, feedback(users[1], "k1", "other user"), quota); err != nil || dedup || other.FeedbackID == first.FeedbackID {
		t.Fatalf("other user same key = %+v dedup:%v err:%v", other, dedup, err)
	}

	const concurrency = 8
	type outcome struct {
		id    string
		dedup bool
		err   error
	}
	results := make(chan outcome, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			created, dedup, err := store.CreateFeedbackIdempotent(ctx, feedback(users[1], "concurrent", "parallel"), feedbackstore.Quota{Max: 20, Since: since})
			results <- outcome{id: created.FeedbackID, dedup: dedup, err: err}
		}()
	}
	wg.Wait()
	close(results)
	var gotID string
	createdCount := 0
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent retry failed: %v", result.err)
		}
		if gotID == "" {
			gotID = result.id
		} else if result.id != gotID {
			t.Fatalf("concurrent retry returned different ids: %s vs %s", gotID, result.id)
		}
		if !result.dedup {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("concurrent retries created %d rows, want exactly 1", createdCount)
	}
}
