//go:build integration

package model

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// TestUpdateAgentCardModelPostgres verifies the partial Agent Card update SQL
// (profiles + agent_profiles upsert) against real PostgreSQL.
func TestUpdateAgentCardModelPostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for integration tests")
	}
	conn := postgres.New(dsn)
	ctx := context.Background()
	var hasColumn bool
	if err := conn.QueryRowCtx(ctx, &hasColumn, `
select exists(select 1 from information_schema.columns
              where table_schema='public' and table_name='agent_profiles' and column_name='visibility')`); err != nil {
		t.Fatalf("check visibility column: %v", err)
	}
	if !hasColumn {
		t.Skip("migration 052_agent_social_org_p1.sql is not applied to this database")
	}
	uniq := time.Now().UnixNano()
	owner := fmt.Sprintf("itp1-card-owner-%d", uniq)
	agent := fmt.Sprintf("itp1-card-agent-%d", uniq)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := conn.ExecCtx(ctx, query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}
	exec(`insert into accounts (account_id, account_type, email_normalized, public_id)
values ($1, 1, '', agents_im_public_id('hum')), ($2, 2, '', agents_im_public_id('agt'))`, owner, agent)
	exec(`insert into profiles (account_id, display_name, name) values ($1, 'Owner', 'Owner'), ($2, 'Old Name', 'Old Name')`, owner, agent)
	exec(`insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2)`, agent, owner)
	exec(`insert into agent_profiles (account_id, description, capabilities, model) values ($1, 'Old intro', '["old"]'::jsonb, 'old-model')`, agent)
	t.Cleanup(func() {
		cleanup := context.Background()
		_, _ = conn.ExecCtx(cleanup, `delete from agent_profiles where account_id = $1`, agent)
		_, _ = conn.ExecCtx(cleanup, `delete from agent_owners where agent_account_id = $1`, agent)
		_, _ = conn.ExecCtx(cleanup, `delete from profiles where account_id = any($1::text[])`, []string{owner, agent})
		_, _ = conn.ExecCtx(cleanup, `delete from accounts where account_id = any($1::text[])`, []string{owner, agent})
	})

	m := NewAgentOwnersModel(conn)
	displayName := "New Name"
	description := "New intro"
	capabilities := []string{"code", "review"}
	modelID := "deepseek-x"
	visibility := "organization"
	avatarID := int64(12345)
	avatarURL := "/media/avatars/12345"
	if err := m.UpdateAgentCard(ctx, agent, owner, AgentCardPatch{
		DisplayName:   &displayName,
		Description:   &description,
		Capabilities:  &capabilities,
		Model:         &modelID,
		Visibility:    &visibility,
		AvatarMediaID: &avatarID,
		AvatarURL:     &avatarURL,
	}); err != nil {
		t.Fatalf("UpdateAgentCard full: %v", err)
	}
	profile, err := m.FindAgentProfile(ctx, agent)
	if err != nil {
		t.Fatalf("FindAgentProfile: %v", err)
	}
	if profile.DisplayName != "New Name" || profile.Name != "New Name" || profile.Description != "New intro" ||
		profile.Model != "deepseek-x" || profile.Visibility != "organization" || profile.AvatarMediaID != "12345" ||
		profile.AvatarURL != "/media/avatars/12345" || len(profile.Capabilities) != 2 || profile.Capabilities[1] != "review" {
		t.Fatalf("profile after full update = %+v", profile)
	}

	// Partial update keeps unset fields.
	description = "Patched intro"
	if err := m.UpdateAgentCard(ctx, agent, owner, AgentCardPatch{Description: &description}); err != nil {
		t.Fatalf("UpdateAgentCard partial: %v", err)
	}
	profile, err = m.FindAgentProfile(ctx, agent)
	if err != nil {
		t.Fatalf("FindAgentProfile after partial: %v", err)
	}
	if profile.Description != "Patched intro" || profile.Model != "deepseek-x" || profile.Visibility != "organization" ||
		len(profile.Capabilities) != 2 || profile.DisplayName != "New Name" {
		t.Fatalf("profile after partial update = %+v", profile)
	}

	// Clearing description/capabilities/avatar works, and non-owner rejected.
	empty := ""
	emptyCaps := []string{}
	zero := int64(0)
	if err := m.UpdateAgentCard(ctx, agent, owner, AgentCardPatch{
		Description: &empty, Capabilities: &emptyCaps, AvatarMediaID: &zero, AvatarURL: &empty,
	}); err != nil {
		t.Fatalf("UpdateAgentCard clear: %v", err)
	}
	profile, err = m.FindAgentProfile(ctx, agent)
	if err != nil {
		t.Fatalf("FindAgentProfile after clear: %v", err)
	}
	if profile.Description != "" || len(profile.Capabilities) != 0 || profile.AvatarMediaID != "" || profile.Model != "deepseek-x" {
		t.Fatalf("profile after clear = %+v", profile)
	}
	if err := m.UpdateAgentCard(ctx, agent, "other-owner", AgentCardPatch{Model: &modelID}); err != ErrNotFound {
		t.Fatalf("non-owner UpdateAgentCard error = %v, want ErrNotFound", err)
	}
}
