//go:build integration

package model_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// agent_profiles 的真实 SQL 验证：jsonb 列可写可读，Upsert 幂等。
func TestAgentProfilesModelUpsertAndRead(t *testing.T) {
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
	accountID := fmt.Sprintf("it-agent-profile-%d", uniq)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at)
values ($1, 2, $2, now())`, accountID, fmt.Sprintf("it-agent-profile-%d@example.test", uniq)); err != nil {
		t.Fatalf("seed agent account: %v", err)
	}

	profiles := model.NewAgentProfilesModel(postgres.New(dsn))
	in := model.AgentProfileInsert{
		AccountID:    accountID,
		Description:  "research agent",
		Capabilities: []string{"chat", "tools"},
		Model:        "test-model",
		Metadata:     map[string]string{"team": "research"},
	}
	if err := profiles.UpsertAgentProfile(ctx, in); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, err := profiles.FindAgentProfileByAccountID(ctx, accountID)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got.Description != in.Description || got.Model != in.Model {
		t.Fatalf("profile = %+v", got)
	}
	if !reflect.DeepEqual(got.Capabilities, in.Capabilities) || !reflect.DeepEqual(got.Metadata, in.Metadata) {
		t.Fatalf("jsonb round trip failed: %+v", got)
	}

	in.Description = "updated"
	if err := profiles.UpsertAgentProfile(ctx, in); err != nil {
		t.Fatalf("upsert update: %v", err)
	}
	got, err = profiles.FindAgentProfileByAccountID(ctx, accountID)
	if err != nil || got.Description != "updated" {
		t.Fatalf("upsert update did not apply: %+v, %v", got, err)
	}
}
