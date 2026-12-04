package logic

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	groups "github.com/wujunhui99/agents_im_protocol/groups/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// 固定公共 id（<prefix>_<22 base62>），便于断言而不依赖随机生成。
const (
	grpPublic = "grp_00000000000000000000GG"
	humOwner  = "hum_00000000000000000000AA"
	humU2     = "hum_00000000000000000000BB"
)

// --- fake directory（public_id <-> 内部 id）---

type fakeDirectory struct {
	byRef map[string]publicidpg.Resolved // public/internal ref -> resolved
}

func newFakeDirectory() *fakeDirectory {
	return &fakeDirectory{byRef: map[string]publicidpg.Resolved{}}
}

// addGroup 同时按 public 与 internal 两个 key 登记，模拟 directory 的
// “public 或 legacy 数字都能查”的行为。
func (f *fakeDirectory) addGroup(internal, public string) {
	resolved := publicidpg.Resolved{Internal: internal, Public: public}
	f.byRef[internal] = resolved
	f.byRef[public] = resolved
}

func (f *fakeDirectory) addAccount(internal, public string) {
	resolved := publicidpg.Resolved{Internal: internal, Public: public}
	f.byRef[internal] = resolved
	f.byRef[public] = resolved
}

func (f *fakeDirectory) Group(_ context.Context, ref string) (publicidpg.Resolved, error) {
	if resolved, ok := f.byRef[ref]; ok {
		return resolved, nil
	}
	return publicidpg.Resolved{}, sqlx.ErrNotFound
}

func (f *fakeDirectory) Account(_ context.Context, ref string) (publicidpg.Resolved, error) {
	if resolved, ok := f.byRef[ref]; ok {
		return resolved, nil
	}
	return publicidpg.Resolved{}, sqlx.ErrNotFound
}

func (f *fakeDirectory) Accounts(_ context.Context, refs []string) ([]publicidpg.Resolved, error) {
	seen := make(map[string]struct{}, len(refs))
	out := make([]publicidpg.Resolved, 0, len(refs))
	for _, ref := range refs {
		resolved, ok := f.byRef[ref]
		if !ok {
			continue
		}
		if _, ok := seen[resolved.Internal]; ok {
			continue
		}
		seen[resolved.Internal] = struct{}{}
		out = append(out, resolved)
	}
	return out, nil
}

func (f *fakeDirectory) GroupPublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(internalIDs))
	for _, id := range internalIDs {
		if resolved, ok := f.byRef[id]; ok && resolved.Public != "" {
			out[id] = resolved.Public
		}
	}
	return out, nil
}

func (f *fakeDirectory) AccountPublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(internalIDs))
	for _, id := range internalIDs {
		if resolved, ok := f.byRef[id]; ok && resolved.Public != "" {
			out[id] = resolved.Public
		}
	}
	return out, nil
}

// --- fake models（只实现被测路径用到的方法，其余走内嵌接口的 nil 方法，未触发即可）---

type fakeGroupsModel struct {
	model.GroupsModel
	groups map[string]*model.Groups
}

func (f *fakeGroupsModel) WithSession(sqlx.Session) model.GroupsModel { return f }

func (f *fakeGroupsModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return fn(ctx, nil)
}

func (f *fakeGroupsModel) InsertGroup(_ context.Context, data *model.Groups) (*model.Groups, error) {
	now := time.Now()
	data.CreatedAt = now
	data.UpdatedAt = now
	if f.groups == nil {
		f.groups = map[string]*model.Groups{}
	}
	f.groups[data.GroupId] = data
	return data, nil
}

func (f *fakeGroupsModel) FindOne(_ context.Context, groupID string) (*model.Groups, error) {
	if g, ok := f.groups[groupID]; ok {
		return g, nil
	}
	return nil, model.ErrNotFound
}

type fakeMembersModel struct {
	model.GroupMembersModel
	byKey  map[string]*model.GroupMembers   // groupID|accountID -> row
	active map[string][]*model.GroupMembers // groupID -> active rows
}

func (f *fakeMembersModel) WithSession(sqlx.Session) model.GroupMembersModel { return f }

func (f *fakeMembersModel) FindOneByGroupIdAccountId(_ context.Context, groupID, accountID string) (*model.GroupMembers, error) {
	if m, ok := f.byKey[groupID+"|"+accountID]; ok {
		return m, nil
	}
	return nil, model.ErrNotFound
}

func (f *fakeMembersModel) FindActiveByGroup(_ context.Context, groupID string) ([]*model.GroupMembers, error) {
	return f.active[groupID], nil
}

func (f *fakeMembersModel) UpsertActiveMember(_ context.Context, groupID, accountID string, role int64) (*model.GroupMembers, error) {
	return &model.GroupMembers{GroupId: groupID, AccountId: accountID, Role: role, Status: model.MemberStatusActive}, nil
}

func (f *fakeMembersModel) SetMemberLeft(_ context.Context, groupID, accountID string) (*model.GroupMembers, error) {
	if m, ok := f.byKey[groupID+"|"+accountID]; ok && m.Status == model.MemberStatusActive {
		left := *m
		left.Status = model.MemberStatusLeft
		return &left, nil
	}
	return nil, model.ErrNotFound
}

func newSvc(g *fakeGroupsModel, m *fakeMembersModel, dirs ...svc.Directory) *svc.ServiceContext {
	svcCtx := &svc.ServiceContext{GroupsModel: g, GroupMembersModel: m}
	if len(dirs) > 0 {
		svcCtx.Directory = dirs[0]
	}
	return svcCtx
}

func member(groupID, accountID string, role, status int64) *model.GroupMembers {
	return &model.GroupMembers{GroupId: groupID, AccountId: accountID, Role: role, Status: status}
}

func wantCode(t *testing.T, err error, code codes.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with code %s, got nil", code)
	}
	if st, _ := status.FromError(err); st.Code() != code {
		t.Fatalf("expected code %s, got %s (%v)", code, st.Code(), err)
	}
}

// --- 纯校验 / 映射 ---

func TestValidate(t *testing.T) {
	if _, err := validateRequiredID("", "group_id"); err == nil {
		t.Fatal("empty id should fail")
	}
	if _, err := validateRequiredID(strings.Repeat("x", 65), "group_id"); err == nil {
		t.Fatal("over-long id should fail")
	}
	if _, err := validateGroupName(strings.Repeat("n", 65)); err == nil {
		t.Fatal("over-long name should fail")
	}
	// 成员上限 200（含 creator）：creator + 200 个唯一成员 = 201，应被拒。
	raw := make([]string, 0, 201)
	for i := 0; i < 201; i++ {
		raw = append(raw, itoa(i))
	}
	if _, err := validateGroupMemberIDs("creator", raw); err == nil {
		t.Fatal("exceeding member limit should fail")
	}
}

func itoa(i int) string {
	if i == 0 {
		return "u0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return "u" + string(b)
}

func TestRoleStateMapping(t *testing.T) {
	cases := map[int64]string{model.MemberRoleOwner: "owner", model.MemberRoleAdmin: "admin", model.MemberRoleMember: "member", 99: "member"}
	for in, want := range cases {
		if got := memberRoleToString(in); got != want {
			t.Fatalf("role %d -> %s, want %s", in, got, want)
		}
	}
	if memberStateToString(model.MemberStatusLeft) != "left" || memberStateToString(model.MemberStatusActive) != "active" {
		t.Fatal("state mapping wrong")
	}
}

// --- 业务规则（fake model）---

func TestGetGroupAttachesRequesterRole(t *testing.T) {
	g := &fakeGroupsModel{groups: map[string]*model.Groups{"g1": {GroupId: "g1", Name: "G", CreatorAccountId: "owner"}}}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{"g1|admin1": member("g1", "admin1", model.MemberRoleAdmin, model.MemberStatusActive)}}
	l := NewGetGroupLogic(context.Background(), newSvc(g, m))

	resp, err := l.GetGroup(&groups.GetGroupRequest{GroupId: "g1", RequesterUserId: "admin1"})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if resp.GetGroup().GetCurrentUserRole() != "admin" {
		t.Fatalf("want role admin, got %s", resp.GetGroup().GetCurrentUserRole())
	}

	// 群不存在 -> NotFound
	_, err = NewGetGroupLogic(context.Background(), newSvc(g, m)).GetGroup(&groups.GetGroupRequest{GroupId: "missing"})
	wantCode(t, err, codes.NotFound)
}

func TestAddMemberAlreadyActive(t *testing.T) {
	g := &fakeGroupsModel{groups: map[string]*model.Groups{"g1": {GroupId: "g1", CreatorAccountId: "owner"}}}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{
		"g1|owner": member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive),
		"g1|u2":    member("g1", "u2", model.MemberRoleMember, model.MemberStatusActive),
	}}
	l := NewAddMemberLogic(context.Background(), newSvc(g, m))
	resp, err := l.AddMember(&groups.AddMemberRequest{GroupId: "g1", OperatorUserId: "owner", UserId: "u2"})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !resp.GetAlreadyMember() {
		t.Fatal("expected AlreadyMember=true for active member")
	}
}

func TestAddMemberNonOwnerCannotAddOther(t *testing.T) {
	g := &fakeGroupsModel{groups: map[string]*model.Groups{"g1": {GroupId: "g1", CreatorAccountId: "owner"}}}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{}}
	l := NewAddMemberLogic(context.Background(), newSvc(g, m))
	_, err := l.AddMember(&groups.AddMemberRequest{GroupId: "g1", OperatorUserId: "u9", UserId: "u2"})
	wantCode(t, err, codes.PermissionDenied)
}

func TestKickMemberRules(t *testing.T) {
	g := &fakeGroupsModel{groups: map[string]*model.Groups{"g1": {GroupId: "g1", CreatorAccountId: "owner"}}}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{
		"g1|owner": member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive),
		"g1|admin": member("g1", "admin", model.MemberRoleAdmin, model.MemberStatusActive),
		"g1|u3":    member("g1", "u3", model.MemberRoleMember, model.MemberStatusActive),
	}}

	// admin 踢 owner -> owner 不可被踢
	_, err := NewKickMemberLogic(context.Background(), newSvc(g, m)).KickMember(&groups.KickMemberRequest{GroupId: "g1", OperatorUserId: "admin", UserId: "owner"})
	wantCode(t, err, codes.PermissionDenied)

	// owner 踢普通成员 -> 成功
	resp, err := NewKickMemberLogic(context.Background(), newSvc(g, m)).KickMember(&groups.KickMemberRequest{GroupId: "g1", OperatorUserId: "owner", UserId: "u3"})
	if err != nil {
		t.Fatalf("owner kick member should succeed: %v", err)
	}
	if resp.GetMember().GetState() != "left" {
		t.Fatalf("kicked member should be left, got %s", resp.GetMember().GetState())
	}

	// 踢自己 -> InvalidArgument
	_, err = NewKickMemberLogic(context.Background(), newSvc(g, m)).KickMember(&groups.KickMemberRequest{GroupId: "g1", OperatorUserId: "owner", UserId: "owner"})
	wantCode(t, err, codes.InvalidArgument)
}

func TestLeaveGroupOwnerOnlyMember(t *testing.T) {
	g := &fakeGroupsModel{groups: map[string]*model.Groups{"g1": {GroupId: "g1", CreatorAccountId: "owner"}}}
	m := &fakeMembersModel{
		byKey:  map[string]*model.GroupMembers{"g1|owner": member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive)},
		active: map[string][]*model.GroupMembers{"g1": {member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive)}},
	}
	_, err := NewLeaveGroupLogic(context.Background(), newSvc(g, m)).LeaveGroup(&groups.LeaveGroupRequest{GroupId: "g1", UserId: "owner"})
	wantCode(t, err, codes.PermissionDenied)
}

// IsMember（媒体下载授权 §4 群聊校验）：active 成员 true、left/非成员 false。
func TestIsMember(t *testing.T) {
	g := &fakeGroupsModel{}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{
		"g1|active": member("g1", "active", model.MemberRoleMember, model.MemberStatusActive),
		"g1|left":   member("g1", "left", model.MemberRoleMember, model.MemberStatusLeft),
	}}
	l := func() *IsMemberLogic { return NewIsMemberLogic(context.Background(), newSvc(g, m)) }

	if resp, err := l().IsMember(&groups.IsMemberRequest{GroupId: "g1", UserId: "active"}); err != nil || !resp.GetIsMember() {
		t.Fatalf("active member: resp=%v err=%v", resp, err)
	}
	if resp, err := l().IsMember(&groups.IsMemberRequest{GroupId: "g1", UserId: "left"}); err != nil || resp.GetIsMember() {
		t.Fatalf("left member should not be a member: resp=%v err=%v", resp, err)
	}
	if resp, err := l().IsMember(&groups.IsMemberRequest{GroupId: "g1", UserId: "stranger"}); err != nil || resp.GetIsMember() {
		t.Fatalf("non-member should be false: resp=%v err=%v", resp, err)
	}
	// 缺 user_id → InvalidArgument。
	if _, err := l().IsMember(&groups.IsMemberRequest{GroupId: "g1"}); err == nil {
		t.Fatal("missing user_id should fail")
	}
}

// --- public_id（issue #704）---

func TestCreateGroupMintsPublicID(t *testing.T) {
	ctx := context.Background()
	g := &fakeGroupsModel{groups: map[string]*model.Groups{}}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{}, active: map[string][]*model.GroupMembers{}}
	dir := newFakeDirectory()
	dir.addAccount("creator", humOwner)
	dir.addAccount("u2", humU2)

	resp, err := NewCreateGroupLogic(ctx, newSvc(g, m, dir)).CreateGroup(&groups.CreateGroupRequest{
		CreatorUserId: humOwner,
		Name:          "G",
		MemberUserIds: []string{humU2},
	})
	if err != nil {
		t.Fatalf("CreateGroup returned error: %v", err)
	}

	publicID := resp.GetGroup().GetPublicGroupId()
	if err := publicid.Validate(publicID); err != nil {
		t.Fatalf("public_group_id %q is not a public id: %v", publicID, err)
	}
	if kind, err := publicid.Parse(publicID); err != nil || kind != publicid.KindGrp {
		t.Fatalf("public_group_id %q kind = %v err = %v, want grp", publicID, kind, err)
	}
	internalID := resp.GetGroup().GetGroupId()
	row := g.groups[internalID]
	if row == nil {
		t.Fatalf("group %q was not inserted", internalID)
	}
	if row.PublicId != publicID {
		t.Fatalf("stored public_id = %q, want %q", row.PublicId, publicID)
	}
	// 入参 hum_... 在落库前已解析为内部 id。
	if row.CreatorAccountId != "creator" {
		t.Fatalf("creator = %q, want internal account id", row.CreatorAccountId)
	}
}

func TestGetGroupResolvesPublicGroupID(t *testing.T) {
	ctx := context.Background()
	g := &fakeGroupsModel{groups: map[string]*model.Groups{
		"g1": {GroupId: "g1", PublicId: grpPublic, Name: "G", CreatorAccountId: "owner"},
	}}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{
		"g1|owner": member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive),
	}}
	dir := newFakeDirectory()
	dir.addGroup("g1", grpPublic)
	dir.addAccount("owner", humOwner)

	resp, err := NewGetGroupLogic(ctx, newSvc(g, m, dir)).GetGroup(&groups.GetGroupRequest{
		GroupId:         grpPublic,
		RequesterUserId: humOwner,
	})
	if err != nil {
		t.Fatalf("GetGroup returned error: %v", err)
	}
	if resp.GetGroup().GetGroupId() != "g1" {
		t.Fatalf("internal group_id = %q, want g1", resp.GetGroup().GetGroupId())
	}
	if resp.GetGroup().GetPublicGroupId() != grpPublic {
		t.Fatalf("public_group_id = %q, want %q", resp.GetGroup().GetPublicGroupId(), grpPublic)
	}
	if resp.GetGroup().GetCurrentUserRole() != "owner" {
		t.Fatalf("current_user_role = %q, want owner", resp.GetGroup().GetCurrentUserRole())
	}

	// 未知 grp_... -> NotFound（旧数字 id 仍走原有 FindOne 语义）。
	_, err = NewGetGroupLogic(ctx, newSvc(g, m, dir)).GetGroup(&groups.GetGroupRequest{GroupId: "grp_00000000000000000000ZZ"})
	wantCode(t, err, codes.NotFound)
}

func TestListMembersFillsPublicIDs(t *testing.T) {
	ctx := context.Background()
	g := &fakeGroupsModel{groups: map[string]*model.Groups{
		"g1": {GroupId: "g1", PublicId: grpPublic, Name: "G", CreatorAccountId: "owner"},
	}}
	m := &fakeMembersModel{
		byKey: map[string]*model.GroupMembers{
			"g1|owner": member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive),
			"g1|u2":    member("g1", "u2", model.MemberRoleMember, model.MemberStatusActive),
		},
		active: map[string][]*model.GroupMembers{"g1": {
			member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive),
			member("g1", "u2", model.MemberRoleMember, model.MemberStatusActive),
		}},
	}
	dir := newFakeDirectory()
	dir.addGroup("g1", grpPublic)
	dir.addAccount("owner", humOwner)
	dir.addAccount("u2", humU2)

	resp, err := NewListMembersLogic(ctx, newSvc(g, m, dir)).ListMembers(&groups.ListMembersRequest{
		GroupId:         grpPublic,
		RequesterUserId: humOwner,
	})
	if err != nil {
		t.Fatalf("ListMembers returned error: %v", err)
	}
	if resp.GetGroupId() != "g1" {
		t.Fatalf("list group_id = %q, want internal g1", resp.GetGroupId())
	}

	byUserID := map[string]*groups.GroupMember{}
	for _, item := range resp.GetMembers() {
		byUserID[item.GetUserId()] = item
	}
	owner := byUserID["owner"]
	if owner == nil {
		t.Fatalf("owner missing from %#v", resp.GetMembers())
	}
	if owner.GetGroupId() != "g1" || owner.GetPublicGroupId() != grpPublic {
		t.Fatalf("owner group ids = %q/%q", owner.GetGroupId(), owner.GetPublicGroupId())
	}
	if owner.GetUserId() != "owner" || owner.GetPublicUserId() != humOwner {
		t.Fatalf("owner user ids = %q/%q", owner.GetUserId(), owner.GetPublicUserId())
	}
	if byUserID["u2"].GetPublicUserId() != humU2 {
		t.Fatalf("u2 public_user_id = %q, want %q", byUserID["u2"].GetPublicUserId(), humU2)
	}
}

func TestAddMemberAcceptsPublicRefs(t *testing.T) {
	ctx := context.Background()
	g := &fakeGroupsModel{groups: map[string]*model.Groups{
		"g1": {GroupId: "g1", PublicId: grpPublic, Name: "G", CreatorAccountId: "owner"},
	}}
	m := &fakeMembersModel{
		byKey: map[string]*model.GroupMembers{
			"g1|owner": member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive),
		},
		active: map[string][]*model.GroupMembers{"g1": {
			member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive),
		}},
	}
	dir := newFakeDirectory()
	dir.addGroup("g1", grpPublic)
	dir.addAccount("owner", humOwner)
	dir.addAccount("u2", humU2)

	resp, err := NewAddMemberLogic(ctx, newSvc(g, m, dir)).AddMember(&groups.AddMemberRequest{
		GroupId:        grpPublic,
		OperatorUserId: humOwner,
		UserId:         humU2,
	})
	if err != nil {
		t.Fatalf("AddMember returned error: %v", err)
	}
	if resp.GetMember().GetUserId() != "u2" || resp.GetMember().GetPublicUserId() != humU2 {
		t.Fatalf("member ids = %q/%q", resp.GetMember().GetUserId(), resp.GetMember().GetPublicUserId())
	}
	if resp.GetMember().GetPublicGroupId() != grpPublic {
		t.Fatalf("public_group_id = %q, want %q", resp.GetMember().GetPublicGroupId(), grpPublic)
	}
}

// IsMember 是授权谓词：未知 grp_.../hum_... 按“非成员”返回 false，不把
// 解析失败升级成 RPC 错误（与群不存在返回 false 的既有语义一致）。
func TestIsMemberUnknownPublicRefsReturnFalse(t *testing.T) {
	ctx := context.Background()
	dir := newFakeDirectory()
	svcCtx := newSvc(&fakeGroupsModel{}, &fakeMembersModel{}, dir)

	resp, err := NewIsMemberLogic(ctx, svcCtx).IsMember(&groups.IsMemberRequest{
		GroupId: "grp_00000000000000000000ZZ",
		UserId:  humOwner,
	})
	if err != nil {
		t.Fatalf("unknown public group should not error: %v", err)
	}
	if resp.GetIsMember() {
		t.Fatal("unknown public group must not be a member")
	}

	resp, err = NewIsMemberLogic(ctx, svcCtx).IsMember(&groups.IsMemberRequest{
		GroupId: "g1",
		UserId:  "hum_00000000000000000000ZZ",
	})
	if err != nil {
		t.Fatalf("unknown public user should not error: %v", err)
	}
	if resp.GetIsMember() {
		t.Fatal("unknown public user must not be a member")
	}
}

// --- 组织群（issue #704）：org_id 非空时只有组织 active 成员可创建/加入 ---

type fakeOrgDirectory struct {
	resolved map[string]publicidpg.Resolved // ref -> resolved
	members  map[string]bool                // "orgID|accountID" -> active
}

func (f *fakeOrgDirectory) Organization(_ context.Context, ref string) (publicidpg.Resolved, error) {
	if resolved, ok := f.resolved[ref]; ok {
		return resolved, nil
	}
	return publicidpg.Resolved{}, sqlx.ErrNotFound
}

func (f *fakeOrgDirectory) OrganizationMember(_ context.Context, orgInternal, accountInternal string) (bool, error) {
	return f.members[orgInternal+"|"+accountInternal], nil
}

func (f *fakeOrgDirectory) OrganizationPublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range internalIDs {
		if resolved, ok := f.resolved[id]; ok {
			out[id] = resolved.Public
		}
	}
	return out, nil
}

func newFakeOrgDirectory(orgInternal, orgPublic string, memberIDs ...string) *fakeOrgDirectory {
	f := &fakeOrgDirectory{resolved: map[string]publicidpg.Resolved{}, members: map[string]bool{}}
	resolved := publicidpg.Resolved{Internal: orgInternal, Public: orgPublic}
	f.resolved[orgInternal] = resolved
	f.resolved[orgPublic] = resolved
	for _, id := range memberIDs {
		f.members[orgInternal+"|"+id] = true
	}
	return f
}

func TestCreateOrganizationGroupRequiresOrganizationMembership(t *testing.T) {
	ctx := context.Background()
	g := &fakeGroupsModel{groups: map[string]*model.Groups{}}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{}, active: map[string][]*model.GroupMembers{}}
	dir := newFakeDirectory()
	dir.addAccount("creator", humOwner)
	dir.addAccount("outsider", humU2)
	svcCtx := newSvc(g, m, dir)
	// org_ 公共 id -> 内部 500；只有 creator 是该组织成员。
	svcCtx.Organizations = newFakeOrgDirectory("500", "org_0000000000000000000001", "creator")

	// 初始成员不是组织成员 -> 拒绝。
	_, err := NewCreateGroupLogic(ctx, svcCtx).CreateGroup(&groups.CreateGroupRequest{
		CreatorUserId: humOwner,
		Name:          "org group",
		OrgId:         "org_0000000000000000000001",
		MemberUserIds: []string{humU2},
	})
	wantCode(t, err, codes.PermissionDenied)

	// 只有组织内 creator -> 成功，且组带 org_id。
	resp, err := NewCreateGroupLogic(ctx, svcCtx).CreateGroup(&groups.CreateGroupRequest{
		CreatorUserId: humOwner,
		Name:          "org group",
		OrgId:         "500",
	})
	if err != nil {
		t.Fatalf("create org group: %v", err)
	}
	if resp.GetGroup().GetOrgId() != "500" {
		t.Fatalf("group org_id = %q, want 500", resp.GetGroup().GetOrgId())
	}
	if resp.GetGroup().GetPublicOrgId() != "org_0000000000000000000001" {
		t.Fatalf("group public_org_id = %q", resp.GetGroup().GetPublicOrgId())
	}
	row := g.groups[resp.GetGroup().GetGroupId()]
	if row == nil || !row.OrgId.Valid || row.OrgId.Int64 != 500 {
		t.Fatalf("stored group org_id = %+v, want 500", row)
	}
}

func TestJoinOrganizationGroupRequiresOrganizationMembership(t *testing.T) {
	ctx := context.Background()
	g := &fakeGroupsModel{groups: map[string]*model.Groups{
		"g1": {GroupId: "g1", Name: "org group", CreatorAccountId: "owner", OrgId: sql.NullInt64{Int64: 500, Valid: true}},
	}}
	m := &fakeMembersModel{byKey: map[string]*model.GroupMembers{
		"g1|owner": member("g1", "owner", model.MemberRoleOwner, model.MemberStatusActive),
	}}
	svcCtx := newSvc(g, m)
	svcCtx.Organizations = newFakeOrgDirectory("500", "org_0000000000000000000001", "owner", "insider")

	// 非组织成员不能加入组织群。
	_, err := NewJoinGroupLogic(ctx, svcCtx).JoinGroup(&groups.JoinGroupRequest{GroupId: "g1", UserId: "outsider"})
	wantCode(t, err, codes.PermissionDenied)

	// 组织成员可以加入。
	if _, err := NewJoinGroupLogic(ctx, svcCtx).JoinGroup(&groups.JoinGroupRequest{GroupId: "g1", UserId: "insider"}); err != nil {
		t.Fatalf("organization member should join org group: %v", err)
	}
}
