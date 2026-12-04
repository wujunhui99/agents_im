//go:build integration

package model_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"golang.org/x/crypto/bcrypt"
)

// Agent 凭证数据层的真实 SQL 验证：secret 只存哈希、轮换替换旧 secret、
// 撤销后 active 查询失效但审计行仍可按 client_id 取回。
func TestAgentCredentialsModelRotateAndRevoke(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for integration tests")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-agent-cred-%d", uniq)
	clientID := fmt.Sprintf("agt_%021d", uniq%1_000_000_000_000_000_000)
	email := fmt.Sprintf("it-agent-cred-%d@example.test", uniq)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)`, accountID, email, clientID); err != nil {
		t.Fatalf("seed agent account: %v", err)
	}

	creds := model.NewAgentCredentialsModel(postgres.New(dsn))
	firstHash, _ := bcrypt.GenerateFromPassword([]byte("agts_first"), bcrypt.DefaultCost)
	if err := creds.UpsertCredential(ctx, accountID, clientID, string(firstHash), "mcp:message.read"); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	active, err := creds.FindActiveByAccountID(ctx, accountID)
	if err != nil {
		t.Fatalf("find active: %v", err)
	}
	if active.ClientID != clientID || bcrypt.CompareHashAndPassword([]byte(active.SecretHash), []byte("agts_first")) != nil {
		t.Fatal("stored credential does not match the first secret")
	}

	secondHash, _ := bcrypt.GenerateFromPassword([]byte("agts_second"), bcrypt.DefaultCost)
	rotated, err := creds.RotateCredential(ctx, accountID, string(secondHash), "mcp:message.read mcp:message.write")
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(rotated.SecretHash), []byte("agts_second")) != nil {
		t.Fatal("rotated secret hash mismatch")
	}
	if bcrypt.CompareHashAndPassword([]byte(rotated.SecretHash), []byte("agts_first")) == nil {
		t.Fatal("old secret still verifies after rotation")
	}

	revoked, err := creds.RevokeCredential(ctx, accountID)
	if err != nil || !revoked {
		t.Fatalf("revoke = %v, %v; want true", revoked, err)
	}
	if _, err := creds.FindActiveByAccountID(ctx, accountID); err == nil {
		t.Fatal("revoked credential still returned by active lookup")
	}
	audit, err := creds.FindByClientID(ctx, clientID)
	if err != nil {
		t.Fatalf("find by client id after revoke: %v", err)
	}
	if !audit.RevokedAt.Valid {
		t.Fatal("revoked_at was not persisted")
	}
}
