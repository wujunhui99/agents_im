package db

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestInternalAgentIDMigrationConvertsDatabaseGeneratedIDsToBigint(t *testing.T) {
	migration := readMigration(t, "013_internal_agent_ids_bigint.sql")

	requiredBigintColumns := []string{
		"agents.agent_id",
		"agent_prompts.prompt_id",
		"mcp_servers.server_id",
		"agent_tools.tool_id",
		"agent_tools.mcp_server_id",
		"agent_skills.skill_id",
		"agent_prompt_bindings.agent_id",
		"agent_prompt_bindings.prompt_id",
		"agent_tool_bindings.agent_id",
		"agent_tool_bindings.tool_id",
		"agent_skill_bindings.agent_id",
		"agent_skill_bindings.skill_id",
		"agent_runs.run_id",
		"agent_runs.agent_id",
		"agent_tool_calls.tool_call_id",
		"agent_tool_calls.run_id",
		"agent_tool_calls.agent_id",
		"agent_tool_calls.tool_id",
		"agent_file_reads.file_read_id",
		"agent_file_reads.run_id",
		"agent_file_reads.agent_id",
		"agent_file_reads.skill_id",
		"agent_python_execs.python_exec_id",
		"agent_python_execs.run_id",
		"agent_python_execs.agent_id",
	}
	for _, tableColumn := range requiredBigintColumns {
		table, column, ok := strings.Cut(tableColumn, ".")
		if !ok {
			t.Fatalf("invalid table.column fixture: %s", tableColumn)
		}
		if !altersColumnToBigint(migration, table, column) {
			t.Fatalf("migration 013 must convert %s to bigint", tableColumn)
		}
	}

	for _, tableColumn := range []string{
		"agents.agent_id",
		"agent_prompts.prompt_id",
		"mcp_servers.server_id",
		"agent_tools.tool_id",
		"agent_skills.skill_id",
		"agent_runs.run_id",
		"agent_tool_calls.tool_call_id",
		"agent_file_reads.file_read_id",
		"agent_python_execs.python_exec_id",
	} {
		table, column, _ := strings.Cut(tableColumn, ".")
		if !addsIdentity(migration, table, column) {
			t.Fatalf("migration 013 must add identity generation to %s", tableColumn)
		}
	}
}

func TestInternalAgentIDMigrationDoesNotAddNewPrefixedTextDefaults(t *testing.T) {
	migration := readMigration(t, "013_internal_agent_ids_bigint.sql")
	prefixedIDDefault := regexp.MustCompile(`(?i)_id\s+text\s+primary\s+key\s+default\s+\('[a-z_]+_'\s*\|\|`)
	if match := prefixedIDDefault.FindString(migration); match != "" {
		t.Fatalf("migration 013 creates prefixed text id default %q; use bigint identity instead", match)
	}
}

func readMigration(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile("migrations/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// 047 adds the optional single owning organization to mail.mailboxes. It must
// stay additive/idempotent (nullable add column, guarded shape constraint,
// partial index) and must not backfill existing owner-only mailboxes.
func TestMailboxOrganizationMigrationAddsOptionalSingleOrgAssociation(t *testing.T) {
	migration := readMigration(t, "047_mailbox_organizations.sql")

	addColumn := regexp.MustCompile("(?is)alter\\s+table\\s+mail\\.mailboxes\\s+add\\s+column\\s+if\\s+not\\s+exists\\s+org_id\\s+varchar\\(32\\)")
	if !addColumn.MatchString(migration) {
		t.Fatal("migration 047 must add nullable mail.mailboxes.org_id varchar(32) idempotently")
	}
	if regexp.MustCompile("(?is)update\\s+mail\\.mailboxes\\s+set\\s+org_id").MatchString(migration) {
		t.Fatal("migration 047 must not backfill existing mailboxes into an organization")
	}
	if !regexp.MustCompile("(?is)check\\s*\\(org_id\\s+is\\s+null\\s+or\\s+org_id\\s+~\\s+'\\^org_\\[0-9A-Za-z\\]\\{22\\}\\$'\\)").MatchString(migration) {
		t.Fatal("migration 047 must constrain org_id to null or an org_ public id")
	}
	partialIndex := regexp.MustCompile("(?is)create\\s+index\\s+if\\s+not\\s+exists\\s+mailboxes_org_id_idx\\s+on\\s+mail\\.mailboxes\\s*\\(org_id,\\s*created_at,\\s*id\\)\\s+where\\s+org_id\\s+is\\s+not\\s+null")
	if !partialIndex.MatchString(migration) {
		t.Fatal("migration 047 must create the partial mailboxes_org_id_idx for org listings")
	}
}

func altersColumnToBigint(migration, table, column string) bool {
	pattern := regexp.MustCompile(`(?is)alter\s+table\s+if\s+exists\s+` + regexp.QuoteMeta(table) + `\s+alter\s+column\s+` + regexp.QuoteMeta(column) + `\s+type\s+bigint\b`)
	return pattern.MatchString(migration)
}

func addsIdentity(migration, table, column string) bool {
	pattern := regexp.MustCompile(`(?is)alter\s+table\s+if\s+exists\s+` + regexp.QuoteMeta(table) + `\s+alter\s+column\s+` + regexp.QuoteMeta(column) + `\s+add\s+generated\s+by\s+default\s+as\s+identity\b`)
	return pattern.MatchString(migration)
}

// 029 把 seq 的「预留水位」拆到独立列：add column 必须带 if not exists + 常量默认
// （PG 在线、幂等），回填必须带 reserved_seq < max_seq 条件（存量行抬到 max_seq，
// 重跑不重写）。
func TestReservedSeqMigrationAddsColumnAndBackfillsIdempotently(t *testing.T) {
	migration := readMigration(t, "029_conversation_threads_reserved_seq.sql")

	addColumn := regexp.MustCompile(`(?is)alter\s+table\s+conversation_threads\s+add\s+column\s+if\s+not\s+exists\s+reserved_seq\s+bigint\s+not\s+null\s+default\s+0`)
	if !addColumn.MatchString(migration) {
		t.Fatal("migration 029 must add conversation_threads.reserved_seq bigint not null default 0 idempotently")
	}

	backfill := regexp.MustCompile(`(?is)update\s+conversation_threads\s+set\s+reserved_seq\s*=\s*greatest\s*\(\s*reserved_seq\s*,\s*max_seq\s*\)\s+where\s+reserved_seq\s*<\s*max_seq`)
	if !backfill.MatchString(migration) {
		t.Fatal("migration 029 must backfill reserved_seq = greatest(reserved_seq, max_seq) only where reserved_seq < max_seq")
	}
}

// 031 是对外 public_id 层的地基：每张对外实体表都必须有 public_id 列、可重跑
// 的 NULL 回填、唯一索引和非空收紧，且前缀与 pkg/publicid 注册表一致。
func TestPublicIDMigrationAddsColumnsBackfillsAndIndexes(t *testing.T) {
	migration := readMigration(t, "031_public_ids.sql")

	tables := []struct {
		table  string
		prefix string
	}{
		{"accounts", "hum"},
		{"groups", "grp"},
		{"messages", "msg"},
		{"media_objects", "med"},
	}
	for _, tc := range tables {
		addColumn := regexp.MustCompile(`(?is)alter\s+table\s+` + regexp.QuoteMeta(tc.table) + `\s+add\s+column\s+if\s+not\s+exists\s+public_id\s+varchar\(32\)`)
		if !addColumn.MatchString(migration) {
			t.Fatalf("migration 031 must add %s.public_id (nullable, if not exists)", tc.table)
		}
		backfill := regexp.MustCompile(`(?is)update\s+` + regexp.QuoteMeta(tc.table) + `\s+set\s+public_id\s*=\s*agents_im_public_id\('` + tc.prefix + `'\)\s+where\s+public_id\s+is\s+null`)
		if !backfill.MatchString(migration) {
			t.Fatalf("migration 031 must backfill %s.public_id only where NULL", tc.table)
		}
		uniqueIdx := regexp.MustCompile(`(?is)create\s+unique\s+index\s+if\s+not\s+exists\s+` + regexp.QuoteMeta(tc.table) + `_public_id_uidx`)
		if !uniqueIdx.MatchString(migration) {
			t.Fatalf("migration 031 must create a unique index on %s.public_id", tc.table)
		}
		defaultFn := regexp.MustCompile(`(?is)alter\s+table\s+` + regexp.QuoteMeta(tc.table) + `\s+alter\s+column\s+public_id\s+set\s+default\s+agents_im_public_id\('` + tc.prefix + `'\)`)
		if !defaultFn.MatchString(migration) {
			t.Fatalf("migration 031 must default %s.public_id to agents_im_public_id(%s)", tc.table, tc.prefix)
		}
		setNotNull := regexp.MustCompile(`(?is)alter\s+table\s+` + regexp.QuoteMeta(tc.table) + `\s+alter\s+column\s+public_id\s+set\s+not\s+null`)
		if !setNotNull.MatchString(migration) {
			t.Fatalf("migration 031 must tighten %s.public_id to NOT NULL", tc.table)
		}
	}

	for _, fragment := range []string{
		"create or replace function agents_im_base62_uuid",
		"create or replace function agents_im_public_id",
		"gen_random_uuid()",
		"'0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz'",
		"repeat('0', 22)",
		"lpad(encoded, 22, '0')",
	} {
		if !strings.Contains(migration, fragment) {
			t.Fatalf("migration 031 is missing %q", fragment)
		}
	}
}

// 迁移必须保留可回滚的旧路径：它只新增列/索引/函数，不删除、不改写任何旧主键，
// 也不碰 conversation_id 的 group:/single: 形状（Phase 2 才换 conv_）。
func TestPublicIDMigrationDoesNotRewriteLegacyKeys(t *testing.T) {
	migration := readMigration(t, "031_public_ids.sql")
	// Ignore the rollback recipe in the header comments; only executable SQL
	// must be additive.
	var executable []string
	for _, line := range strings.Split(migration, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--") {
			continue
		}
		executable = append(executable, line)
	}
	sql := strings.ToLower(strings.Join(executable, "\n"))
	for _, forbidden := range []string{
		"drop table",
		"drop column",
		"truncate",
		"delete from",
		"conversation_id =",
		"alter table messages alter column message_id",
		"alter table media_objects alter column media_id",
	} {
		if strings.Contains(sql, forbidden) {
			t.Fatalf("migration 031 must not contain %q (migration must be additive/rollback-safe)", forbidden)
		}
	}
}

// 032 把邮箱唯一性从全局改成 human/agent 分类内唯一，并新增 Agent 资料/凭证表。
// 迁移不得改写存量 account_type（0/1/2/3 语义保持不变）。
func TestAgentIdentityMigrationKeepsAccountTypeAndAddsPerKindEmail(t *testing.T) {
	migration := readMigration(t, "032_agent_identity.sql")
	lower := strings.ToLower(migration)

	for _, fragment := range []string{
		"drop index if exists accounts_email_normalized_uniq",
		"create unique index if not exists accounts_account_type_email_uniq",
		"case when account_type = 2 then 'agent' else 'human' end",
		"where email_normalized <> ''",
		"create table if not exists agent_profiles",
		"create table if not exists agent_credentials",
		"secret_hash",
		"revoked_at",
	} {
		if !strings.Contains(lower, strings.ToLower(fragment)) {
			t.Fatalf("migration 032 is missing %q", fragment)
		}
	}

	// 只允许新增/删除索引与表，禁止改写存量账号类型/邮箱。
	for _, forbidden := range []string{
		"update accounts set account_type",
		"update accounts\nset account_type",
		"alter table accounts alter column account_type",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("migration 032 must not rewrite existing account_type (%q)", forbidden)
		}
	}

	// 回滚说明必须给出恢复全局唯一索引的路径。
	for _, fragment := range []string{
		"回滚",
		"drop table if exists agent_credentials",
		"drop table if exists agent_profiles",
		"create unique index if not exists accounts_email_normalized_uniq",
	} {
		if !strings.Contains(migration, fragment) {
			t.Fatalf("migration 032 rollback note is missing %q", fragment)
		}
	}
}

// 034 建 OAuth 2.1 AS 与 MCP 审计表。MCP 2026-07-28 是无状态传输，迁移里不得
// 出现 mcp_sessions；token/code 只存 hash；索引覆盖 token hash、client 与 Agent 账号。
func TestMCPOAuthMigrationIsStatelessAndHashesTokens(t *testing.T) {
	migration := readMigration(t, "034_mcp_oauth.sql")
	lower := strings.ToLower(migration)

	for _, fragment := range []string{
		"create table if not exists oauth_clients",
		"create table if not exists oauth_authorization_codes",
		"create table if not exists oauth_tokens",
		"create table if not exists oauth_consents",
		"create table if not exists mcp_tool_calls",
		"code_hash text primary key",
		"token_hash text primary key",
		"revoked_at",
		"replaced_by_hash",
		"code_challenge_method text not null default 's256'",
		"on conflict (client_id) do nothing",
		"create index if not exists oauth_tokens_client_idx",
		"create index if not exists oauth_tokens_account_idx",
		"create index if not exists mcp_tool_calls_account_tool_idx",
	} {
		if !strings.Contains(lower, strings.ToLower(fragment)) {
			t.Fatalf("migration 034 is missing %q", fragment)
		}
	}

	// 无状态 MCP：不得建 session 表，也不得存 token/code/secret 明文。
	for _, forbidden := range []string{
		"create table if not exists mcp_sessions",
		"references mcp_sessions",
		"access_token text",
		"refresh_token text",
		"\n  code text",
		"client_secret text",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("migration 034 must not contain %q", forbidden)
		}
	}

	if !strings.Contains(migration, "回滚") {
		t.Fatal("migration 034 is missing a rollback note")
	}
}

// 033 是组织域的地基：organizations 主表（org_ 公共 id、默认 200 上限）、
// organization_members 多对多成员关系（角色/状态 + 唯一成员键），以及
// groups.org_id（null = 个人/独立群）。测试钉住迁移形状，防止静默改模型。
func TestOrganizationMigrationAddsOrganizationTablesAndGroupOwnership(t *testing.T) {
	migration := readMigration(t, "033_organizations.sql")

	for _, fragment := range []string{
		"create table if not exists organizations",
		"org_id bigint primary key",
		"public_id varchar(32) not null default agents_im_public_id('org')",
		"max_members integer not null default 200",
		"invite_code varchar(32) not null",
		"created_by text not null references accounts(account_id)",
		"organizations_max_members_positive",
		"organizations_status_valid",
		"create unique index if not exists organizations_public_id_uidx",
		"create unique index if not exists organizations_invite_code_uidx",
		"create table if not exists organization_members",
		"primary key (org_id, account_id)",
		"references organizations(org_id) on delete cascade",
		"references accounts(account_id) on delete cascade",
		"organization_members_role_valid",
		"organization_members_status_valid",
		"create index if not exists organization_members_account_status_idx\n  on organization_members (account_id, status, org_id)",
		"alter table groups add column if not exists org_id bigint",
		"groups_org_id_fkey",
		"foreign key (org_id) references organizations(org_id) on delete set null",
		"create index if not exists groups_org_id_idx\n  on groups (org_id)\n  where org_id is not null",
	} {
		if !strings.Contains(migration, fragment) {
			t.Fatalf("migration 033 is missing %q", fragment)
		}
	}

}

// 035 让 oauth_clients 同时容纳 DCR（RFC 7591）与 CIMD 客户端：client_id 不再
// 外键到 agent_credentials，account_id 可空，新增 DCR 元数据列，auth method 允许
// none，并用 source 区分 agent / dcr / cimd。测试钉住迁移形状，防止把 DCR 支持改回
// 「必须是 Agent」。
func TestOAuthDynamicClientsMigrationSupportsDCRAndCIMD(t *testing.T) {
	migration := readMigration(t, "035_oauth_dynamic_clients.sql")
	lower := strings.ToLower(migration)

	for _, fragment := range []string{
		"alter table if exists oauth_clients\n  drop constraint if exists oauth_clients_client_id_fkey",
		"alter column account_id drop not null",
		"add column if not exists client_secret_hash text",
		"add column if not exists client_uri text",
		"add column if not exists logo_uri text",
		"add column if not exists software_id text",
		"add column if not exists registration_access_token_hash text",
		"add column if not exists source text not null default 'agent'",
		"update oauth_clients\nset source = 'agent'",
		"token_endpoint_auth_method in ('client_secret_basic', 'client_secret_post', 'none')",
		"check (source in ('agent', 'dcr', 'cimd'))",
		"create index if not exists oauth_clients_source_idx",
	} {
		if !strings.Contains(lower, strings.ToLower(fragment)) {
			t.Fatalf("migration 035 is missing %q", fragment)
		}
	}

	// 迁移只扩展，不销毁存量 Agent client 数据；secret 只允许哈希列。
	for _, forbidden := range []string{
		"drop table",
		"truncate",
		"drop column if exists account_id",
		"client_secret text",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("migration 035 must not contain %q", forbidden)
		}
	}
	if !strings.Contains(migration, "回滚") {
		t.Fatal("migration 035 is missing a rollback note")
	}
}

// 036 建 account_identities：人类账号的外部 OIDC 身份绑定。
// 钉住 provider/subject 唯一、account+provider 唯一、provider+email 查询索引，
// 以及只读快照列（email/email_verified/picture）；Agent 不参与 Google 登录。
func TestAccountIdentitiesMigrationAddsOIDCLinkage(t *testing.T) {
	migration := readMigration(t, "036_account_identities.sql")
	lower := strings.ToLower(migration)

	for _, fragment := range []string{
		"create table if not exists account_identities",
		"provider text not null",
		"subject text not null",
		"account_id text not null references accounts(account_id) on delete cascade",
		"email text not null default ''",
		"email_verified boolean not null default false",
		"picture text not null default ''",
		"created_at timestamptz not null default now()",
		"last_login_at timestamptz",
		"primary key (provider, subject)",
		"create unique index if not exists account_identities_account_provider_uidx",
		"on account_identities (account_id, provider)",
		"create index if not exists account_identities_provider_email_idx",
		"on account_identities (provider, email)",
	} {
		if !strings.Contains(lower, strings.ToLower(fragment)) {
			t.Fatalf("migration 036 is missing %q", fragment)
		}
	}

	// 身份绑定表不承载密码/token 明文；只允许 email_verified 这一布尔快照。
	for _, forbidden := range []string{
		"password",
		"secret",
		"access_token",
		"refresh_token",
		"id_token",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("migration 036 must not contain %q", forbidden)
		}
	}

	if !strings.Contains(migration, "回滚") {
		t.Fatal("migration 036 is missing a rollback note")

	}
}

// 039 回填修复上线前注册/轮换留下的缺失 Agent client：从 agent_credentials +
// accounts（+ profiles 取展示名）生成 source='agent' 的 oauth_clients 行，且只
// 做 INSERT ... ON CONFLICT DO NOTHING，绝不覆盖已存在的 Agent/DCR/CIMD client。
func TestOAuthAgentClientBackfillMigrationOnlyInsertsMissingRows(t *testing.T) {
	migration := readMigration(t, "039_oauth_agent_client_backfill.sql")
	lower := strings.ToLower(migration)

	for _, fragment := range []string{
		"insert into oauth_clients",
		"from agent_credentials c",
		"join accounts a",
		"a.account_type = 2",
		"left join profiles p",
		"'[\"client_credentials\"]'::jsonb",
		"'client_secret_post'",
		"'agent'",
		"where c.revoked_at is null",
		"on conflict (client_id) do nothing",
	} {
		if !strings.Contains(lower, strings.ToLower(fragment)) {
			t.Fatalf("migration 039 is missing %q", fragment)
		}
	}

	// 回填必须幂等：冲突时不能更新已有行（尤其不能把 DCR/CIMD 改成 agent）。
	for _, forbidden := range []string{
		"do update",
		"drop table",
		"truncate",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("migration 039 must not contain %q", forbidden)
		}
	}
	if !strings.Contains(migration, "回滚") {
		t.Fatal("migration 039 is missing a rollback note")
	}
}

// 048 upgrades the historical free mailbox base_quantity from 2 to 3 for
// existing Agents (issue #727). It must be idempotent and must not rewrite
// mailboxes, messages or grants.
func TestMailboxFreeQuotaMigrationBumpsTwoToThreeIdempotently(t *testing.T) {
	migration := readMigration(t, "048_mailbox_free_quota_three.sql")
	defaultAlter := regexp.MustCompile(`(?is)alter\s+table\s+mail\.quota_subjects\s+alter\s+column\s+base_quantity\s+set\s+default\s+3`)
	if !defaultAlter.MatchString(migration) {
		t.Fatal("migration 048 must set the quota_subjects.base_quantity default to 3 idempotently")
	}
	update := regexp.MustCompile(`(?is)update\s+mail\.quota_subjects\s+set\s+base_quantity\s*=\s*3(?:\s*,\s*updated_at\s*=\s*now\(\))?\s+where\s+base_quantity\s*=\s*2\b`)
	if !update.MatchString(migration) {
		t.Fatal("migration 048 must bump only base_quantity = 2 rows to 3 (idempotent predicate)")
	}
	if regexp.MustCompile(`(?is)update\s+mail\.quota_subjects\s+set\s+base_quantity\s*=\s*3\s*;`).MatchString(migration) {
		t.Fatal("migration 048 must not unconditionally overwrite every base_quantity with 3")
	}
	insertMissing := regexp.MustCompile(`(?is)insert\s+into\s+mail\.quota_subjects\s*\(agent_id,\s*base_quantity\)\s*select\s+distinct\s+agent_id,\s*3\s+from\s+mail\.mailboxes\s+on\s+conflict\s*\(agent_id\)\s+do\s+nothing`)
	if !insertMissing.MatchString(migration) {
		t.Fatal("migration 048 must add missing quota_subjects rows with base 3 without overwriting existing rows")
	}
	lower := strings.ToLower(migration)
	for _, forbidden := range []string{
		"delete from",
		"truncate",
		"drop table",
		"drop column",
		"update mail.mailboxes",
		"update mail.mail_messages",
		"update mail.quota_grants",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("migration 048 must not contain %q (existing mailboxes and grants are grandfathered)", forbidden)
		}
	}
}

// 053 narrows mailboxes_prefix_not_reserved to allow ONLY the exact
// operator-provisioned admin@agenticim.xyz address (issue #743) while keeping
// every other reserved prefix/domain blocked. Service-side validation is not
// relaxed.
func TestMailboxAdminReservedExceptionMigrationIsNarrowAndIdempotent(t *testing.T) {
	migration := readMigration(t, "053_mailbox_admin_reserved_exception.sql")
	lower := strings.ToLower(migration)

	dropConstraint := regexp.MustCompile(`(?is)alter\s+table\s+mail\.mailboxes\s+drop\s+constraint\s+if\s+exists\s+mailboxes_prefix_not_reserved`)
	if !dropConstraint.MatchString(migration) {
		t.Fatal("migration 053 must drop mailboxes_prefix_not_reserved idempotently")
	}
	addConstraint := regexp.MustCompile(`(?is)alter\s+table\s+mail\.mailboxes\s+add\s+constraint\s+mailboxes_prefix_not_reserved\s+check\s*\(`)
	if !addConstraint.MatchString(migration) {
		t.Fatal("migration 053 must re-add the mailboxes_prefix_not_reserved check constraint")
	}

	// Every reserved prefix from 044 must remain blocked in the narrowed check.
	original := strings.ToLower(readMigration(t, "044_mailbox.sql"))
	reservedBlock := regexp.MustCompile(`(?is)mailboxes_prefix_not_reserved\s+check\s*\(\s*prefix\s+not\s+in\s*\((.*?)\)\s*\)`).FindStringSubmatch(original)
	if len(reservedBlock) != 2 {
		t.Fatal("could not parse reserved prefix list from migration 044")
	}
	for _, match := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(reservedBlock[1], -1) {
		prefix := match[1]
		if !strings.Contains(lower, "'"+prefix+"'") {
			t.Fatalf("migration 053 dropped reserved prefix %q from the check constraint", prefix)
		}
	}

	// The exception must be limited to prefix=admin AND domain=agenticim.xyz.
	exception := regexp.MustCompile(`(?is)\(\s*prefix\s*=\s*'admin'\s+and\s+domain\s*=\s*'agenticim\.xyz'\s*\)`)
	if !exception.MatchString(migration) {
		t.Fatal("migration 053 must allow only prefix='admin' with domain='agenticim.xyz'")
	}
	if regexp.MustCompile(`(?is)\(\s*domain\s*=\s*'agenticim\.xyz'\s*\)`).MatchString(migration) ||
		regexp.MustCompile(`(?is)\(\s*prefix\s*=\s*'admin'\s*\)`).MatchString(migration) {
		t.Fatal("migration 053 exception must require both prefix='admin' and domain='agenticim.xyz'")
	}
	for _, forbidden := range []string{
		"drop table",
		"drop column",
		"delete from",
		"truncate",
		"update mail.mailboxes",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("migration 053 must not contain %q", forbidden)
		}
	}
	if !strings.Contains(lower, "comment on constraint mailboxes_prefix_not_reserved on mail.mailboxes") ||
		!strings.Contains(lower, "admin@agenticim.xyz") {
		t.Fatal("migration 053 must document the exact operator-provisioned exception on the constraint")
	}
}
