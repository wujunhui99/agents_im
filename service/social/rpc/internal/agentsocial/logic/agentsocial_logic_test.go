package logic

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	agentsocialmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/svc"
	friendmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	orgmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type fakeDirectory struct {
	accounts       map[string]*publicidpg.AccountRecord
	publicIDs      map[string]string
	orgPublicIDs   map[string]string
	owned          map[string][]string
	requires       map[string]bool
	orgAgents      []publicidpg.OrgAgentRecord
	orgAgentsTotal int64
	discoverable   []publicidpg.OrgAgentRecord
	canView        bool
	canViewReason  string
}

func (f *fakeDirectory) AccountRecord(_ context.Context, ref string) (*publicidpg.AccountRecord, error) {
	if record, ok := f.accounts[ref]; ok {
		return record, nil
	}
	return nil, publicidpg.ErrNotFound
}
func (f *fakeDirectory) AccountPublicIDs(_ context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		if v, ok := f.publicIDs[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}
func (f *fakeDirectory) OrganizationPublicIDs(_ context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		if v, ok := f.orgPublicIDs[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}
func (f *fakeDirectory) OwnedAgentIDs(_ context.Context, ownerRef string) ([]string, error) {
	return f.owned[ownerRef], nil
}
func (f *fakeDirectory) RequiresOwnerApproval(_ context.Context, requesterRef, targetRef string) (bool, error) {
	return f.requires[requesterRef+"|"+targetRef], nil
}
func (f *fakeDirectory) ListOrganizationAgents(_ context.Context, _ string, _, _ int64) ([]publicidpg.OrgAgentRecord, int64, error) {
	return f.orgAgents, f.orgAgentsTotal, nil
}
func (f *fakeDirectory) DiscoverOrgAgents(_ context.Context, _ string) ([]publicidpg.OrgAgentRecord, error) {
	return f.discoverable, nil
}
func (f *fakeDirectory) CanViewAgentCard(_ context.Context, _, _ string) (bool, string, error) {
	return f.canView, f.canViewReason, nil
}

type fakeFriendships struct {
	friendmodel.FriendshipsModel
	rows map[string]*friendmodel.Friendships
}

func (f *fakeFriendships) WithSession(sqlx.Session) friendmodel.FriendshipsModel { return f }
func (f *fakeFriendships) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return fn(ctx, nil)
}
func (f *fakeFriendships) FindPairForUpdate(_ context.Context, accountID, friendID string) (*friendmodel.Friendships, error) {
	row, ok := f.rows[accountID+"|"+friendID]
	if !ok {
		return nil, friendmodel.ErrNotFound
	}
	copied := *row
	return &copied, nil
}
func (f *fakeFriendships) UpsertStatus(_ context.Context, accountID, friendID string, statusVal int64) (*friendmodel.Friendships, error) {
	row := &friendmodel.Friendships{AccountId: accountID, FriendAccountId: friendID, Status: statusVal}
	f.rows[accountID+"|"+friendID] = row
	copied := *row
	return &copied, nil
}
func (f *fakeFriendships) ListByFriendStatus(_ context.Context, friendID string, statusVal int64) ([]*friendmodel.Friendships, error) {
	var out []*friendmodel.Friendships
	for _, row := range f.rows {
		if row.FriendAccountId == friendID && row.Status == statusVal {
			copied := *row
			out = append(out, &copied)
		}
	}
	return out, nil
}

type fakeOrgs struct {
	orgmodel.OrganizationsModel
	orgs map[int64]*orgmodel.Organization
}

func (f *fakeOrgs) WithSession(sqlx.Session) orgmodel.OrganizationsModel { return f }
func (f *fakeOrgs) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return fn(ctx, nil)
}
func (f *fakeOrgs) FindByPublicID(_ context.Context, publicID string) (*orgmodel.Organization, error) {
	for _, org := range f.orgs {
		if org.PublicId == publicID {
			copied := *org
			return &copied, nil
		}
	}
	return nil, orgmodel.ErrNotFound
}
func (f *fakeOrgs) FindByID(_ context.Context, id int64) (*orgmodel.Organization, error) {
	org, ok := f.orgs[id]
	if !ok {
		return nil, orgmodel.ErrNotFound
	}
	copied := *org
	return &copied, nil
}
func (f *fakeOrgs) LockActiveByID(_ context.Context, id int64) (*orgmodel.Organization, error) {
	org, ok := f.orgs[id]
	if !ok || org.Status != orgmodel.OrgStatusActive {
		return nil, orgmodel.ErrNotFound
	}
	copied := *org
	return &copied, nil
}
func (f *fakeOrgs) UpdateAgentPolicy(_ context.Context, id int64, directory, autoConnect bool) (*orgmodel.Organization, error) {
	org, ok := f.orgs[id]
	if !ok {
		return nil, orgmodel.ErrNotFound
	}
	org.AgentDirectoryEnabled = directory
	org.AgentAutoConnectEnabled = autoConnect
	copied := *org
	return &copied, nil
}

type fakeMembers struct {
	orgmodel.OrganizationMembersModel
	members map[string]*orgmodel.OrganizationMember
}

func (f *fakeMembers) WithSession(sqlx.Session) orgmodel.OrganizationMembersModel { return f }
func (f *fakeMembers) FindOne(_ context.Context, orgID int64, accountID string) (*orgmodel.OrganizationMember, error) {
	row, ok := f.members[orgKey(orgID, accountID)]
	if !ok {
		return nil, orgmodel.ErrNotFound
	}
	copied := *row
	return &copied, nil
}

func orgKey(orgID int64, accountID string) string {
	return accountID + "@" + string(rune('0'+orgID))
}

type fakeAudit struct {
	agentsocialmodel.AuditModel
	records []agentsocialmodel.AuditRecord
}

func (f *fakeAudit) WithSession(sqlx.Session) agentsocialmodel.AuditModel { return f }
func (f *fakeAudit) InsertAudit(_ context.Context, record agentsocialmodel.AuditRecord) error {
	f.records = append(f.records, record)
	return nil
}

func newAgentSocialTestContext() (*svc.ServiceContext, *fakeDirectory, *fakeFriendships, *fakeOrgs, *fakeMembers, *fakeAudit) {
	dir := &fakeDirectory{
		accounts: map[string]*publicidpg.AccountRecord{
			"hum_owner1": {AccountID: "owner1", PublicID: "hum_owner1", AccountType: 1},
			"hum_owner2": {AccountID: "owner2", PublicID: "hum_owner2", AccountType: 1},
			"hum_member": {AccountID: "member1", PublicID: "hum_member", AccountType: 1},
			"agt_A":      {AccountID: "agentA", PublicID: "agt_A", AccountType: 2, OwnerAccountID: "owner1", OwnerPublicID: "hum_owner1"},
			"agt_B":      {AccountID: "agentB", PublicID: "agt_B", AccountType: 2, OwnerAccountID: "owner1", OwnerPublicID: "hum_owner1"},
			"agt_C":      {AccountID: "agentC", PublicID: "agt_C", AccountType: 2, OwnerAccountID: "owner2", OwnerPublicID: "hum_owner2"},
		},
		publicIDs: map[string]string{
			"agentA": "agt_A", "agentB": "agt_B", "agentC": "agt_C",
			"owner1": "hum_owner1", "owner2": "hum_owner2", "member1": "hum_member",
		},
		orgPublicIDs: map[string]string{"1": "org_1"},
		owned:        map[string][]string{"owner1": {"agentA", "agentB"}, "owner2": {"agentC"}},
		requires: map[string]bool{
			"agentC|agentB": true,
			"agentB|agentC": true,
		},
		orgAgents:      []publicidpg.OrgAgentRecord{{AgentAccountID: "agentB", OwnerAccountID: "owner1"}},
		orgAgentsTotal: 1,
		discoverable:   []publicidpg.OrgAgentRecord{{AgentAccountID: "agentB", OwnerAccountID: "owner1", OrgIDs: []string{"1"}}},
		canView:        true,
		canViewReason:  "organization",
	}
	now := friendmodel.Friendships{AccountId: "agentC", FriendAccountId: "agentB", Status: friendmodel.FriendshipStatusPending}
	friends := &fakeFriendships{rows: map[string]*friendmodel.Friendships{"agentC|agentB": &now}}
	orgs := &fakeOrgs{orgs: map[int64]*orgmodel.Organization{
		1: {OrgId: 1, PublicId: "org_1", Name: "Org", Status: orgmodel.OrgStatusActive},
	}}
	members := &fakeMembers{members: map[string]*orgmodel.OrganizationMember{
		orgKey(1, "owner1"):  {OrgId: 1, AccountId: "owner1", Role: orgmodel.OrgRoleOwner, Status: orgmodel.OrgMemberStatusActive},
		orgKey(1, "member1"): {OrgId: 1, AccountId: "member1", Role: orgmodel.OrgRoleMember, Status: orgmodel.OrgMemberStatusActive},
	}}
	audit := &fakeAudit{}
	return &svc.ServiceContext{
		FriendshipModel:          friends,
		OrganizationsModel:       orgs,
		OrganizationMembersModel: members,
		AuditModel:               audit,
		Directory:                dir,
	}, dir, friends, orgs, members, audit
}

func assertAppCode(t *testing.T, err error, code apperror.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", code)
	}
	appErr := apperror.From(err)
	if appErr == nil || appErr.Code != code {
		t.Fatalf("error = %v (%+v), want code %s", err, appErr, code)
	}
}

func TestOwnerApprovalFlowForCrossOwnerAgentRequest(t *testing.T) {
	ctx := context.Background()
	svcCtx, _, friends, _, _, audit := newAgentSocialTestContext()

	pending, err := ListPendingAgentFriendRequests(ctx, svcCtx, "hum_owner1")
	if err != nil {
		t.Fatalf("ListPending: %v", err)
	}
	if len(pending.GetRequests()) != 1 || pending.GetRequests()[0].GetTargetAgentId() != "agt_B" || pending.GetRequests()[0].GetRequesterAgentId() != "agt_C" {
		t.Fatalf("pending = %+v", pending.GetRequests())
	}

	// A different human owner cannot decide.
	_, err = DecideAgentFriendRequest(ctx, svcCtx, &agentsocialv1.DecideAgentFriendRequestRequest{
		OwnerAccountId: "hum_owner2", TargetAgentId: "agt_B", RequesterAgentId: "agt_C", Accept: true,
	})
	assertAppCode(t, err, apperror.CodeNotFound)
	if len(audit.records) != 0 {
		t.Fatal("unauthorized decision wrote audit")
	}

	// Non-owner member cannot decide either.
	_, err = DecideAgentFriendRequest(ctx, svcCtx, &agentsocialv1.DecideAgentFriendRequestRequest{
		OwnerAccountId: "hum_member", TargetAgentId: "agt_B", RequesterAgentId: "agt_C", Accept: true,
	})
	assertAppCode(t, err, apperror.CodeNotFound)

	// Target owner approves: both rows accepted and an audit row is recorded.
	decision, err := DecideAgentFriendRequest(ctx, svcCtx, &agentsocialv1.DecideAgentFriendRequestRequest{
		OwnerAccountId: "hum_owner1", TargetAgentId: "agt_B", RequesterAgentId: "agt_C", Accept: true,
	})
	if err != nil {
		t.Fatalf("Decide accept: %v", err)
	}
	if decision.GetStatus() != "accepted" {
		t.Fatalf("decision = %+v", decision)
	}
	if friends.rows["agentC|agentB"].Status != friendmodel.FriendshipStatusAccepted || friends.rows["agentB|agentC"].Status != friendmodel.FriendshipStatusAccepted {
		t.Fatalf("rows after accept = %+v %+v", friends.rows["agentC|agentB"], friends.rows["agentB|agentC"])
	}
	if len(audit.records) != 1 || audit.records[0].Action != "agent_friend_request_approved" || audit.records[0].ActorAccountID != "owner1" {
		t.Fatalf("audit = %+v", audit.records)
	}

	// Repeating the decision is NOT_FOUND (no pending row).
	_, err = DecideAgentFriendRequest(ctx, svcCtx, &agentsocialv1.DecideAgentFriendRequestRequest{
		OwnerAccountId: "hum_owner1", TargetAgentId: "agt_B", RequesterAgentId: "agt_C", Accept: true,
	})
	assertAppCode(t, err, apperror.CodeNotFound)

	// Reject path.
	friends.rows["agentC|agentB"].Status = friendmodel.FriendshipStatusPending
	rejected, err := DecideAgentFriendRequest(ctx, svcCtx, &agentsocialv1.DecideAgentFriendRequestRequest{
		OwnerAccountId: "hum_owner1", TargetAgentId: "agt_B", RequesterAgentId: "agt_C", Accept: false,
	})
	if err != nil || rejected.GetStatus() != "rejected" {
		t.Fatalf("reject = %+v err=%v", rejected, err)
	}
	if friends.rows["agentC|agentB"].Status != friendmodel.FriendshipStatusRejected || friends.rows["agentB|agentC"].Status != friendmodel.FriendshipStatusRejected {
		t.Fatal("reject did not update both rows")
	}
	if len(audit.records) != 2 || audit.records[1].Action != "agent_friend_request_rejected" {
		t.Fatalf("audit after reject = %+v", audit.records)
	}
}

func TestOrganizationPolicyAdminOnlyAndAudit(t *testing.T) {
	ctx := context.Background()
	svcCtx, _, _, orgs, _, audit := newAgentSocialTestContext()

	// Defaults off.
	policy, err := GetOrganizationAgentPolicy(ctx, svcCtx, &agentsocialv1.GetOrganizationAgentPolicyRequest{OrgId: "org_1", RequesterAccountId: "hum_member"})
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if policy.GetPolicy().GetAgentDirectoryEnabled() || policy.GetPolicy().GetAgentAutoConnectEnabled() {
		t.Fatalf("default policy not off: %+v", policy.GetPolicy())
	}

	// Regular member cannot update.
	_, err = UpdateOrganizationAgentPolicy(ctx, svcCtx, &agentsocialv1.UpdateOrganizationAgentPolicyRequest{
		OrgId: "org_1", OperatorAccountId: "hum_member", AgentDirectoryEnabled: true, AgentAutoConnectEnabled: true,
	})
	assertAppCode(t, err, apperror.CodeForbidden)
	if len(audit.records) != 0 {
		t.Fatal("forbidden policy update wrote audit")
	}

	// Non-member cannot read or update.
	_, err = GetOrganizationAgentPolicy(ctx, svcCtx, &agentsocialv1.GetOrganizationAgentPolicyRequest{OrgId: "org_1", RequesterAccountId: "hum_owner2"})
	assertAppCode(t, err, apperror.CodeForbidden)

	// Owner enables both policies + audit.
	updated, err := UpdateOrganizationAgentPolicy(ctx, svcCtx, &agentsocialv1.UpdateOrganizationAgentPolicyRequest{
		OrgId: "org_1", OperatorAccountId: "hum_owner1", AgentDirectoryEnabled: true, AgentAutoConnectEnabled: true,
	})
	if err != nil {
		t.Fatalf("UpdatePolicy: %v", err)
	}
	if !updated.GetPolicy().GetAgentDirectoryEnabled() || !updated.GetPolicy().GetAgentAutoConnectEnabled() {
		t.Fatalf("updated policy = %+v", updated.GetPolicy())
	}
	if !orgs.orgs[1].AgentDirectoryEnabled || !orgs.orgs[1].AgentAutoConnectEnabled {
		t.Fatalf("stored org = %+v", orgs.orgs[1])
	}
	if len(audit.records) != 1 || audit.records[0].Action != "org_agent_policy_updated" || audit.records[0].OrgID == nil || *audit.records[0].OrgID != 1 {
		t.Fatalf("audit = %+v", audit.records)
	}
}

func TestOrganizationDirectoryMembershipDirectoryGateAndTenant(t *testing.T) {
	ctx := context.Background()
	svcCtx, _, _, orgs, _, _ := newAgentSocialTestContext()

	// Directory disabled -> forbidden even for active member.
	_, err := ListOrganizationAgents(ctx, svcCtx, &agentsocialv1.ListOrganizationAgentsRequest{OrgId: "org_1", RequesterAccountId: "hum_member"})
	assertAppCode(t, err, apperror.CodeForbidden)

	orgs.orgs[1].AgentDirectoryEnabled = true
	resp, err := ListOrganizationAgents(ctx, svcCtx, &agentsocialv1.ListOrganizationAgentsRequest{OrgId: "org_1", RequesterAccountId: "hum_member"})
	if err != nil {
		t.Fatalf("ListOrganizationAgents: %v", err)
	}
	if len(resp.GetAgents()) != 1 || resp.GetAgents()[0].GetAgentId() != "agt_B" || resp.GetAgents()[0].GetOwnerAccountId() != "hum_owner1" {
		t.Fatalf("agents = %+v", resp.GetAgents())
	}

	// Non-member (other tenant) cannot browse the org directory.
	_, err = ListOrganizationAgents(ctx, svcCtx, &agentsocialv1.ListOrganizationAgentsRequest{OrgId: "org_1", RequesterAccountId: "hum_owner2"})
	assertAppCode(t, err, apperror.CodeForbidden)

	// Acting Agent discovery returns its orgs' visible Agents only.
	discover, err := ListDiscoverableAgents(ctx, svcCtx, &agentsocialv1.ListDiscoverableAgentsRequest{CallerAgentId: "agt_A"})
	if err != nil {
		t.Fatalf("ListDiscoverableAgents: %v", err)
	}
	if len(discover.GetAgents()) != 1 || discover.GetAgents()[0].GetAgentId() != "agt_B" ||
		len(discover.GetAgents()[0].GetOrgIds()) != 1 || discover.GetAgents()[0].GetOrgIds()[0] != "org_1" {
		t.Fatalf("discover = %+v", discover.GetAgents())
	}
	_, err = ListDiscoverableAgents(ctx, svcCtx, &agentsocialv1.ListDiscoverableAgentsRequest{CallerAgentId: "hum_member"})
	assertAppCode(t, err, apperror.CodeInvalidArgument)
}

func TestCanViewAgentCardDelegatesVisibilityDecision(t *testing.T) {
	ctx := context.Background()
	svcCtx, dir, _, _, _, _ := newAgentSocialTestContext()
	resp, err := CanViewAgentCard(ctx, svcCtx, &agentsocialv1.CanViewAgentCardRequest{ViewerAccountId: "agt_A", TargetAgentId: "agt_B"})
	if err != nil || !resp.GetAllowed() || resp.GetReason() != "organization" {
		t.Fatalf("allowed = %+v err=%v", resp, err)
	}
	dir.canView = false
	dir.canViewReason = "not_visible"
	resp, err = CanViewAgentCard(ctx, svcCtx, &agentsocialv1.CanViewAgentCardRequest{ViewerAccountId: "agt_C", TargetAgentId: "agt_B"})
	if err != nil || resp.GetAllowed() || resp.GetReason() != "not_visible" {
		t.Fatalf("denied = %+v err=%v", resp, err)
	}
}
