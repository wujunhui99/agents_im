package logic

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/config"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ---------------------------------------------------------------------------
// fake data layer：与生产模型同样的事务语义——Transact 持有 db 锁，LockActiveByID
// 在锁内读取组织行。这样 logic 的上限判定（锁组织行 -> count -> upsert）在单测里
// 同样被串行化，可以稳定复现并发争抢。
// ---------------------------------------------------------------------------

type fakeDB struct {
	mu          sync.Mutex
	orgs        map[int64]*model.Organization
	members     map[int64]map[string]*model.OrganizationMember
	nextOrgID   int64
	inviteTaken map[string]bool
}

func newFakeDB() *fakeDB {
	return &fakeDB{
		orgs:        map[int64]*model.Organization{},
		members:     map[int64]map[string]*model.OrganizationMember{},
		nextOrgID:   1000,
		inviteTaken: map[string]bool{},
	}
}

func (db *fakeDB) snapshotOrg(org *model.Organization) model.Organization {
	copied := *org
	return copied
}

type fakeOrganizations struct{ db *fakeDB }

func (m *fakeOrganizations) WithSession(sqlx.Session) model.OrganizationsModel { return m }

func (m *fakeOrganizations) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	m.db.mu.Lock()
	defer m.db.mu.Unlock()
	return fn(ctx, nil)
}

func (m *fakeOrganizations) InsertOrganization(_ context.Context, data *model.Organization) (*model.Organization, error) {
	if m.db.inviteTaken[data.InviteCode] {
		return nil, errUniqueViolation{}
	}
	if data.OrgId == 0 {
		m.db.nextOrgID++
		data.OrgId = m.db.nextOrgID
	}
	stored := m.db.snapshotOrg(data)
	stored.CreatedAt = time.Now()
	stored.UpdatedAt = stored.CreatedAt
	m.db.orgs[stored.OrgId] = &stored
	m.db.inviteTaken[stored.InviteCode] = true
	out := stored
	return &out, nil
}

func (m *fakeOrganizations) FindByID(_ context.Context, orgId int64) (*model.Organization, error) {
	org, ok := m.db.orgs[orgId]
	if !ok {
		return nil, model.ErrNotFound
	}
	out := *org
	return &out, nil
}

func (m *fakeOrganizations) FindByPublicID(_ context.Context, publicId string) (*model.Organization, error) {
	for _, org := range m.db.orgs {
		if org.PublicId == publicId {
			out := *org
			return &out, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *fakeOrganizations) FindByInviteCode(_ context.Context, inviteCode string) (*model.Organization, error) {
	for _, org := range m.db.orgs {
		if org.InviteCode == inviteCode {
			out := *org
			return &out, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *fakeOrganizations) LockActiveByID(_ context.Context, orgId int64) (*model.Organization, error) {
	org, ok := m.db.orgs[orgId]
	if !ok || org.Status != model.OrgStatusActive {
		return nil, model.ErrNotFound
	}
	out := *org
	return &out, nil
}

func (m *fakeOrganizations) ListByMember(_ context.Context, accountId string, orgId int64) ([]*model.OrganizationSummary, error) {
	var out []*model.OrganizationSummary
	for id, members := range m.db.members {
		if orgId > 0 && id != orgId {
			continue
		}
		member, ok := members[accountId]
		if !ok || member.Status != model.OrgMemberStatusActive {
			continue
		}
		org, ok := m.db.orgs[id]
		if !ok || org.Status != model.OrgStatusActive {
			continue
		}
		out = append(out, &model.OrganizationSummary{
			Organization: *org,
			CurrentRole:  member.Role,
			MemberCount:  int64(m.db.activeCountLocked(id)),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OrgId < out[j].OrgId })
	return out, nil
}

func (m *fakeOrganizations) UpdateProfile(_ context.Context, orgId int64, name, description string, avatarMediaId int64) (*model.Organization, error) {
	org, ok := m.db.orgs[orgId]
	if !ok || org.Status != model.OrgStatusActive {
		return nil, model.ErrNotFound
	}
	org.Name, org.Description, org.AvatarMediaId = name, description, avatarMediaId
	org.UpdatedAt = time.Now()
	out := *org
	return &out, nil
}

func (m *fakeOrganizations) UpdateMaxMembers(_ context.Context, orgId int64, maxMembers int64) (*model.Organization, error) {
	org, ok := m.db.orgs[orgId]
	if !ok || org.Status != model.OrgStatusActive {
		return nil, model.ErrNotFound
	}
	org.MaxMembers = maxMembers
	org.UpdatedAt = time.Now()
	out := *org
	return &out, nil
}

func (m *fakeOrganizations) UpdateAgentPolicy(_ context.Context, orgId int64, directoryEnabled, autoConnectEnabled bool) (*model.Organization, error) {
	org, ok := m.db.orgs[orgId]
	if !ok || org.Status != model.OrgStatusActive {
		return nil, model.ErrNotFound
	}
	org.AgentDirectoryEnabled = directoryEnabled
	org.AgentAutoConnectEnabled = autoConnectEnabled
	org.UpdatedAt = time.Now()
	out := *org
	return &out, nil
}

func (m *fakeOrganizations) SetStatus(_ context.Context, orgId int64, st int64) error {
	org, ok := m.db.orgs[orgId]
	if !ok {
		return model.ErrNotFound
	}
	org.Status = st
	return nil
}

type fakeMembers struct{ db *fakeDB }

func (m *fakeMembers) WithSession(sqlx.Session) model.OrganizationMembersModel { return m }

func (m *fakeMembers) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	m.db.mu.Lock()
	defer m.db.mu.Unlock()
	return fn(ctx, nil)
}

func (m *fakeMembers) FindOne(_ context.Context, orgId int64, accountId string) (*model.OrganizationMember, error) {
	members, ok := m.db.members[orgId]
	if !ok {
		return nil, model.ErrNotFound
	}
	member, ok := members[accountId]
	if !ok {
		return nil, model.ErrNotFound
	}
	out := *member
	return &out, nil
}

func (m *fakeMembers) ListActivePage(_ context.Context, orgId int64, limit, offset int64) ([]*model.OrganizationMember, error) {
	active := m.db.activeMembersLocked(orgId)
	if offset >= int64(len(active)) {
		return nil, nil
	}
	active = active[offset:]
	if int64(len(active)) > limit {
		active = active[:limit]
	}
	out := make([]*model.OrganizationMember, 0, len(active))
	for _, member := range active {
		copied := *member
		out = append(out, &copied)
	}
	return out, nil
}

func (m *fakeMembers) CountActive(_ context.Context, orgId int64) (int64, error) {
	return int64(m.db.activeCountLocked(orgId)), nil
}

func (m *fakeMembers) UpsertActive(_ context.Context, orgId int64, accountId string, role int64) (*model.OrganizationMember, error) {
	if m.db.members[orgId] == nil {
		m.db.members[orgId] = map[string]*model.OrganizationMember{}
	}
	member := &model.OrganizationMember{
		OrgId:     orgId,
		AccountId: accountId,
		Role:      role,
		Status:    model.OrgMemberStatusActive,
		JoinedAt:  time.Now(),
		UpdatedAt: time.Now(),
	}
	m.db.members[orgId][accountId] = member
	out := *member
	return &out, nil
}

func (m *fakeMembers) SetStatus(_ context.Context, orgId int64, accountId string, st int64) (*model.OrganizationMember, error) {
	member, ok := m.db.members[orgId][accountId]
	if !ok || member.Status != model.OrgMemberStatusActive {
		return nil, model.ErrNotFound
	}
	member.Status = st
	member.UpdatedAt = time.Now()
	out := *member
	return &out, nil
}

func (db *fakeDB) activeMembersLocked(orgId int64) []*model.OrganizationMember {
	var out []*model.OrganizationMember
	for _, member := range db.members[orgId] {
		if member.Status == model.OrgMemberStatusActive {
			out = append(out, member)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountId < out[j].AccountId })
	return out
}

func (db *fakeDB) activeCountLocked(orgId int64) int {
	return len(db.activeMembersLocked(orgId))
}

// errUniqueViolation 模拟 Postgres SQLSTATE 23505。
type errUniqueViolation struct{}

func (errUniqueViolation) Error() string    { return "duplicate key value violates unique constraint" }
func (errUniqueViolation) SQLState() string { return "23505" }

// ---------------------------------------------------------------------------
// fake directory：public/internal 双向命中；account kind 由测试显式登记。
// ---------------------------------------------------------------------------

type fakeDirectory struct {
	byRef map[string]publicidpg.Resolved
	kinds map[string]string
}

func newFakeDirectory() *fakeDirectory {
	return &fakeDirectory{byRef: map[string]publicidpg.Resolved{}, kinds: map[string]string{}}
}

func (f *fakeDirectory) addAccount(internal, public, kind string) {
	resolved := publicidpg.Resolved{Internal: internal, Public: public}
	f.byRef[internal] = resolved
	f.byRef[public] = resolved
	f.kinds[internal] = kind
}

func (f *fakeDirectory) Account(_ context.Context, ref string) (publicidpg.Resolved, error) {
	if resolved, ok := f.byRef[ref]; ok {
		return resolved, nil
	}
	return publicidpg.Resolved{}, sqlx.ErrNotFound
}

func (f *fakeDirectory) Accounts(ctx context.Context, refs []string) ([]publicidpg.Resolved, error) {
	var out []publicidpg.Resolved
	for _, ref := range refs {
		if resolved, err := f.Account(ctx, ref); err == nil {
			out = append(out, resolved)
		}
	}
	return out, nil
}

func (f *fakeDirectory) AccountPublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range internalIDs {
		if resolved, ok := f.byRef[id]; ok {
			out[id] = resolved.Public
		}
	}
	return out, nil
}

func (f *fakeDirectory) AccountKinds(_ context.Context, internalIDs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range internalIDs {
		if kind, ok := f.kinds[id]; ok {
			out[id] = kind
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

var testAccountSeq int64

func testInternalAccountID(prefix string) string {
	testAccountSeq++
	return fmt.Sprintf("%s-%d", prefix, testAccountSeq)
}

func newTestContext(t *testing.T) (*svc.ServiceContext, *fakeDB, *fakeDirectory) {
	t.Helper()
	db := newFakeDB()
	directory := newFakeDirectory()
	svcCtx := &svc.ServiceContext{
		Config: config.Config{
			DefaultMaxMembers: svc.DefaultMaxMembers,
			MaxMembersHardCap: svc.DefaultMaxMembersHardCap,
		},
		OrganizationsModel:       &fakeOrganizations{db: db},
		OrganizationMembersModel: &fakeMembers{db: db},
		Directory:                directory,
	}
	return svcCtx, db, directory
}

func seedAccount(t *testing.T, directory *fakeDirectory, local, kind string) (internal, public string) {
	t.Helper()
	refID, err := idgen.NewString()
	if err != nil {
		t.Fatalf("idgen: %v", err)
	}
	switch kind {
	case "agent":
		public, err = publicid.New(publicid.KindAgt)
	default:
		public, err = publicid.New(publicid.KindHum)
	}
	if err != nil {
		t.Fatalf("public id: %v", err)
	}
	internal = refID + "-" + local
	directory.addAccount(internal, public, kind)
	return internal, public
}

func createOrg(t *testing.T, svcCtx *svc.ServiceContext, creatorInternal string, maxMembers int32) *orgpb.Organization {
	t.Helper()
	logic := NewCreateOrganizationLogic(context.Background(), svcCtx)
	resp, err := logic.CreateOrganization(&orgpb.CreateOrganizationRequest{
		CreatorAccountId: creatorInternal,
		Name:             "测试组织",
		Description:      "desc",
		MaxMembers:       maxMembers,
	})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	return resp.GetOrganization()
}

func grpcMessage(err error) (codes.Code, string) {
	if err == nil {
		return codes.OK, ""
	}
	st, _ := status.FromError(err)
	return st.Code(), st.Message()
}

// ---------------------------------------------------------------------------
// tests
// ---------------------------------------------------------------------------

func TestCreateOrganizationGivesCreatorOwnerAndDefaultLimit(t *testing.T) {
	svcCtx, db, directory := newTestContext(t)
	creatorInternal, creatorPublic := seedAccount(t, directory, "owner", "human")

	got := createOrg(t, svcCtx, creatorPublic, 0)
	if got.GetMaxMembers() != 200 {
		t.Fatalf("default max_members = %d, want 200", got.GetMaxMembers())
	}
	if got.GetMemberCount() != 1 {
		t.Fatalf("member_count = %d, want 1 (owner counted)", got.GetMemberCount())
	}
	if got.GetCurrentUserRole() != "owner" {
		t.Fatalf("current role = %q, want owner", got.GetCurrentUserRole())
	}
	if got.GetInviteCode() == "" || len(got.GetInviteCode()) != 8 {
		t.Fatalf("invite_code = %q, want 8 chars", got.GetInviteCode())
	}
	if !isPublicRef(got.GetPublicOrgId(), publicid.KindOrg) {
		t.Fatalf("public_org_id = %q, want org_ prefix", got.GetPublicOrgId())
	}
	if got.GetOrgId() == "" || got.GetOrgId() == got.GetPublicOrgId() {
		t.Fatalf("internal org_id = %q, want distinct decimal id", got.GetOrgId())
	}
	orgID := int64(0)
	if _, err := fmt.Sscan(got.GetOrgId(), &orgID); err != nil {
		t.Fatalf("parse org_id: %v", err)
	}
	if db.members[orgID][creatorInternal].Role != model.OrgRoleOwner {
		t.Fatalf("creator is not stored as owner: %+v", db.members[orgID][creatorInternal])
	}
}

func TestCreateOrganizationRejectsOverHardCap(t *testing.T) {
	svcCtx, _, directory := newTestContext(t)
	_, creatorPublic := seedAccount(t, directory, "owner", "human")
	logic := NewCreateOrganizationLogic(context.Background(), svcCtx)
	_, err := logic.CreateOrganization(&orgpb.CreateOrganizationRequest{
		CreatorAccountId: creatorPublic,
		Name:             "too big",
		MaxMembers:       int32(svcCtx.Config.MaxMembersHardCap) + 1,
	})
	if err == nil {
		t.Fatal("max_members over hard cap was accepted")
	}
	code, _ := grpcMessage(err)
	if code != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", code)
	}
}

func TestNewInviteCodeFormatAndUniqueness(t *testing.T) {
	if inviteSpecials != "!@#$%^&*_-+=?" {
		t.Fatalf("inviteSpecials = %q, want the documented safe special set", inviteSpecials)
	}
	if inviteCodeLen != 8 {
		t.Fatalf("inviteCodeLen = %d, want 8", inviteCodeLen)
	}
	const samples = 500
	seen := make(map[string]struct{}, samples)
	for i := 0; i < samples; i++ {
		code, err := newInviteCode()
		if err != nil {
			t.Fatalf("newInviteCode: %v", err)
		}
		if len(code) != 8 {
			t.Fatalf("invite code %q length = %d, want 8", code, len(code))
		}
		var hasLetter, hasDigit, hasSpecial bool
		for j := 0; j < len(code); j++ {
			ch := code[j]
			switch {
			case strings.IndexByte(inviteLetters, ch) >= 0:
				hasLetter = true
			case strings.IndexByte(inviteDigits, ch) >= 0:
				hasDigit = true
			case strings.IndexByte(inviteSpecials, ch) >= 0:
				hasSpecial = true
			default:
				t.Fatalf("invite code %q contains disallowed character %q", code, ch)
			}
		}
		if !hasLetter || !hasDigit || !hasSpecial {
			t.Fatalf("invite code %q missing category: letter=%v digit=%v special=%v", code, hasLetter, hasDigit, hasSpecial)
		}
		if _, dup := seen[code]; dup {
			t.Fatalf("duplicate invite code generated: %q", code)
		}
		seen[code] = struct{}{}
	}
}

func TestValidateInviteCodeAcceptsNewAndLegacyCodes(t *testing.T) {
	valid := []struct {
		name  string
		input string
		want  string
	}{
		{name: "new mixed code trimmed", input: "  A1b2!@#? \t", want: "A1b2!@#?"},
		{name: "all safe specials preserved", input: "x9!@#$%^&*_-+=?", want: "x9!@#$%^&*_-+=?"},
		{name: "legacy 16-char base62", input: "INVITE1234567890", want: "INVITE1234567890"},
		{name: "legacy 16-char base62 trimmed", input: "\n LegacyCode123456 ", want: "LegacyCode123456"},
		{name: "max length 32 accepted", input: strings.Repeat("A1!", 10) + "A1", want: strings.Repeat("A1!", 10) + "A1"},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateInviteCode(tc.input)
			if err != nil {
				t.Fatalf("validateInviteCode(%q) error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("validateInviteCode(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}

	for _, input := range []string{"", "   \t\n", strings.Repeat("A1!", 11)} {
		if got, err := validateInviteCode(input); err == nil {
			t.Fatalf("validateInviteCode(%q) = %q, want error", input, got)
		}
	}
}

func TestJoinAcceptsLegacy16CharInviteCode(t *testing.T) {
	svcCtx, db, directory := newTestContext(t)
	_, ownerPublic := seedAccount(t, directory, "owner", "human")
	_, memberPublic := seedAccount(t, directory, "member", "human")
	org := createOrg(t, svcCtx, ownerPublic, 10)

	var orgID int64
	if _, err := fmt.Sscan(org.GetOrgId(), &orgID); err != nil {
		t.Fatalf("parse org id: %v", err)
	}
	const legacyCode = "LegacyInvite1234"
	if len(legacyCode) != 16 {
		t.Fatalf("legacy test code length = %d, want 16", len(legacyCode))
	}
	db.orgs[orgID].InviteCode = legacyCode

	if _, err := NewJoinOrganizationLogic(context.Background(), svcCtx).JoinOrganization(&orgpb.JoinOrganizationRequest{
		AccountId:  memberPublic,
		InviteCode: "  " + legacyCode + "\t",
	}); err != nil {
		t.Fatalf("join with legacy 16-char invite code: %v", err)
	}
	if got := db.activeCountLocked(orgID); got != 2 {
		t.Fatalf("active members = %d, want 2 after legacy-code join", got)
	}
}

func TestJoinAcceptsNewMixedInviteCodeWithSpecialChars(t *testing.T) {
	svcCtx, db, directory := newTestContext(t)
	_, ownerPublic := seedAccount(t, directory, "owner", "human")
	_, memberPublic := seedAccount(t, directory, "member", "human")
	org := createOrg(t, svcCtx, ownerPublic, 10)
	code := org.GetInviteCode()
	if len(code) != 8 {
		t.Fatalf("generated invite_code = %q, want 8 chars", code)
	}

	if _, err := NewJoinOrganizationLogic(context.Background(), svcCtx).JoinOrganization(&orgpb.JoinOrganizationRequest{
		AccountId:  memberPublic,
		InviteCode: "  " + code + "  ",
	}); err != nil {
		t.Fatalf("join with generated mixed invite code %q: %v", code, err)
	}
	var orgID int64
	if _, err := fmt.Sscan(org.GetOrgId(), &orgID); err != nil {
		t.Fatalf("parse org id: %v", err)
	}
	if got := db.activeCountLocked(orgID); got != 2 {
		t.Fatalf("active members = %d, want 2 after mixed-code join", got)
	}
}

func TestConcurrentJoinNeverExceedsMaxMembers(t *testing.T) {
	svcCtx, db, directory := newTestContext(t)
	_, creatorPublic := seedAccount(t, directory, "owner", "human")
	org := createOrg(t, svcCtx, creatorPublic, 3)

	const joiners = 24
	joinPublicIDs := make([]string, 0, joiners)
	for i := 0; i < joiners; i++ {
		_, public := seedAccount(t, directory, fmt.Sprintf("joiner-%d", i), "human")
		joinPublicIDs = append(joinPublicIDs, public)
	}

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		succeeded int
		limited   int
	)
	for _, public := range joinPublicIDs {
		wg.Add(1)
		go func(accountPublic string) {
			defer wg.Done()
			logger := NewJoinOrganizationLogic(context.Background(), svcCtx)
			_, err := logger.JoinOrganization(&orgpb.JoinOrganizationRequest{
				AccountId:  accountPublic,
				InviteCode: org.GetInviteCode(),
			})
			code, message := grpcMessage(err)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				succeeded++
			case code == codes.FailedPrecondition && len(message) > 0:
				limited++
			default:
				t.Errorf("unexpected join error: code=%v message=%q", code, message)
			}
		}(public)
	}
	wg.Wait()

	if succeeded != 2 {
		t.Fatalf("successful joins = %d, want 2 (owner + 2 = max 3)", succeeded)
	}
	if limited != joiners-2 {
		t.Fatalf("limit rejections = %d, want %d", limited, joiners-2)
	}
	var orgID int64
	if _, err := fmt.Sscan(org.GetOrgId(), &orgID); err != nil {
		t.Fatalf("parse org id: %v", err)
	}
	if got := db.activeCountLocked(orgID); got != 3 {
		t.Fatalf("final active members = %d, want 3 (no oversell)", got)
	}
}

func TestAddMemberSupportsHumanAndAgentPeers(t *testing.T) {
	svcCtx, _, directory := newTestContext(t)
	_, creatorPublic := seedAccount(t, directory, "owner", "human")
	humanInternal, humanPublic := seedAccount(t, directory, "human-member", "human")
	agentInternal, agentPublic := seedAccount(t, directory, "agent-member", "agent")
	org := createOrg(t, svcCtx, creatorPublic, 10)

	add := NewAddMemberLogic(context.Background(), svcCtx)
	if _, err := add.AddMember(&orgpb.AddOrganizationMemberRequest{
		OrgId: org.GetPublicOrgId(), OperatorAccountId: creatorPublic, AccountId: humanPublic, Role: "admin",
	}); err != nil {
		t.Fatalf("add human: %v", err)
	}
	if _, err := add.AddMember(&orgpb.AddOrganizationMemberRequest{
		OrgId: org.GetOrgId(), OperatorAccountId: creatorPublic, AccountId: agentPublic, Role: "member",
	}); err != nil {
		t.Fatalf("add agent: %v", err)
	}
	// 幂等：重复添加返回 already_member，不重复计数。
	resp, err := add.AddMember(&orgpb.AddOrganizationMemberRequest{
		OrgId: org.GetOrgId(), OperatorAccountId: creatorPublic, AccountId: agentPublic,
	})
	if err != nil {
		t.Fatalf("re-add agent: %v", err)
	}
	if !resp.GetAlreadyMember() {
		t.Fatal("re-add should report already_member=true")
	}

	list := NewListMembersLogic(context.Background(), svcCtx)
	members, err := list.ListMembers(&orgpb.ListOrganizationMembersRequest{
		OrgId: org.GetPublicOrgId(), RequesterAccountId: creatorPublic, Limit: 10,
	})
	if err != nil {
		t.Fatalf("list members: %v", err)
	}
	if members.GetTotal() != 3 {
		t.Fatalf("total = %d, want 3", members.GetTotal())
	}
	kinds := map[string]string{}
	for _, member := range members.GetMembers() {
		kinds[member.GetAccountId()] = member.GetAccountKind()
		if member.GetPublicAccountId() == "" {
			t.Fatalf("member %s missing public_account_id", member.GetAccountId())
		}
	}
	if kinds[humanInternal] != "human" || kinds[agentInternal] != "agent" {
		t.Fatalf("account kinds = %+v, want human/agent", kinds)
	}
}

func TestLeaveAndRemoveRules(t *testing.T) {
	svcCtx, _, directory := newTestContext(t)
	_, ownerPublic := seedAccount(t, directory, "owner", "human")
	memberInternal, memberPublic := seedAccount(t, directory, "member", "human")
	org := createOrg(t, svcCtx, ownerPublic, 10)

	add := NewAddMemberLogic(context.Background(), svcCtx)
	if _, err := add.AddMember(&orgpb.AddOrganizationMemberRequest{
		OrgId: org.GetOrgId(), OperatorAccountId: ownerPublic, AccountId: memberPublic,
	}); err != nil {
		t.Fatalf("add member: %v", err)
	}

	// owner 有其它 active 成员时不能退出。
	leave := NewLeaveOrganizationLogic(context.Background(), svcCtx)
	_, err := leave.LeaveOrganization(&orgpb.LeaveOrganizationRequest{OrgId: org.GetOrgId(), AccountId: ownerPublic})
	if code, _ := grpcMessage(err); code != codes.PermissionDenied {
		t.Fatalf("owner leave code = %v, want PermissionDenied", code)
	}

	// 普通成员可以退出。
	if _, err := leave.LeaveOrganization(&orgpb.LeaveOrganizationRequest{OrgId: org.GetOrgId(), AccountId: memberPublic}); err != nil {
		t.Fatalf("member leave: %v", err)
	}

	// 重新加入后 owner 可以把 member 移除。
	if _, err := NewJoinOrganizationLogic(context.Background(), svcCtx).JoinOrganization(&orgpb.JoinOrganizationRequest{
		AccountId: memberPublic, InviteCode: org.GetInviteCode(),
	}); err != nil {
		t.Fatalf("rejoin: %v", err)
	}
	if _, err := NewRemoveMemberLogic(context.Background(), svcCtx).RemoveMember(&orgpb.RemoveOrganizationMemberRequest{
		OrgId: org.GetOrgId(), OperatorAccountId: ownerPublic, AccountId: memberInternal,
	}); err != nil {
		t.Fatalf("owner remove member: %v", err)
	}

	// 现在 owner 是唯一 active 成员，退出 = 解散（status -> dissolved）。
	if _, err := leave.LeaveOrganization(&orgpb.LeaveOrganizationRequest{OrgId: org.GetOrgId(), AccountId: ownerPublic}); err != nil {
		t.Fatalf("sole owner leave: %v", err)
	}
	get := NewGetOrganizationLogic(context.Background(), svcCtx)
	_, err = get.GetOrganization(&orgpb.GetOrganizationRequest{OrgId: org.GetOrgId(), RequesterAccountId: ownerPublic})
	if code, _ := grpcMessage(err); code != codes.NotFound {
		t.Fatalf("get dissolved org code = %v, want NotFound", code)
	}
}

func TestPublicIDInboundCompatibility(t *testing.T) {
	svcCtx, _, directory := newTestContext(t)
	_, creatorPublic := seedAccount(t, directory, "owner", "human")
	org := createOrg(t, svcCtx, creatorPublic, 0)

	get := NewGetOrganizationLogic(context.Background(), svcCtx)
	byPublic, err := get.GetOrganization(&orgpb.GetOrganizationRequest{
		OrgId: org.GetPublicOrgId(), RequesterAccountId: creatorPublic,
	})
	if err != nil {
		t.Fatalf("get by public id: %v", err)
	}
	byNumeric, err := get.GetOrganization(&orgpb.GetOrganizationRequest{
		OrgId: org.GetOrgId(), RequesterAccountId: creatorPublic,
	})
	if err != nil {
		t.Fatalf("get by legacy numeric id: %v", err)
	}
	if byPublic.GetOrganization().GetOrgId() != byNumeric.GetOrganization().GetOrgId() {
		t.Fatalf("public/numeric resolution differ: %q vs %q",
			byPublic.GetOrganization().GetOrgId(), byNumeric.GetOrganization().GetOrgId())
	}
}

func TestNonMemberCannotReadOrganization(t *testing.T) {
	svcCtx, _, directory := newTestContext(t)
	_, creatorPublic := seedAccount(t, directory, "owner", "human")
	_, outsiderPublic := seedAccount(t, directory, "outsider", "human")
	org := createOrg(t, svcCtx, creatorPublic, 0)

	get := NewGetOrganizationLogic(context.Background(), svcCtx)
	_, err := get.GetOrganization(&orgpb.GetOrganizationRequest{
		OrgId: org.GetOrgId(), RequesterAccountId: outsiderPublic,
	})
	if code, _ := grpcMessage(err); code != codes.PermissionDenied {
		t.Fatalf("non-member get code = %v, want PermissionDenied", code)
	}
}

func TestAccountCanJoinMultipleOrganizations(t *testing.T) {
	svcCtx, _, directory := newTestContext(t)
	_, ownerOne := seedAccount(t, directory, "owner-one", "human")
	_, ownerTwo := seedAccount(t, directory, "owner-two", "agent")
	_, memberPublic := seedAccount(t, directory, "multi", "human")
	orgOne := createOrg(t, svcCtx, ownerOne, 0)
	orgTwo := createOrg(t, svcCtx, ownerTwo, 0)

	join := NewJoinOrganizationLogic(context.Background(), svcCtx)
	for _, org := range []*orgpb.Organization{orgOne, orgTwo} {
		if _, err := join.JoinOrganization(&orgpb.JoinOrganizationRequest{
			AccountId: memberPublic, InviteCode: org.GetInviteCode(),
		}); err != nil {
			t.Fatalf("join %s: %v", org.GetName(), err)
		}
	}
	list, err := NewListOrganizationsLogic(context.Background(), svcCtx).ListOrganizations(&orgpb.ListOrganizationsRequest{
		AccountId: memberPublic,
	})
	if err != nil {
		t.Fatalf("list my organizations: %v", err)
	}
	if len(list.GetOrganizations()) != 2 {
		t.Fatalf("organizations = %d, want 2 (multi-org membership)", len(list.GetOrganizations()))
	}
	// 过滤到其中一个组织只返回该组织。
	filtered, err := NewListOrganizationsLogic(context.Background(), svcCtx).ListOrganizations(&orgpb.ListOrganizationsRequest{
		AccountId: memberPublic,
		OrgId:     orgTwo.GetPublicOrgId(),
	})
	if err != nil {
		t.Fatalf("list filtered organizations: %v", err)
	}
	if len(filtered.GetOrganizations()) != 1 || filtered.GetOrganizations()[0].GetOrgId() != orgTwo.GetOrgId() {
		t.Fatalf("filtered organizations = %+v, want only %s", filtered.GetOrganizations(), orgTwo.GetName())
	}
}

func TestUpdateMaxMembersCannotDropBelowCurrentCount(t *testing.T) {
	svcCtx, _, directory := newTestContext(t)
	_, ownerPublic := seedAccount(t, directory, "owner", "human")
	_, memberPublic := seedAccount(t, directory, "member", "human")
	org := createOrg(t, svcCtx, ownerPublic, 10)
	if _, err := NewAddMemberLogic(context.Background(), svcCtx).AddMember(&orgpb.AddOrganizationMemberRequest{
		OrgId: org.GetOrgId(), OperatorAccountId: ownerPublic, AccountId: memberPublic,
	}); err != nil {
		t.Fatalf("add member: %v", err)
	}
	_, err := NewUpdateOrganizationLogic(context.Background(), svcCtx).UpdateOrganization(&orgpb.UpdateOrganizationRequest{
		OrgId: org.GetOrgId(), OperatorAccountId: ownerPublic, MaxMembers: 1,
	})
	if code, _ := grpcMessage(err); code != codes.InvalidArgument {
		t.Fatalf("update below member count code = %v, want InvalidArgument", code)
	}
	// 允许调到等于当前成员数。
	if _, err := NewUpdateOrganizationLogic(context.Background(), svcCtx).UpdateOrganization(&orgpb.UpdateOrganizationRequest{
		OrgId: org.GetOrgId(), OperatorAccountId: ownerPublic, MaxMembers: 2,
	}); err != nil {
		t.Fatalf("update to current member count: %v", err)
	}
}
