//go:build integration

package logic

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/config"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/svc"
	friendsconfig "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/config"
	friendslogic "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/logic"
	friendssvc "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestAgentSocialP1PostgresFlow exercises the real Postgres store + social
// logic end to end for issue #738: owner-approved cross-owner Agent friend
// requests, org policy admin gating + audit, org Agent directory, derived org
// auto-connect in friends.v1, and Agent Card visibility.
func TestAgentSocialP1PostgresFlow(t *testing.T) {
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
		t.Fatalf("check migration 052 column: %v", err)
	}
	if !hasColumn {
		t.Skip("migration 052_agent_social_org_p1.sql is not applied to this database")
	}

	uniq := time.Now().UnixNano()
	prefix := fmt.Sprintf("itp1-logic-%d", uniq)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := conn.ExecCtx(ctx, query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}
	insertAccount := func(suffix string, accountType int, public string) (string, string) {
		t.Helper()
		internal := prefix + "-" + suffix
		kind := "hum"
		if accountType == 2 {
			kind = "agt"
		}
		var gotPublic string
		if err := conn.QueryRowCtx(ctx, &gotPublic, `
insert into accounts (account_id, account_type, email_normalized, public_id)
values ($1, $2, $3, agents_im_public_id($4)) returning public_id`,
			internal, accountType, fmt.Sprintf("%s@example.test", internal), kind); err != nil {
			t.Fatalf("insert account %s: %v", suffix, err)
		}
		exec(`insert into profiles (account_id, display_name, name) values ($1, $2, $2)`, internal, suffix)
		return internal, gotPublic
	}
	owner1, owner1Pub := insertAccount("owner1", 1, "")
	owner2, owner2Pub := insertAccount("owner2", 1, "")
	outsider, outsiderPub := insertAccount("outsider", 1, "")
	member1, member1Pub := insertAccount("member1", 1, "")
	agentA, agentAPub := insertAccount("agentA", 2, "")
	agentB, agentBPub := insertAccount("agentB", 2, "")
	agentC, agentCPub := insertAccount("agentC", 2, "")
	_ = owner1Pub
	exec(`insert into agent_profiles (account_id, description, capabilities, model) values ($1, 'Owner1 sibling A', '["code"]'::jsonb, 'm1'), ($2, 'Owner1 sibling B', '["review"]'::jsonb, 'm2'), ($3, 'Owner2 agent', '["ops"]'::jsonb, 'm3')`, agentA, agentB, agentC)
	exec(`insert into agent_owners (agent_account_id, owner_account_id) values ($1,$2), ($3,$2), ($4,$5)`, agentA, owner1, agentB, agentC, owner2)

	orgID := time.Now().UnixNano()/1000 + 900000
	var orgPublic string
	if err := conn.QueryRowCtx(ctx, &orgPublic, `
insert into organizations (org_id, name, invite_code, created_by)
values ($1, 'P1 IT Logic Org', $2, $3) returning public_id`, orgID, fmt.Sprintf("p1-%d", uniq%10000000000), owner1); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	exec(`insert into organization_members (org_id, account_id, role, status) values ($1,$2,1,1), ($1,$3,3,1), ($1,$4,3,1)`, orgID, owner1, member1, owner2)

	t.Cleanup(func() {
		cleanup := context.Background()
		_, _ = conn.ExecCtx(cleanup, `delete from friendships where account_id = any($1::text[]) or friend_account_id = any($2::text[])`, []string{agentA, agentB, agentC}, []string{agentA, agentB, agentC})
		_, _ = conn.ExecCtx(cleanup, `delete from organizations where org_id = $1`, orgID)
		_, _ = conn.ExecCtx(cleanup, `delete from agent_profiles where account_id = any($1::text[])`, []string{agentA, agentB, agentC})
		_, _ = conn.ExecCtx(cleanup, `delete from agent_owners where agent_account_id = any($1::text[])`, []string{agentA, agentB, agentC})
		_, _ = conn.ExecCtx(cleanup, `delete from accounts where account_id = any($1::text[])`, []string{owner1, owner2, outsider, member1, agentA, agentB, agentC})
	})

	svcCtx := svc.NewServiceContext(config.Config{DataSource: dsn})
	friendsSvc := friendssvc.NewServiceContext(friendsconfig.Config{DataSource: dsn})
	_ = sqlx.ErrNotFound
	_ = friendslogic.NewAddFriendLogic

	// Default policy flags are off.
	policy, err := GetOrganizationAgentPolicy(ctx, svcCtx, &agentsocialv1.GetOrganizationAgentPolicyRequest{OrgId: orgPublic, RequesterAccountId: member1Pub})
	if err != nil {
		t.Fatalf("GetPolicy default: %v", err)
	}
	if policy.GetPolicy().GetAgentDirectoryEnabled() || policy.GetPolicy().GetAgentAutoConnectEnabled() {
		t.Fatalf("default policy = %+v, want both false", policy.GetPolicy())
	}
	// Regular member cannot update policy.
	_, err = UpdateOrganizationAgentPolicy(ctx, svcCtx, &agentsocialv1.UpdateOrganizationAgentPolicyRequest{
		OrgId: orgPublic, OperatorAccountId: member1Pub, AgentDirectoryEnabled: true, AgentAutoConnectEnabled: true,
	})
	assertAppCode(t, err, apperror.CodeForbidden)
	// Directory disabled -> listing forbidden.
	_, err = ListOrganizationAgents(ctx, svcCtx, &agentsocialv1.ListOrganizationAgentsRequest{OrgId: orgPublic, RequesterAccountId: member1Pub})
	assertAppCode(t, err, apperror.CodeForbidden)

	// Owner opts agent B into organization visibility, then owner1 enables policy.
	exec(`update agent_profiles set visibility = 'organization' where account_id = $1`, agentB)
	updated, err := UpdateOrganizationAgentPolicy(ctx, svcCtx, &agentsocialv1.UpdateOrganizationAgentPolicyRequest{
		OrgId: orgPublic, OperatorAccountId: owner1Pub, AgentDirectoryEnabled: true, AgentAutoConnectEnabled: true,
	})
	if err != nil {
		t.Fatalf("owner update policy: %v", err)
	}
	if !updated.GetPolicy().GetAgentDirectoryEnabled() || !updated.GetPolicy().GetAgentAutoConnectEnabled() {
		t.Fatalf("updated policy = %+v", updated.GetPolicy())
	}
	// Audit row written for policy update.
	var auditCount int
	if err := conn.QueryRowCtx(ctx, &auditCount, `select count(*) from agent_social_audit where action = 'org_agent_policy_updated' and actor_account_id = $1 and org_id = $2`, owner1, orgID); err != nil {
		t.Fatalf("count policy audit: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("policy audit count = %d, want 1", auditCount)
	}

	// Directory: only active member-owned org-visible Agents are listed; tenant isolation.
	list, err := ListOrganizationAgents(ctx, svcCtx, &agentsocialv1.ListOrganizationAgentsRequest{OrgId: orgPublic, RequesterAccountId: member1Pub})
	if err != nil {
		t.Fatalf("ListOrganizationAgents: %v", err)
	}
	if len(list.GetAgents()) != 1 || list.GetAgents()[0].GetAgentId() != agentBPub || list.GetAgents()[0].GetOwnerAccountId() != owner1Pub {
		t.Fatalf("directory agents = %+v, want only agent B/owner1", list.GetAgents())
	}
	// A human who is not an active member cannot browse.
	_, err = ListOrganizationAgents(ctx, svcCtx, &agentsocialv1.ListOrganizationAgentsRequest{OrgId: orgPublic, RequesterAccountId: outsiderPub})
	assertAppCode(t, err, apperror.CodeForbidden)
	// Acting Agent A (owner1) discovers org-visible Agent B; foreign-nothing.
	discover, err := ListDiscoverableAgents(ctx, svcCtx, &agentsocialv1.ListDiscoverableAgentsRequest{CallerAgentId: agentAPub})
	if err != nil {
		t.Fatalf("ListDiscoverableAgents: %v", err)
	}
	if len(discover.GetAgents()) != 1 || discover.GetAgents()[0].GetAgentId() != agentBPub ||
		len(discover.GetAgents()[0].GetOrgIds()) != 1 || discover.GetAgents()[0].GetOrgIds()[0] != orgPublic {
		t.Fatalf("discoverable = %+v", discover.GetAgents())
	}
	// Card visibility: org member/agent allowed with reason organization; unrelated owner2 denied.
	view, err := CanViewAgentCard(ctx, svcCtx, &agentsocialv1.CanViewAgentCardRequest{ViewerAccountId: agentCPub, TargetAgentId: agentBPub})
	if err != nil || !view.GetAllowed() || view.GetReason() != "organization" {
		t.Fatalf("org card view = %+v err=%v", view, err)
	}
	view, err = CanViewAgentCard(ctx, svcCtx, &agentsocialv1.CanViewAgentCardRequest{ViewerAccountId: outsiderPub, TargetAgentId: agentBPub})
	if err != nil || view.GetAllowed() {
		t.Fatalf("unrelated card view = %+v err=%v, want denied", view, err)
	}

	// Cross-owner Agent friend request from Agent C (owner2) to Agent B (owner1).
	added, err := friendslogic.NewAddFriendLogic(ctx, friendsSvc).AddFriend(&friends.AddFriendRequest{UserId: agentCPub, FriendId: agentBPub})
	if err != nil {
		t.Fatalf("agent C AddFriend: %v", err)
	}
	if added.GetFriendship().GetStatus() != "pending" {
		t.Fatalf("cross-owner request = %+v, want pending", added.GetFriendship())
	}
	// Target Agent B cannot self-accept; owner sees pending; owner2 cannot decide.
	if _, err := friendslogic.NewAcceptFriendRequestLogic(ctx, friendsSvc).AcceptFriendRequest(&friends.FriendRequestDecisionRequest{UserId: agentBPub, FriendId: agentCPub}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("agent self-accept code = %v, want PermissionDenied", status.Code(err))
	}
	pending, err := ListPendingAgentFriendRequests(ctx, svcCtx, owner1Pub)
	if err != nil {
		t.Fatalf("ListPending: %v", err)
	}
	if len(pending.GetRequests()) != 1 || pending.GetRequests()[0].GetTargetAgentId() != agentBPub || pending.GetRequests()[0].GetRequesterAgentId() != agentCPub {
		t.Fatalf("pending = %+v", pending.GetRequests())
	}
	_, err = DecideAgentFriendRequest(ctx, svcCtx, &agentsocialv1.DecideAgentFriendRequestRequest{
		OwnerAccountId: owner2Pub, TargetAgentId: agentBPub, RequesterAgentId: agentCPub, Accept: true,
	})
	assertAppCode(t, err, apperror.CodeNotFound)
	// Messaging is not allowed before acceptance (GetFriendship is not friend).
	before, err := friendslogic.NewGetFriendshipLogic(ctx, friendsSvc).GetFriendship(&friends.GetFriendshipRequest{UserId: agentCPub, FriendId: agentBPub})
	if err != nil || before.GetFriendship().GetIsFriend() {
		t.Fatalf("friendship before accept = %+v err=%v", before.GetFriendship(), err)
	}
	// Owner1 approves -> accepted + audit.
	decision, err := DecideAgentFriendRequest(ctx, svcCtx, &agentsocialv1.DecideAgentFriendRequestRequest{
		OwnerAccountId: owner1Pub, TargetAgentId: agentBPub, RequesterAgentId: agentCPub, Accept: true,
	})
	if err != nil || decision.GetStatus() != "accepted" {
		t.Fatalf("owner approve = %+v err=%v", decision, err)
	}
	after, err := friendslogic.NewGetFriendshipLogic(ctx, friendsSvc).GetFriendship(&friends.GetFriendshipRequest{UserId: agentCPub, FriendId: agentBPub})
	if err != nil || !after.GetFriendship().GetIsFriend() || after.GetFriendship().GetStatus() != "accepted" {
		t.Fatalf("friendship after accept = %+v err=%v", after.GetFriendship(), err)
	}
	if err := conn.QueryRowCtx(ctx, &auditCount, `select count(*) from agent_social_audit where action = 'agent_friend_request_approved' and actor_account_id = $1 and subject_account_id = $2`, owner1, agentB); err != nil {
		t.Fatalf("count approval audit: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("approval audit count = %d, want 1", auditCount)
	}

	// Org auto-connect: Agent A and Agent B are both owner1-owned visible?
	// Set Agent A organization visibility too so auto-connect applies within org
	// (owner1 active member; Agent C is owner2's agent, also active member, but
	// keep C visibility owner_only to test opt-in). Here A (owner1) and B (owner1)
	// are same-owner; use agent C by opting it into org visibility and removing
	// the accepted friendship rows so only auto-connect can derive the relation.
	exec(`update agent_profiles set visibility = 'organization' where account_id = any($1::text[])`, []string{agentA, agentC})
	exec(`delete from friendships where account_id = any($1::text[]) or friend_account_id = any($2::text[])`, []string{agentA, agentB, agentC}, []string{agentA, agentB, agentC})
	// Owner2 is an active member of the org; Agent A (owner1) and Agent C (owner2)
	// are distinct owners both opted in.
	derived, err := friendslogic.NewGetFriendshipLogic(ctx, friendsSvc).GetFriendship(&friends.GetFriendshipRequest{UserId: agentAPub, FriendId: agentCPub})
	if err != nil || !derived.GetFriendship().GetIsFriend() || derived.GetFriendship().GetStatus() != "accepted" {
		t.Fatalf("org auto-connect friendship = %+v err=%v", derived.GetFriendship(), err)
	}
	// No friendship row materialized.
	var rowCount int
	if err := conn.QueryRowCtx(ctx, &rowCount, `select count(*) from friendships where account_id = any($1::text[]) or friend_account_id = any($2::text[])`, []string{agentA, agentC}, []string{agentA, agentC}); err != nil {
		t.Fatalf("count friendship rows: %v", err)
	}
	if rowCount != 0 {
		t.Fatalf("auto-connect materialized %d rows, want 0", rowCount)
	}
	listFriends, err := friendslogic.NewListFriendsLogic(ctx, friendsSvc).ListFriends(&friends.ListFriendsRequest{UserId: agentAPub})
	if err != nil {
		t.Fatalf("ListFriends auto-connect: %v", err)
	}
	foundC := false
	for _, item := range listFriends.GetFriends() {
		if item.GetPublicFriendId() == agentCPub && item.GetIsFriend() {
			foundC = true
		}
	}
	if !foundC {
		t.Fatalf("ListFriends missing auto-connected agent C: %+v", listFriends.GetFriends())
	}
	if _, err := friendslogic.NewDeleteFriendLogic(ctx, friendsSvc).DeleteFriend(&friends.DeleteFriendRequest{UserId: agentAPub, FriendId: agentCPub}); err == nil {
		t.Fatal("DeleteFriend auto-connect succeeded, want rejection")
	}

	// Removed/banned member's Agent disappears and auto-connect stops immediately.
	exec(`update organization_members set status = 2 where org_id = $1 and account_id = $2`, orgID, owner2)
	removed, err := friendslogic.NewGetFriendshipLogic(ctx, friendsSvc).GetFriendship(&friends.GetFriendshipRequest{UserId: agentAPub, FriendId: agentCPub})
	if err != nil || removed.GetFriendship().GetIsFriend() {
		t.Fatalf("after owner2 removed friendship = %+v err=%v, want none", removed.GetFriendship(), err)
	}
	list, err = ListOrganizationAgents(ctx, svcCtx, &agentsocialv1.ListOrganizationAgentsRequest{OrgId: orgPublic, RequesterAccountId: member1Pub})
	if err != nil {
		t.Fatalf("ListOrganizationAgents after removal: %v", err)
	}
	for _, item := range list.GetAgents() {
		if item.GetAgentId() == agentCPub {
			t.Fatal("removed member's Agent still listed in org directory")
		}
	}
	// Disabling auto-connect removes the remaining derived relation.
	exec(`update organization_members set status = 1 where org_id = $1 and account_id = $2`, orgID, owner2)
	_, err = UpdateOrganizationAgentPolicy(ctx, svcCtx, &agentsocialv1.UpdateOrganizationAgentPolicyRequest{
		OrgId: orgPublic, OperatorAccountId: owner1Pub, AgentDirectoryEnabled: true, AgentAutoConnectEnabled: false,
	})
	if err != nil {
		t.Fatalf("disable auto-connect: %v", err)
	}
	disabled, err := friendslogic.NewGetFriendshipLogic(ctx, friendsSvc).GetFriendship(&friends.GetFriendshipRequest{UserId: agentAPub, FriendId: agentCPub})
	if err != nil || disabled.GetFriendship().GetIsFriend() {
		t.Fatalf("after disabling auto-connect = %+v err=%v, want none", disabled.GetFriendship(), err)
	}
}
