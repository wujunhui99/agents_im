//go:build integration

package logic

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/zeromicro/go-zero/core/stores/postgres"

	"github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/feedbackstore"
	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/admin/v1"
)

func TestCreateFeedbackResolvesPublicAgentID(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for logic integration tests")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	base := time.Now().UnixNano() % 1_000_000_000
	internalID := fmt.Sprintf("acct_fbpub_%d", base)
	publicID := fmt.Sprintf("agt_%022d", base)
	if _, err := db.ExecContext(ctx,
		"insert into accounts (account_id, email_normalized, public_id, account_type) values ($1, $2, $3, 2)",
		internalID, fmt.Sprintf("fb-pub-%d@test.local", base), publicID); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	defer db.ExecContext(ctx, "delete from accounts where account_id = $1", internalID)

	store := feedbackstore.NewMemoryStore()
	svcCtx := &svc.ServiceContext{
		Feedback:  store,
		Directory: publicidpg.New(postgres.New(dsn)),
	}
	l := NewCreateFeedbackLogic(ctx, svcCtx)
	resp, err := l.CreateFeedback(&admin.FeedbackCreateRequest{
		UserId:          publicID,
		Category:        "bug",
		Title:           "public id feedback",
		Content:         "details",
		ClientRequestId: "public-id-key",
	})
	if err != nil {
		t.Fatalf("create feedback with public agent id: %v", err)
	}
	if resp.GetDeduplicated() {
		t.Fatal("first public-id submission must not be deduplicated")
	}
	stored, err := store.GetFeedback(ctx, resp.GetFeedbackId())
	if err != nil {
		t.Fatalf("get stored feedback: %v", err)
	}
	if stored.UserID != internalID {
		t.Fatalf("stored user_id = %q, want internal %q", stored.UserID, internalID)
	}
	replay, err := l.CreateFeedback(&admin.FeedbackCreateRequest{
		UserId:          publicID,
		Category:        "bug",
		Title:           "changed",
		Content:         "changed",
		ClientRequestId: "public-id-key",
	})
	if err != nil || !replay.GetDeduplicated() || replay.GetFeedbackId() != resp.GetFeedbackId() {
		t.Fatalf("public-id replay = %+v err=%v, want deduplicated original", replay, err)
	}
	if _, err := l.CreateFeedback(&admin.FeedbackCreateRequest{
		UserId: publicID + "missing", Category: "bug", Title: "t", Content: "c",
	}); err == nil {
		t.Fatal("unknown public id must fail visibly")
	}
}
