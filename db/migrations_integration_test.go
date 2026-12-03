//go:build integration

package db

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// 029 迁移（reserved_seq 拆分）的在线 / 幂等验证：
//   - 迁移文件可重复执行（add column if not exists + 条件回填 + comment）；
//   - 存量行（max_seq > reserved_seq）被回填到 reserved_seq = max_seq；
//   - 再执行一次不再改动已经正确的行（回填是 where reserved_seq < max_seq 的条件
//     UPDATE，在线迁移不会每次扫全表写）。
//
// 需要 DATABASE_URL / AGENTS_IM_POSTGRES_DSN 指向已应用 001..028 的库：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./db/ -count=1
func TestReservedSeqMigrationIsIdempotentAndBackfills(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	content, err := os.ReadFile("migrations/029_conversation_threads_reserved_seq.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	conn := postgres.New(dsn)
	ctx := context.Background()
	apply := func(attempt string) {
		t.Helper()
		if _, err := conn.ExecCtx(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}

	// 重复执行两次：新库上第一次建列，已有库上两次都必须是 no-op。
	apply("first")
	apply("second")

	var dataType string
	if err := conn.QueryRowCtx(ctx, &dataType, `
select data_type
from information_schema.columns
where table_schema = 'public' and table_name = 'conversation_threads' and column_name = 'reserved_seq'
`); err != nil {
		t.Fatalf("reserved_seq column is missing after migration: %v", err)
	}
	if dataType != "bigint" {
		t.Fatalf("reserved_seq type = %q, want bigint", dataType)
	}

	// 播种一条「迁移前形状」的行：max_seq 已写、reserved_seq 还是默认 0。
	uniq := time.Now().UnixNano()
	conversationID := fmt.Sprintf("group:it-rs-migration-%d", uniq)
	groupID := fmt.Sprintf("it-rs-migration-group-%d", uniq)
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, conversationID)
	})
	if _, err := conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, group_id, max_seq, reserved_seq)
values ($1, 2, $2, 42, 0)
`, conversationID, groupID); err != nil {
		t.Fatalf("seed pre-migration row: %v", err)
	}

	reservedOf := func() int64 {
		t.Helper()
		var reserved int64
		if err := conn.QueryRowCtx(ctx, &reserved,
			`select reserved_seq from conversation_threads where conversation_id = $1`, conversationID); err != nil {
			t.Fatalf("read reserved_seq: %v", err)
		}
		return reserved
	}
	if got := reservedOf(); got != 0 {
		t.Fatalf("seeded reserved_seq = %d, want 0", got)
	}

	// 回填：where reserved_seq < max_seq 把存量行抬到 max_seq。
	apply("backfill")
	if got := reservedOf(); got != 42 {
		t.Fatalf("reserved_seq after backfill = %d, want 42 (max_seq)", got)
	}

	// 再跑一次：已经正确的行不再变化（幂等 + 条件更新不重写）。
	apply("backfill rerun")
	if got := reservedOf(); got != 42 {
		t.Fatalf("reserved_seq after idempotent rerun = %d, want 42", got)
	}

	// 新行不写 reserved_seq 时取默认 0，max_seq 独立推进。
	newConversationID := conversationID + "-new"
	newGroupID := groupID + "-new"
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, newConversationID)
	})
	if _, err := conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, group_id, max_seq)
values ($1, 2, $2, 5)
`, newConversationID, newGroupID); err != nil {
		t.Fatalf("insert row relying on the default: %v", err)
	}
	var newReserved int64
	if err := conn.QueryRowCtx(ctx, &newReserved,
		`select reserved_seq from conversation_threads where conversation_id = $1`, newConversationID); err != nil {
		t.Fatalf("read new row reserved_seq: %v", err)
	}
	if newReserved != 0 {
		t.Fatalf("new row reserved_seq = %d, want 0 (column default)", newReserved)
	}
}

// 031 迁移的在线 / 幂等验证：
//   - 文件可重复执行（add column if not exists + 条件回填 + 唯一索引 + 非空收紧）；
//   - 新行不显式写 public_id 时由列默认值生成 hum_/grp_/msg_/med_ 前缀的 22 位 base62；
//   - public_id 唯一索引拒绝重复值。
//
// 需要 DATABASE_URL / AGENTS_IM_POSTGRES_DSN 指向已应用 001..030 的库：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./db/ -count=1
func TestPublicIDMigrationIsIdempotentAndBackfills(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	content, err := os.ReadFile("migrations/031_public_ids.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	conn := postgres.New(dsn)
	ctx := context.Background()
	apply := func(attempt string) {
		t.Helper()
		if _, err := conn.ExecCtx(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	apply("first")
	apply("second")

	for _, table := range []string{"accounts", "groups", "messages", "media_objects"} {
		var dataType string
		if err := conn.QueryRowCtx(ctx, &dataType, `
select data_type
from information_schema.columns
where table_schema = 'public' and table_name = $1 and column_name = 'public_id'
`, table); err != nil {
			t.Fatalf("%s.public_id is missing after migration: %v", table, err)
		}
		if dataType != "character varying" {
			t.Fatalf("%s.public_id type = %q, want character varying", table, dataType)
		}
	}

	// A fresh row relying on the column default gets a valid, registered prefix.
	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-public-id-%d", uniq)
	groupID := fmt.Sprintf("it-public-id-group-%d", uniq)
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from accounts where account_id = $1`, accountID)
		_, _ = conn.ExecCtx(context.Background(), `delete from groups where group_id = $1`, groupID)
	})
	if _, err := conn.ExecCtx(ctx, `insert into accounts (account_id) values ($1)`, accountID); err != nil {
		t.Fatalf("insert account relying on public_id default: %v", err)
	}
	var accountPublicID string
	if err := conn.QueryRowCtx(ctx, &accountPublicID,
		`select public_id from accounts where account_id = $1`, accountID); err != nil {
		t.Fatalf("read account public_id: %v", err)
	}
	if !strings.HasPrefix(accountPublicID, "hum_") || len(accountPublicID) != len("hum_")+22 {
		t.Fatalf("account public_id = %q, want hum_ + 22 base62", accountPublicID)
	}

	if _, err := conn.ExecCtx(ctx, `insert into groups (group_id, name, creator_account_id) values ($1, 'it', $2)`, groupID, accountID); err != nil {
		t.Fatalf("insert group relying on public_id default: %v", err)
	}
	var groupPublicID string
	if err := conn.QueryRowCtx(ctx, &groupPublicID,
		`select public_id from groups where group_id = $1`, groupID); err != nil {
		t.Fatalf("read group public_id: %v", err)
	}
	if !strings.HasPrefix(groupPublicID, "grp_") || len(groupPublicID) != len("grp_")+22 {
		t.Fatalf("group public_id = %q, want grp_ + 22 base62", groupPublicID)
	}

	// The unique index must reject a duplicate public id.
	if _, err := conn.ExecCtx(ctx,
		`insert into accounts (account_id, public_id) values ($1, $2)`, accountID+"-dup", accountPublicID); err == nil {
		t.Fatalf("duplicate public_id %q was accepted; unique index is missing", accountPublicID)
	}
}
