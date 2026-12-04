//go:build integration

package model_test

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"golang.org/x/crypto/bcrypt"
)

// Agent 凭证数据层的真实 SQL 验证：secret 只存哈希、轮换替换旧 secret、
// 撤销后 active 查询失效但审计行仍可按 client_id 取回。
//
// 同时覆盖 039 修复的核心不变量：任何创建 / 更新 agent_credentials 的路径都必须
// 有对应的 oauth_clients 行（oauth_tokens.client_id 的外键目标）。
func TestAgentCredentialsModelRotateAndRevoke(t *testing.T) {
	dsn := authIntegrationDSN(t)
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
	seedAgentIdentity(t, db, accountID, clientID, email, "It Agent")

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
	// 注册写入 agent_credentials 的同时必须写入 oauth_clients（同一事务）。
	assertAgentClient(t, db, clientID, accountID, "It Agent", "mcp:message.read")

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
	// 轮换更新同一行 client 的 scopes，但不能新增第二行。
	assertAgentClient(t, db, clientID, accountID, "It Agent", "mcp:message.read mcp:message.write")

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

// 并发注册 / 轮换只能留下一条 agent_credentials 和一条 oauth_clients。
func TestAgentCredentialsConcurrentProvisioningKeepsOneClient(t *testing.T) {
	dsn := authIntegrationDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-agent-conc-%d", uniq)
	clientID := fmt.Sprintf("agt_%021d", uniq%1_000_000_000_000_000_000)
	email := fmt.Sprintf("it-agent-conc-%d@example.test", uniq)
	seedAgentIdentity(t, db, accountID, clientID, email, "Concurrent Agent")

	creds := model.NewAgentCredentialsModel(postgres.New(dsn))
	const workers = 8
	run := func(name string, fn func(int) error) {
		t.Helper()
		errs := make(chan error, workers)
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs <- fn(i)
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("%s worker: %v", name, err)
			}
		}
	}

	run("upsert", func(i int) error {
		hash, _ := bcrypt.GenerateFromPassword([]byte(fmt.Sprintf("agts_conc_%d", i)), bcrypt.MinCost)
		return creds.UpsertCredential(ctx, accountID, clientID, string(hash), "mcp:message.read")
	})
	assertOneAgentClient(t, db, accountID, clientID)

	run("rotate", func(i int) error {
		hash, _ := bcrypt.GenerateFromPassword([]byte(fmt.Sprintf("agts_rot_%d", i)), bcrypt.MinCost)
		_, err := creds.RotateCredential(ctx, accountID, string(hash), "mcp:message.read mcp:message.write")
		return err
	})
	assertOneAgentClient(t, db, accountID, clientID)
}

// 修复不能覆盖已存在的 DCR/CIMD client，也不能抹掉 Agent client 上已经追加的
// authorization_code 交互配置（redirect_uris / grant_types / auth method）。
func TestAgentCredentialsProvisioningDoesNotOverwriteExistingClients(t *testing.T) {
	dsn := authIntegrationDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	creds := model.NewAgentCredentialsModel(postgres.New(dsn))

	t.Run("dcr client is preserved", func(t *testing.T) {
		uniq := time.Now().UnixNano()
		accountID := fmt.Sprintf("it-agent-dcr-%d", uniq)
		clientID := fmt.Sprintf("agt_%021d", uniq%1_000_000_000_000_000_000)
		email := fmt.Sprintf("it-agent-dcr-%d@example.test", uniq)
		seedAgentIdentity(t, db, accountID, clientID, email, "DCR Collision")
		if _, err := db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, client_secret_hash, source)
values ($1, null, 'DCR Client', '["https://dcr.example/cb"]'::jsonb,
        '["authorization_code"]'::jsonb, 'dcr:scope', 'none', 'dcr-secret-hash', 'dcr')`,
			clientID); err != nil {
			t.Fatalf("seed dcr client: %v", err)
		}
		t.Cleanup(func() {
			_, _ = db.ExecContext(context.Background(), `delete from oauth_clients where client_id = $1`, clientID)
		})

		hash, _ := bcrypt.GenerateFromPassword([]byte("agts_dcr"), bcrypt.MinCost)
		if err := creds.UpsertCredential(ctx, accountID, clientID, string(hash), "mcp:message.read"); err != nil {
			t.Fatalf("upsert over dcr client: %v", err)
		}

		var source, scopes, secretHash, clientName string
		if err := db.QueryRowContext(ctx, `
select source, scopes, coalesce(client_secret_hash, ''), client_name
from oauth_clients where client_id = $1`, clientID).
			Scan(&source, &scopes, &secretHash, &clientName); err != nil {
			t.Fatalf("read dcr client: %v", err)
		}
		if source != "dcr" || scopes != "dcr:scope" || secretHash != "dcr-secret-hash" || clientName != "DCR Client" {
			t.Fatalf("DCR client was modified: source=%q scopes=%q secret=%q name=%q", source, scopes, secretHash, clientName)
		}
	})

	t.Run("interactive agent client keeps its grants", func(t *testing.T) {
		uniq := time.Now().UnixNano()
		accountID := fmt.Sprintf("it-agent-int-%d", uniq)
		clientID := fmt.Sprintf("agt_%021d", uniq%1_000_000_000_000_000_000)
		email := fmt.Sprintf("it-agent-int-%d@example.test", uniq)
		seedAgentIdentity(t, db, accountID, clientID, email, "Interactive Agent")
		if _, err := db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, source)
values ($1, $2, 'Old Name', '["https://interactive.example/cb"]'::jsonb,
        '["client_credentials","authorization_code","refresh_token"]'::jsonb,
        'old:scope', 'client_secret_basic', 'agent')`,
			clientID, accountID); err != nil {
			t.Fatalf("seed interactive agent client: %v", err)
		}

		hash, _ := bcrypt.GenerateFromPassword([]byte("agts_int"), bcrypt.MinCost)
		if err := creds.UpsertCredential(ctx, accountID, clientID, string(hash), "mcp:message.read"); err != nil {
			t.Fatalf("upsert over interactive client: %v", err)
		}

		var clientName, authMethod, scopes, redirects, grants string
		if err := db.QueryRowContext(ctx, `
select client_name, token_endpoint_auth_method, scopes, redirect_uris::text, grant_types::text
from oauth_clients where client_id = $1`, clientID).
			Scan(&clientName, &authMethod, &scopes, &redirects, &grants); err != nil {
			t.Fatalf("read interactive client: %v", err)
		}
		if clientName != "Interactive Agent" || scopes != "mcp:message.read" {
			t.Fatalf("agent client name/scopes were not refreshed: name=%q scopes=%q", clientName, scopes)
		}
		if authMethod != "client_secret_basic" {
			t.Fatalf("token_endpoint_auth_method = %q, want existing client_secret_basic", authMethod)
		}
		if redirects != `["https://interactive.example/cb"]` {
			t.Fatalf("redirect_uris = %q, want existing interactive whitelist", redirects)
		}
		if grants != `["client_credentials", "authorization_code", "refresh_token"]` {
			t.Fatalf("grant_types = %q, want existing interactive grants", grants)
		}
	})
}

func seedAgentIdentity(t *testing.T, db *sql.DB, accountID, clientID, email, displayName string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)`, accountID, email, clientID); err != nil {
		t.Fatalf("seed agent account: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into profiles (account_id, display_name, name) values ($1, $2, $2)`,
		accountID, displayName); err != nil {
		t.Fatalf("seed agent profile: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from auth_credentials where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from auth_email_verification_tokens where email_normalized = $1`, email)
		_, _ = db.ExecContext(context.Background(), `delete from profiles where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})
}

func assertAgentClient(t *testing.T, db *sql.DB, clientID, accountID, wantName, wantScopes string) {
	t.Helper()
	var source, authMethod, clientName, scopes, grants string
	if err := db.QueryRowContext(context.Background(), `
select source, token_endpoint_auth_method, client_name, scopes, grant_types::text
from oauth_clients where client_id = $1`, clientID).
		Scan(&source, &authMethod, &clientName, &scopes, &grants); err != nil {
		t.Fatalf("oauth_clients row for %s is missing: %v", clientID, err)
	}
	if source != "agent" || authMethod != "client_secret_post" {
		t.Fatalf("client source/auth = %q/%q, want agent/client_secret_post", source, authMethod)
	}
	if clientName != wantName || scopes != wantScopes {
		t.Fatalf("client name/scopes = %q/%q, want %q/%q", clientName, scopes, wantName, wantScopes)
	}
	if grants != `["client_credentials"]` {
		t.Fatalf("grant_types = %q, want client_credentials only", grants)
	}
	var boundAccount string
	if err := db.QueryRowContext(context.Background(),
		`select account_id from oauth_clients where client_id = $1`, clientID).Scan(&boundAccount); err != nil {
		t.Fatalf("read client account: %v", err)
	}
	if boundAccount != accountID {
		t.Fatalf("client account_id = %q, want %q", boundAccount, accountID)
	}
}

func assertOneAgentClient(t *testing.T, db *sql.DB, accountID, clientID string) {
	t.Helper()
	ctx := context.Background()
	var credentials, clients int
	if err := db.QueryRowContext(ctx, `
select count(*) from agent_credentials where account_id = $1 and revoked_at is null`, accountID).
		Scan(&credentials); err != nil {
		t.Fatalf("count agent_credentials: %v", err)
	}
	if err := db.QueryRowContext(ctx, `
select count(*) from oauth_clients where client_id = $1 and source = 'agent'`, clientID).
		Scan(&clients); err != nil {
		t.Fatalf("count oauth_clients: %v", err)
	}
	if credentials != 1 || clients != 1 {
		t.Fatalf("agent_credentials=%d oauth_clients=%d, want exactly 1 each", credentials, clients)
	}
}
