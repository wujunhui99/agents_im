package logic

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// 固定公共 id（<prefix>_<22 base62>），便于断言而不依赖随机生成。
const (
	humAlice = "hum_00000000000000000000AA"
	humBob   = "hum_00000000000000000000BB"
)

// --- fake directory（public_id <-> 内部 account_id）---

type fakeDirectory struct {
	byRef map[string]publicidpg.Resolved
	// ownerOf maps internal agent account id -> internal human owner id.
	ownerOf map[string]string
	// orgConnected stores unordered pairs of internal agent ids derived as
	// automatic friends through organization auto-connect.
	orgConnected map[string]bool
	// requiresApproval stores "requester|target" internal refs that require
	// target owner approval for a cross-owner Agent friend request.
	requiresApproval map[string]bool
}

func newFakeDirectory() *fakeDirectory {
	return &fakeDirectory{
		byRef:            map[string]publicidpg.Resolved{},
		ownerOf:          map[string]string{},
		orgConnected:     map[string]bool{},
		requiresApproval: map[string]bool{},
	}
}

func (f *fakeDirectory) setOrgAutoConnected(a, b string) {
	a = f.internalRef(a)
	b = f.internalRef(b)
	f.orgConnected[pairKey(a, b)] = true
	f.orgConnected[pairKey(b, a)] = true
}

func (f *fakeDirectory) setRequiresOwnerApproval(requester, target string) {
	a := f.internalRef(requester)
	b := f.internalRef(target)
	f.requiresApproval[pairKey(a, b)] = true
	f.requiresApproval[pairKey(b, a)] = true
}

func (f *fakeDirectory) RequiresOwnerApproval(_ context.Context, requesterRef, targetRef string) (bool, error) {
	return f.requiresApproval[pairKey(f.internalRef(requesterRef), f.internalRef(targetRef))], nil
}

func (f *fakeDirectory) AreOrgAutoConnectedAgents(_ context.Context, refA, refB string) (bool, error) {
	a := f.internalRef(refA)
	b := f.internalRef(refB)
	if a == b {
		return false, nil
	}
	return f.orgConnected[pairKey(a, b)], nil
}

func (f *fakeDirectory) OrgAutoConnectedAgentIDs(_ context.Context, ref string) ([]string, error) {
	self := f.internalRef(ref)
	seen := map[string]struct{}{}
	var out []string
	for key, connected := range f.orgConnected {
		if !connected {
			continue
		}
		parts := strings.SplitN(key, "|", 2)
		if len(parts) != 2 || parts[0] != self || parts[1] == self {
			continue
		}
		if _, dup := seen[parts[1]]; dup {
			continue
		}
		seen[parts[1]] = struct{}{}
		out = append(out, parts[1])
	}
	sort.Strings(out)
	return out, nil
}

func (f *fakeDirectory) addAccount(internal, public string) {
	resolved := publicidpg.Resolved{Internal: internal, Public: public}
	f.byRef[internal] = resolved
	f.byRef[public] = resolved
}

func (f *fakeDirectory) setOwner(agentInternal, ownerInternal string) {
	f.ownerOf[agentInternal] = ownerInternal
}

func (f *fakeDirectory) internalRef(ref string) string {
	if resolved, ok := f.byRef[ref]; ok && resolved.Internal != "" {
		return resolved.Internal
	}
	return ref
}

func (f *fakeDirectory) AgentsShareOwner(_ context.Context, refA, refB string) (bool, error) {
	a := f.internalRef(refA)
	b := f.internalRef(refB)
	if a == b {
		return false, nil
	}
	ownerA, okA := f.ownerOf[a]
	ownerB, okB := f.ownerOf[b]
	return okA && okB && ownerA == ownerB, nil
}

func (f *fakeDirectory) OwnedSiblingAgents(_ context.Context, ref string) ([]string, error) {
	self := f.internalRef(ref)
	owner, ok := f.ownerOf[self]
	if !ok {
		return nil, nil
	}
	var out []string
	for agent, agentOwner := range f.ownerOf {
		if agentOwner == owner && agent != self {
			out = append(out, agent)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (f *fakeDirectory) Account(_ context.Context, ref string) (publicidpg.Resolved, error) {
	if resolved, ok := f.byRef[ref]; ok {
		return resolved, nil
	}
	return publicidpg.Resolved{}, sqlx.ErrNotFound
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

// --- fake model（仅实现被测路径用到的方法，内嵌接口兜底其余）---

type fakeFriendshipsModel struct {
	model.FriendshipsModel
	rows map[string]*model.Friendships // account|friend -> row
}

func newFakeModel() *fakeFriendshipsModel {
	return &fakeFriendshipsModel{rows: map[string]*model.Friendships{}}
}

func pairKey(accountID, friendID string) string { return accountID + "|" + friendID }

func (f *fakeFriendshipsModel) WithSession(sqlx.Session) model.FriendshipsModel { return f }

func (f *fakeFriendshipsModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return fn(ctx, nil)
}

func (f *fakeFriendshipsModel) clone(accountID, friendID string) (*model.Friendships, bool) {
	if r, ok := f.rows[pairKey(accountID, friendID)]; ok {
		c := *r
		return &c, true
	}
	return nil, false
}

func (f *fakeFriendshipsModel) FindPairForUpdate(_ context.Context, accountID, friendID string) (*model.Friendships, error) {
	if c, ok := f.clone(accountID, friendID); ok {
		return c, nil
	}
	return nil, model.ErrNotFound
}

func (f *fakeFriendshipsModel) FindOneByAccountIdFriendAccountId(ctx context.Context, accountID, friendID string) (*model.Friendships, error) {
	return f.FindPairForUpdate(ctx, accountID, friendID)
}

func (f *fakeFriendshipsModel) UpsertStatus(_ context.Context, accountID, friendID string, statusVal int64) (*model.Friendships, error) {
	now := time.Now()
	row := &model.Friendships{AccountId: accountID, FriendAccountId: friendID, Status: statusVal, CreatedAt: now, UpdatedAt: now}
	f.rows[pairKey(accountID, friendID)] = row
	c := *row
	return &c, nil
}

func (f *fakeFriendshipsModel) ListByAccountStatus(_ context.Context, accountID string, statusVal int64) ([]*model.Friendships, error) {
	var out []*model.Friendships
	for _, r := range f.rows {
		if r.AccountId == accountID && r.Status == statusVal {
			c := *r
			out = append(out, &c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FriendAccountId < out[j].FriendAccountId })
	return out, nil
}

func (f *fakeFriendshipsModel) ListByFriendStatus(_ context.Context, friendID string, statusVal int64) ([]*model.Friendships, error) {
	var out []*model.Friendships
	for _, r := range f.rows {
		if r.FriendAccountId == friendID && r.Status == statusVal {
			c := *r
			out = append(out, &c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountId < out[j].AccountId })
	return out, nil
}

func (f *fakeFriendshipsModel) MarkAcceptedDeleted(_ context.Context, accountID, friendID string) (*model.Friendships, error) {
	if r, ok := f.rows[pairKey(accountID, friendID)]; ok && r.Status == model.FriendshipStatusAccepted {
		r.Status = model.FriendshipStatusDeleted
		c := *r
		return &c, nil
	}
	return nil, model.ErrNotFound
}

func (f *fakeFriendshipsModel) MarkAcceptedDeletedSilent(_ context.Context, accountID, friendID string) error {
	if r, ok := f.rows[pairKey(accountID, friendID)]; ok && r.Status == model.FriendshipStatusAccepted {
		r.Status = model.FriendshipStatusDeleted
	}
	return nil
}

func newSvc(m model.FriendshipsModel, dirs ...svc.Directory) *svc.ServiceContext {
	svcCtx := &svc.ServiceContext{FriendshipModel: m}
	if len(dirs) > 0 {
		svcCtx.Directory = dirs[0]
		if ownership, ok := dirs[0].(svc.OwnershipDirectory); ok {
			svcCtx.Ownership = ownership
		}
	}
	return svcCtx
}

func codeOf(t *testing.T, err error) codes.Code {
	t.Helper()
	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("error is not a grpc status: %v", err)
	}
	return st.Code()
}

func TestAddFriendCreatesPendingRequest(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	resp, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "bob"})
	if err != nil {
		t.Fatalf("AddFriend returned error: %v", err)
	}
	if !resp.GetCreated() {
		t.Fatalf("Created = false, want true")
	}
	if resp.GetFriendship().GetStatus() != "pending" || resp.GetFriendship().GetIsFriend() {
		t.Fatalf("friendship = %#v, want pending / not friend", resp.GetFriendship())
	}
}

func TestAddFriendAcceptsPendingReverseRequest(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "bob"}); err != nil {
		t.Fatalf("first AddFriend returned error: %v", err)
	}
	accepted, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "bob", FriendId: "alice"})
	if err != nil {
		t.Fatalf("reverse AddFriend returned error: %v", err)
	}
	if accepted.GetFriendship().GetStatus() != "accepted" || !accepted.GetFriendship().GetIsFriend() {
		t.Fatalf("friendship = %#v, want accepted / is friend", accepted.GetFriendship())
	}

	aliceList, err := NewListFriendsLogic(ctx, svcCtx).ListFriends(&friends.ListFriendsRequest{UserId: "alice"})
	if err != nil {
		t.Fatalf("ListFriends(alice) error: %v", err)
	}
	if len(aliceList.GetFriends()) != 1 || aliceList.GetFriends()[0].GetFriendId() != "bob" {
		t.Fatalf("alice friends = %#v, want [bob]", aliceList.GetFriends())
	}
}

func TestListRequestsSeparatesIncomingAndOutgoing(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "bob"}); err != nil {
		t.Fatalf("AddFriend error: %v", err)
	}

	bobReq, err := NewListFriendRequestsLogic(ctx, svcCtx).ListFriendRequests(&friends.ListFriendRequestsRequest{UserId: "bob"})
	if err != nil {
		t.Fatalf("ListFriendRequests(bob) error: %v", err)
	}
	if len(bobReq.GetIncoming()) != 1 || bobReq.GetIncoming()[0].GetUserId() != "alice" || len(bobReq.GetOutgoing()) != 0 {
		t.Fatalf("bob requests incoming=%#v outgoing=%#v", bobReq.GetIncoming(), bobReq.GetOutgoing())
	}

	aliceReq, err := NewListFriendRequestsLogic(ctx, svcCtx).ListFriendRequests(&friends.ListFriendRequestsRequest{UserId: "alice"})
	if err != nil {
		t.Fatalf("ListFriendRequests(alice) error: %v", err)
	}
	if len(aliceReq.GetOutgoing()) != 1 || aliceReq.GetOutgoing()[0].GetFriendId() != "bob" || len(aliceReq.GetIncoming()) != 0 {
		t.Fatalf("alice requests incoming=%#v outgoing=%#v", aliceReq.GetIncoming(), aliceReq.GetOutgoing())
	}
}

func TestAcceptFriendRequestAcceptsBothDirections(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "bob"}); err != nil {
		t.Fatalf("AddFriend error: %v", err)
	}
	accepted, err := NewAcceptFriendRequestLogic(ctx, svcCtx).AcceptFriendRequest(&friends.FriendRequestDecisionRequest{UserId: "bob", FriendId: "alice"})
	if err != nil {
		t.Fatalf("AcceptFriendRequest error: %v", err)
	}
	if accepted.GetFriendship().GetStatus() != "accepted" || !accepted.GetUpdated() {
		t.Fatalf("accepted = %#v", accepted)
	}
	bobList, err := NewListFriendsLogic(ctx, svcCtx).ListFriends(&friends.ListFriendsRequest{UserId: "bob"})
	if err != nil {
		t.Fatalf("ListFriends(bob) error: %v", err)
	}
	if len(bobList.GetFriends()) != 1 || bobList.GetFriends()[0].GetFriendId() != "alice" {
		t.Fatalf("bob friends = %#v, want [alice]", bobList.GetFriends())
	}
}

func TestAcceptFriendRequestMissingReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	_, err := NewAcceptFriendRequestLogic(ctx, svcCtx).AcceptFriendRequest(&friends.FriendRequestDecisionRequest{UserId: "bob", FriendId: "alice"})
	if err == nil || codeOf(t, err) != codes.NotFound {
		t.Fatalf("err = %v, want NotFound", err)
	}
}

func TestRejectFriendRequestRemovesFromPending(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "bob"}); err != nil {
		t.Fatalf("AddFriend error: %v", err)
	}
	rejected, err := NewRejectFriendRequestLogic(ctx, svcCtx).RejectFriendRequest(&friends.FriendRequestDecisionRequest{UserId: "bob", FriendId: "alice"})
	if err != nil {
		t.Fatalf("RejectFriendRequest error: %v", err)
	}
	if rejected.GetFriendship().GetStatus() != "rejected" || rejected.GetFriendship().GetIsFriend() {
		t.Fatalf("rejected = %#v", rejected.GetFriendship())
	}
	bobReq, err := NewListFriendRequestsLogic(ctx, svcCtx).ListFriendRequests(&friends.ListFriendRequestsRequest{UserId: "bob"})
	if err != nil {
		t.Fatalf("ListFriendRequests(bob) error: %v", err)
	}
	if len(bobReq.GetIncoming()) != 0 || len(bobReq.GetOutgoing()) != 0 {
		t.Fatalf("bob requests not empty: %#v / %#v", bobReq.GetIncoming(), bobReq.GetOutgoing())
	}
}

func TestDeleteFriendRequiresAcceptedFriendship(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	_, err := NewDeleteFriendLogic(ctx, svcCtx).DeleteFriend(&friends.DeleteFriendRequest{UserId: "alice", FriendId: "bob"})
	if err == nil || codeOf(t, err) != codes.NotFound {
		t.Fatalf("err = %v, want NotFound", err)
	}

	// 建立 accepted 后删除成功，反向也被置 deleted。
	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "bob"}); err != nil {
		t.Fatalf("AddFriend error: %v", err)
	}
	if _, err := NewAcceptFriendRequestLogic(ctx, svcCtx).AcceptFriendRequest(&friends.FriendRequestDecisionRequest{UserId: "bob", FriendId: "alice"}); err != nil {
		t.Fatalf("AcceptFriendRequest error: %v", err)
	}
	deleted, err := NewDeleteFriendLogic(ctx, svcCtx).DeleteFriend(&friends.DeleteFriendRequest{UserId: "alice", FriendId: "bob"})
	if err != nil {
		t.Fatalf("DeleteFriend error: %v", err)
	}
	if !deleted.GetDeleted() || deleted.GetFriendship().GetStatus() != "deleted" {
		t.Fatalf("deleted = %#v", deleted)
	}
}

func TestGetFriendshipReturnsNoneAndReversePending(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	none, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: "alice", FriendId: "bob"})
	if err != nil {
		t.Fatalf("GetFriendship error: %v", err)
	}
	if none.GetFriendship().GetStatus() != "none" {
		t.Fatalf("status = %q, want none", none.GetFriendship().GetStatus())
	}

	// alice 发请求后，bob 视角看到的是反向 pending。
	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "bob"}); err != nil {
		t.Fatalf("AddFriend error: %v", err)
	}
	reverse, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: "bob", FriendId: "alice"})
	if err != nil {
		t.Fatalf("GetFriendship error: %v", err)
	}
	if reverse.GetFriendship().GetStatus() != "pending" {
		t.Fatalf("status = %q, want pending", reverse.GetFriendship().GetStatus())
	}
}

func TestValidationRejectsBadPairs(t *testing.T) {
	ctx := context.Background()
	svcCtx := newSvc(newFakeModel())

	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "alice"}); err == nil || codeOf(t, err) != codes.InvalidArgument {
		t.Fatalf("same-id err = %v, want InvalidArgument", err)
	}
	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "", FriendId: "bob"}); err == nil || codeOf(t, err) != codes.InvalidArgument {
		t.Fatalf("empty user_id err = %v, want InvalidArgument", err)
	}
}

// --- public_id（issue #704）---

func TestAddFriendAcceptsPublicIDsAndFillsPublicFields(t *testing.T) {
	ctx := context.Background()
	fake := newFakeModel()
	dir := newFakeDirectory()
	dir.addAccount("alice", humAlice)
	dir.addAccount("bob", humBob)
	svcCtx := newSvc(fake, dir)

	resp, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: humAlice, FriendId: humBob})
	if err != nil {
		t.Fatalf("AddFriend returned error: %v", err)
	}
	got := resp.GetFriendship()
	if got.GetUserId() != "alice" || got.GetPublicUserId() != humAlice {
		t.Fatalf("user ids = %q/%q, want alice/%s", got.GetUserId(), got.GetPublicUserId(), humAlice)
	}
	if got.GetFriendId() != "bob" || got.GetPublicFriendId() != humBob {
		t.Fatalf("friend ids = %q/%q, want bob/%s", got.GetFriendId(), got.GetPublicFriendId(), humBob)
	}
	// hum_... 在落库前已解析为内部 account_id。
	if _, ok := fake.rows[pairKey("alice", "bob")]; !ok {
		t.Fatalf("friendship was not stored under internal ids: %v", fake.rows)
	}
}

func TestListFriendsResolvesPublicUserIDAndFillsPublicIDs(t *testing.T) {
	ctx := context.Background()
	fake := newFakeModel()
	dir := newFakeDirectory()
	dir.addAccount("alice", humAlice)
	dir.addAccount("bob", humBob)
	svcCtx := newSvc(fake, dir)

	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: "alice", FriendId: "bob"}); err != nil {
		t.Fatalf("AddFriend error: %v", err)
	}
	if _, err := NewAcceptFriendRequestLogic(ctx, svcCtx).AcceptFriendRequest(&friends.FriendRequestDecisionRequest{UserId: humBob, FriendId: humAlice}); err != nil {
		t.Fatalf("AcceptFriendRequest error: %v", err)
	}

	resp, err := NewListFriendsLogic(ctx, svcCtx).ListFriends(&friends.ListFriendsRequest{UserId: humAlice})
	if err != nil {
		t.Fatalf("ListFriends error: %v", err)
	}
	if len(resp.GetFriends()) != 1 {
		t.Fatalf("friends = %#v, want one", resp.GetFriends())
	}
	got := resp.GetFriends()[0]
	if got.GetUserId() != "alice" || got.GetPublicUserId() != humAlice {
		t.Fatalf("user ids = %q/%q", got.GetUserId(), got.GetPublicUserId())
	}
	if got.GetFriendId() != "bob" || got.GetPublicFriendId() != humBob {
		t.Fatalf("friend ids = %q/%q", got.GetFriendId(), got.GetPublicFriendId())
	}
}

func TestGetFriendshipNoneFillsPublicIDs(t *testing.T) {
	ctx := context.Background()
	dir := newFakeDirectory()
	dir.addAccount("alice", humAlice)
	dir.addAccount("bob", humBob)
	svcCtx := newSvc(newFakeModel(), dir)

	resp, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: humAlice, FriendId: humBob})
	if err != nil {
		t.Fatalf("GetFriendship error: %v", err)
	}
	got := resp.GetFriendship()
	if got.GetStatus() != "none" {
		t.Fatalf("status = %q, want none", got.GetStatus())
	}
	if got.GetPublicUserId() != humAlice || got.GetPublicFriendId() != humBob {
		t.Fatalf("public ids = %q/%q", got.GetPublicUserId(), got.GetPublicFriendId())
	}
	if got.GetUserId() != "alice" || got.GetFriendId() != "bob" {
		t.Fatalf("internal ids = %q/%q", got.GetUserId(), got.GetFriendId())
	}
}

func TestUnknownPublicUserReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	dir := newFakeDirectory()
	dir.addAccount("bob", humBob)
	svcCtx := newSvc(newFakeModel(), dir)

	_, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{
		UserId:   "hum_00000000000000000000ZZ",
		FriendId: humBob,
	})
	if err == nil || codeOf(t, err) != codes.NotFound {
		t.Fatalf("err = %v, want NotFound", err)
	}
}
