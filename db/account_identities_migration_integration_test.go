//go:build integration

package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// 036 迁移（Google 登录身份绑定）的真实 PG 验证：
//   - 迁移文件可重复执行（create table/index if not exists）；
//   - unique(provider, subject) 与 unique(account_id, provider) 生效；
//   - account_identities.account_id 外键 on delete cascade；
//   - 同一邮箱的人类 + Agent 账号都能存在，身份只绑人类账号。
//
// 需要已应用 001..035 的本地库：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./db/ -run AccountIdentities -count=1
func TestAccountIdentitiesMigrationIsIdempotentAndEnforcesUniques(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()

	content, err := os.ReadFile("migrations/036_account_identities.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	apply := func(attempt string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	apply("first")
	apply("second")

	uniq := time.Now().UnixNano()
	email := fmt.Sprintf("it-identity-mig-%d@example.test", uniq)
	humanID := fmt.Sprintf("it-identity-human-%d", uniq)
	agentID := fmt.Sprintf("it-identity-agent-%d", uniq)
	humanPublicID := fmt.Sprintf("hum_%022d", uniq%1_000_000_000_000_000_000)
	agentPublicID := fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)
	subject := fmt.Sprintf("google-sub-%d", uniq)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id in ($1, $2)`, humanID, agentID)
	})

	// 同一邮箱的人类 + Agent 账号（032 的分类唯一索引允许）。
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 1, $2, now(), $3), ($4, 2, $2, now(), $5)`,
		humanID, email, humanPublicID, agentID, agentPublicID); err != nil {
		t.Fatalf("seed human+agent accounts: %v", err)
	}

	if _, err := db.ExecContext(ctx, `
insert into account_identities (provider, subject, account_id, email, email_verified, picture, last_login_at)
values ('google', $1, $2, $3, true, 'https://example.test/avatar.png', now())`,
		subject, humanID, email); err != nil {
		t.Fatalf("insert identity: %v", err)
	}

	// unique(provider, subject)：同一 Google 身份不能绑定第二个账号。
	if _, err := db.ExecContext(ctx, `
insert into account_identities (provider, subject, account_id, email, email_verified)
values ('google', $1, $2, $3, true)`, subject, agentID, email); err == nil {
		t.Fatal("duplicate (provider, subject) must violate the primary key")
	}

	// unique(account_id, provider)：同一人类账号不能绑定第二个 Google 身份。
	if _, err := db.ExecContext(ctx, `
insert into account_identities (provider, subject, account_id, email, email_verified)
values ('google', $1, $2, $3, true)`, subject+"-other", humanID, email); err == nil {
		t.Fatal("duplicate (account_id, provider) must violate the unique index")
	}

	// 只允许非空 provider/subject。
	if _, err := db.ExecContext(ctx, `
insert into account_identities (provider, subject, account_id)
values ('', $1, $2)`, subject+"-blank", humanID); err == nil {
		t.Fatal("blank provider must violate the CHECK constraint")
	}

	// on delete cascade：删账号同时清掉绑定。
	if _, err := db.ExecContext(ctx, `delete from accounts where account_id = $1`, humanID); err != nil {
		t.Fatalf("delete human account: %v", err)
	}
	var remaining int
	if err := db.QueryRowContext(ctx, `select count(*) from account_identities where provider = 'google' and subject = $1`, subject).Scan(&remaining); err != nil {
		t.Fatalf("count identities: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("identity row survived account deletion (remaining=%d)", remaining)
	}

	// Agent 账号仍存在（删除人类账号不影响同邮箱 Agent）。
	var agents int
	if err := db.QueryRowContext(ctx, `select count(*) from accounts where account_id = $1`, agentID).Scan(&agents); err != nil {
		t.Fatalf("count agent: %v", err)
	}
	if agents != 1 {
		t.Fatalf("same-email agent account was removed (count=%d)", agents)
	}
}
