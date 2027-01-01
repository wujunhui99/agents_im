//go:build integration

package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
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

// 032 迁移的在线 / 幂等 / 唯一性验证：
//   - 文件可重复执行；
//   - 旧的全局 email 唯一索引被删除，新的 (human/agent, email) 唯一索引生效；
//   - 同一邮箱可以并存 1 个人类 + 1 个 Agent，但同类内仍拒绝重复；
//   - 存量 account_type 不被改写；
//   - agent_profiles / agent_credentials 表存在。
//
// 需要 DATABASE_URL / AGENTS_IM_POSTGRES_DSN 指向已应用 001..031 的库。
func TestAgentIdentityMigrationIsIdempotentAndEnforcesPerKindEmail(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	content, err := os.ReadFile("migrations/032_agent_identity.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	// 事务内执行并回滚：避免并行集成测试看到 032 的临时 DDL，也不污染共享库。
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	apply := func(attempt string) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}

	uniq := time.Now().UnixNano()
	prefix := fmt.Sprintf("it-agent-id-%d", uniq)
	humanID := prefix + "-human"
	agentID := prefix + "-agent"
	email := prefix + "@example.test"
	// 先播种一条“迁移前”的 test 账号（account_type=3），迁移后必须保持原值。
	testID := prefix + "-test"
	if _, err := tx.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at)
values ($1, 3, $2, now())
on conflict (account_id) do nothing`, testID, prefix+"-test@example.test"); err != nil {
		t.Fatalf("seed pre-migration account: %v", err)
	}

	apply("first")
	apply("second")

	var accountType int64
	if err := tx.QueryRowContext(ctx, `select account_type from accounts where account_id = $1`, testID).Scan(&accountType); err != nil {
		t.Fatalf("read preserved account_type: %v", err)
	}
	if accountType != 3 {
		t.Fatalf("existing account_type = %d, want 3 (unchanged)", accountType)
	}

	var oldIndex, newIndex int
	if err := tx.QueryRowContext(ctx, `
select count(*) from pg_indexes where schemaname='public' and tablename='accounts' and indexname='accounts_email_normalized_uniq'`).Scan(&oldIndex); err != nil {
		t.Fatalf("read old index: %v", err)
	}
	if int64(oldIndex) != 0 {
		t.Fatalf("accounts_email_normalized_uniq still exists")
	}
	if err := tx.QueryRowContext(ctx, `
select count(*) from pg_indexes where schemaname='public' and tablename='accounts' and indexname='accounts_account_type_email_uniq'`).Scan(&newIndex); err != nil {
		t.Fatalf("read new index: %v", err)
	}
	if int64(newIndex) != 1 {
		t.Fatalf("accounts_account_type_email_uniq missing")
	}

	for _, table := range []string{"agent_profiles", "agent_credentials"} {
		var exists bool
		if err := tx.QueryRowContext(ctx, `
select exists(select 1 from information_schema.tables where table_schema='public' and table_name=$1)`, table).Scan(&exists); err != nil {
			t.Fatalf("read table %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("table %s is missing after migration", table)
		}
	}

	insert := func(id string, accountType int64, email string) error {
		_, err := tx.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at)
values ($1, $2, $3, now())`, id, accountType, email)
		return err
	}
	if err := insert(humanID, 1, email); err != nil {
		t.Fatalf("insert human: %v", err)
	}
	// 同一邮箱的 Agent 必须允许。
	if err := insert(agentID, 2, email); err != nil {
		t.Fatalf("insert agent with the same email as human: %v", err)
	}
	// 第二个人类 / 第二个 Agent 必须被拒绝。savepoint 隔离预期失败，
	// 否则第一条失败会把整个事务置为 aborted，后一条就无法真正验证唯一索引。
	for _, tc := range []struct {
		savepoint string
		id        string
		kind      int64
	}{
		{"dup_human", prefix + "-human-2", 1},
		{"dup_agent", prefix + "-agent-2", 2},
	} {
		if _, err := tx.ExecContext(ctx, "savepoint "+tc.savepoint); err != nil {
			t.Fatalf("savepoint: %v", err)
		}
		if err := insert(tc.id, tc.kind, email); err == nil {
			t.Fatalf("duplicate account %s (type %d) was accepted", tc.id, tc.kind)
		}
		if _, err := tx.ExecContext(ctx, "rollback to savepoint "+tc.savepoint); err != nil {
			t.Fatalf("rollback to savepoint: %v", err)
		}
	}
}

// 033 迁移的在线 / 幂等 / 约束验证：
//   - 文件可重复执行（create table/index if not exists、add column if not exists、
//     DO 块按 pg_constraint 判重）；
//   - organizations 默认 max_members=200，public_id 由 031 的 org_ 默认函数生成；
//   - organization_members 的 (org_id, account_id) 主键拒绝重复成员；
//   - invite_code 唯一；
//   - groups.org_id 可空，删除组织时 on delete set null。
//
// 需要 DATABASE_URL / AGENTS_IM_POSTGRES_DSN 指向已应用 001..032 的库。
func TestOrganizationMigrationIsIdempotentAndEnforcesMembershipConstraints(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	content, err := os.ReadFile("migrations/033_organizations.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	// 事务内执行并回滚：DDL 可回滚，且不会让并行集成测试看到半成品表。
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	apply := func(attempt string) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	apply("first")
	apply("second")

	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-org-account-%d", uniq)
	orgID := int64(9_000_000_000_000_000) + uniq%1_000_000
	orgID2 := orgID + 1
	groupID := fmt.Sprintf("it-org-group-%d", uniq)
	invite := fmt.Sprintf("it-invite-%d", uniq)
	if _, err := tx.ExecContext(ctx, `insert into accounts (account_id) values ($1)`, accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `
insert into organizations (org_id, name, description, invite_code, created_by)
values ($1, 'IT Org', 'integration', $2, $3)`, orgID, invite, accountID); err != nil {
		t.Fatalf("insert organization relying on defaults: %v", err)
	}

	var (
		gotPublicID   string
		gotMaxMembers int
		gotStatus     int
	)
	if err := tx.QueryRowContext(ctx, `
select public_id, max_members, status from organizations where org_id = $1`, orgID).
		Scan(&gotPublicID, &gotMaxMembers, &gotStatus); err != nil {
		t.Fatalf("read organization defaults: %v", err)
	}
	if !strings.HasPrefix(gotPublicID, "org_") || len(gotPublicID) != len("org_")+22 {
		t.Fatalf("organization public_id = %q, want org_ + 22 base62", gotPublicID)
	}
	if gotMaxMembers != 200 {
		t.Fatalf("default max_members = %d, want 200", gotMaxMembers)
	}
	if gotStatus != 1 {
		t.Fatalf("default status = %d, want 1 (active)", gotStatus)
	}

	// 成员主键 (org_id, account_id) 必须拒绝同一账号重复加入。
	if _, err := tx.ExecContext(ctx, `
insert into organization_members (org_id, account_id, role) values ($1, $2, 1)`, orgID, accountID); err != nil {
		t.Fatalf("insert owner member: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "savepoint dup_member"); err != nil {
		t.Fatalf("savepoint: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `
insert into organization_members (org_id, account_id, role) values ($1, $2, 3)`, orgID, accountID); err == nil {
		t.Fatalf("duplicate organization member was accepted; unique (org_id, account_id) is missing")
	}
	if _, err := tx.ExecContext(ctx, "rollback to savepoint dup_member"); err != nil {
		t.Fatalf("rollback to savepoint: %v", err)
	}

	// invite_code 唯一。失败后回滚到 savepoint，保持事务可继续。
	if _, err := tx.ExecContext(ctx, "savepoint dup_invite"); err != nil {
		t.Fatalf("savepoint: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `
insert into organizations (org_id, name, invite_code, created_by) values ($1, 'IT Org 2', $2, $3)`,
		orgID2, invite, accountID); err == nil {
		t.Fatalf("duplicate invite_code %q was accepted; unique index is missing", invite)
	}
	if _, err := tx.ExecContext(ctx, "rollback to savepoint dup_invite"); err != nil {
		t.Fatalf("rollback to savepoint: %v", err)
	}

	// groups.org_id 可空；组织群写入后删除组织，群行的 org_id 置空（on delete set null），
	// 群本身保留为个人/独立群。
	if _, err := tx.ExecContext(ctx, `
insert into groups (group_id, name, creator_account_id, org_id) values ($1, 'IT Group', $2, $3)`,
		groupID, accountID, orgID); err != nil {
		t.Fatalf("insert organization group: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `delete from organizations where org_id = $1`, orgID); err != nil {
		t.Fatalf("delete organization: %v", err)
	}
	var groupOrgID sql.NullInt64
	if err := tx.QueryRowContext(ctx, `select org_id from groups where group_id = $1`, groupID).Scan(&groupOrgID); err != nil {
		t.Fatalf("read group org_id: %v", err)
	}
	if groupOrgID.Valid {
		t.Fatalf("group org_id = %d after organization delete, want NULL", groupOrgID.Int64)
	}
}

// 053 migration (issue #743) allows ONLY the exact operator-provisioned
// admin@agenticim.xyz mailbox while every other reserved prefix/address stays
// blocked. Re-running the migration is idempotent.
//
// Requires DATABASE_URL / AGENTS_IM_POSTGRES_DSN pointing at a database with
// migrations 001..052 applied.
func TestMailboxAdminReservedExceptionMigrationIsIdempotent(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	content, err := os.ReadFile("migrations/053_mailbox_admin_reserved_exception.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	// Run inside a transaction and always roll back: the constraint swap and
	// test inserts never persist in the shared integration database.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	apply := func(attempt string) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	apply("first")
	apply("second")

	uniq := time.Now().UnixNano()
	insert := func(savepoint, agentID, address, prefix, domain string) error {
		t.Helper()
		if _, err := tx.ExecContext(ctx, "savepoint "+savepoint); err != nil {
			t.Fatalf("savepoint %s: %v", savepoint, err)
		}
		_, err := tx.ExecContext(ctx, `
insert into mail.mailboxes (owner_account_id, address, prefix, domain)
values ($1, $2, $3, $4)`, agentID, address, prefix, domain)
		if _, rbErr := tx.ExecContext(ctx, "rollback to savepoint "+savepoint); rbErr != nil {
			t.Fatalf("rollback to savepoint %s: %v", savepoint, rbErr)
		}
		return err
	}

	if err := insert(
		"admin_exact",
		fmt.Sprintf("agt_it_admin_exact_%d", uniq),
		"admin@agenticim.xyz", "admin", "agenticim.xyz",
	); err != nil {
		t.Fatalf("exact operator-provisioned admin@agenticim.xyz was rejected: %v", err)
	}
	if err := insert(
		"normal_mailbox",
		fmt.Sprintf("agt_it_normal_%d", uniq),
		"normal@agenticim.xyz", "normal", "agenticim.xyz",
	); err != nil {
		t.Fatalf("ordinary non-reserved mailbox was rejected: %v", err)
	}
	for i, tc := range []struct {
		name    string
		address string
		prefix  string
		domain  string
	}{
		{"admin_other_domain", "admin@agtim.io", "admin", "agtim.io"},
		{"administrator", "administrator@agenticim.xyz", "administrator", "agenticim.xyz"},
		{"postmaster", "postmaster@agenticim.xyz", "postmaster", "agenticim.xyz"},
		{"root", "root@agenticim.xyz", "root", "agenticim.xyz"},
	} {
		if err := insert(
			fmt.Sprintf("rejected_%d", i),
			fmt.Sprintf("agt_it_reject_%d_%d", i, uniq),
			tc.address, tc.prefix, tc.domain,
		); err == nil {
			t.Fatalf("%s (%s) was accepted; reserved prefix constraint is too wide", tc.name, tc.address)
		}
	}
}
