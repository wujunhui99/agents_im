//go:build integration

package publicidpg_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// TestDirectoryResolvesBothRepresentations exercises the SQL behind the
// transitional public-id read model against a real Postgres with migration 031
// applied. It covers the three lookups every service uses during the 180-day
// compatibility window: public -> internal, internal -> public, and batch.
func TestDirectoryResolvesBothRepresentations(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for directory integration tests")
	}
	ctx := context.Background()
	conn := postgres.New(dsn)
	dir := publicidpg.New(conn)

	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-dir-account-%d", uniq)
	groupID := fmt.Sprintf("it-dir-group-%d", uniq)
	messageID := uniq
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from messages where message_id = $1`, messageID)
		_, _ = conn.ExecCtx(context.Background(), `delete from groups where group_id = $1`, groupID)
		_, _ = conn.ExecCtx(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})
	if _, err := conn.ExecCtx(ctx, `insert into accounts (account_id) values ($1)`, accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	var publicAccountID string
	if err := conn.QueryRowCtx(ctx, &publicAccountID, `select public_id from accounts where account_id = $1`, accountID); err != nil {
		t.Fatalf("read account public_id: %v", err)
	}
	if _, err := conn.ExecCtx(ctx, `insert into groups (group_id, name, creator_account_id) values ($1, 'it', $2)`, groupID, accountID); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	var publicGroupID string
	if err := conn.QueryRowCtx(ctx, &publicGroupID, `select public_id from groups where group_id = $1`, groupID); err != nil {
		t.Fatalf("read group public_id: %v", err)
	}

	resolved, err := dir.Account(ctx, publicAccountID)
	if err != nil || resolved.Internal != accountID || resolved.Public != publicAccountID {
		t.Fatalf("Account(public) = %+v, %v", resolved, err)
	}
	resolved, err = dir.Account(ctx, accountID)
	if err != nil || resolved.Public != publicAccountID {
		t.Fatalf("Account(internal) = %+v, %v", resolved, err)
	}
	resolved, err = dir.Group(ctx, publicGroupID)
	if err != nil || resolved.Internal != groupID {
		t.Fatalf("Group(public) = %+v, %v", resolved, err)
	}

	accounts, err := dir.AccountPublicIDs(ctx, []string{accountID})
	if err != nil || accounts[accountID] != publicAccountID {
		t.Fatalf("AccountPublicIDs = %v, %v", accounts, err)
	}
	groups, err := dir.GroupPublicIDs(ctx, []string{groupID})
	if err != nil || groups[groupID] != publicGroupID {
		t.Fatalf("GroupPublicIDs = %v, %v", groups, err)
	}

	if _, err := dir.Account(ctx, "hum_ZZZZZZZZZZZZZZZZZZZZZZ"); err == nil {
		t.Fatal("unknown public account must return an error")
	}
}
