//go:build integration

package model_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// 本测试验证登录查重/凭据查询在真实 PG 上只按 accounts.email_normalized 工作。
// 需要已迁移的本地 PG（同 user model 集成测试）。
func authIntegrationDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for integration tests")
	}
	return dsn
}

func TestCredentialLookupUsesNormalizedEmail(t *testing.T) {
	dsn := authIntegrationDSN(t)
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	base := time.Now().UnixNano() % 1_000_000_000
	accountID := fmt.Sprintf("it704_auth_%d", base)
	email := fmt.Sprintf("it704_auth_%d@test.local", base)
	if _, err := db.ExecContext(ctx,
		`insert into accounts (account_id, email_normalized) values ($1, $2)`, accountID, email); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from auth_credentials where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})
	if _, err := db.ExecContext(ctx,
		`insert into auth_credentials (account_id, password_hash, password_algo) values ($1, $2, $3)`,
		accountID, "bcrypt-hash", 1); err != nil {
		t.Fatalf("seed credential: %v", err)
	}

	credentials := model.NewAuthCredentialsModel(postgres.New(dsn))

	cred, err := credentials.FindAuthByEmailAndKind(ctx, email, sharemodel.AccountKindHuman)
	if err != nil {
		t.Fatalf("FindAuthByEmailAndKind: %v", err)
	}
	if cred.AccountID != accountID {
		t.Fatalf("credential account_id = %q, want %q", cred.AccountID, accountID)
	}

	// 大小写归一化由 logic 层保证；模型只按已规范化的值精确匹配。
	if _, err := credentials.FindAuthByEmailAndKind(ctx, "IT704_AUTH_"+fmt.Sprintf("%d", base)+"@TEST.LOCAL", sharemodel.AccountKindHuman); err == nil {
		t.Fatal("mixed-case email must not match without normalization")
	}

	exists, err := credentials.EmailExists(ctx, email)
	if err != nil || !exists {
		t.Fatalf("EmailExists(%q) = (%v, %v), want true", email, exists, err)
	}
	exists, err = credentials.EmailExists(ctx, fmt.Sprintf("missing_%d@test.local", base))
	if err != nil || exists {
		t.Fatalf("EmailExists(missing) = (%v, %v), want false", exists, err)
	}
}
