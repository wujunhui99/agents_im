package logic

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	friendsmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	momentmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// 「朋友动态」logic 单测：用 fake model/directory/friendships 覆盖发布校验、
// 可见性（public/friends/private）、删除权限、点赞幂等与评论校验，不碰真实数据库。

const (
	alice = "1001"
	bob   = "1002"
	carol = "1003"
	humA  = "hum_00000000000000000000AA"
	humB  = "hum_00000000000000000000BB"
	humC  = "hum_00000000000000000000CC"
	medA  = "med_00000000000000000000M1"
)

type fakeDirectory struct {
	accounts map[string]string // internal -> public
	media    map[string]string // internal(media) -> public
}

func newFakeDirectory() *fakeDirectory {
	return &fakeDirectory{
		accounts: map[string]string{alice: humA, bob: humB, carol: humC},
		media:    map[string]string{"9101": medA},
	}
}

func (f *fakeDirectory) Account(_ context.Context, ref string) (publicidpg.Resolved, error) {
	if public, ok := f.accounts[ref]; ok {
		return publicidpg.Resolved{Internal: ref, Public: public}, nil
	}
	return publicidpg.Resolved{}, sqlx.ErrNotFound
}

func (f *fakeDirectory) Accounts(_ context.Context, refs []string) ([]publicidpg.Resolved, error) {
	out := make([]publicidpg.Resolved, 0, len(refs))
	for _, ref := range refs {
		if resolved, err := f.Account(context.Background(), ref); err == nil {
			out = append(out, resolved)
		}
	}
	return out, nil
}

func (f *fakeDirectory) AccountPublicIDs(_ context.Context, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		if public := f.accounts[id]; public != "" {
			out[id] = public
		}
	}
	return out, nil
}

func (f *fakeDirectory) Media(_ context.Context, ref string) (publicidpg.Resolved, error) {
	for internal, public := range f.media {
		if ref == internal || ref == public {
			return publicidpg.Resolved{Internal: internal, Public: public}, nil
		}
	}
	return publicidpg.Resolved{}, sqlx.ErrNotFound
}

func (f *fakeDirectory) MediaPublicIDs(_ context.Context, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		if public := f.media[id]; public != "" {
			out[id] = public
		}
	}
	return out, nil
}

type fakeFriendships struct {
	friendsmodel.FriendshipsModel
	accepted map[string][]string
}

func (f *fakeFriendships) ListByAccountStatus(_ context.Context, accountID string, status int64) ([]*friendsmodel.Friendships, error) {
	if status != friendsmodel.FriendshipStatusAccepted {
		return nil, nil
	}
	rows := make([]*friendsmodel.Friendships, 0, len(f.accepted[accountID]))
	for _, friendID := range f.accepted[accountID] {
		rows = append(rows, &friendsmodel.Friendships{AccountId: accountID, FriendAccountId: friendID, Status: status})
	}
	return rows, nil
}

func (f *fakeFriendships) ListByFriendStatus(_ context.Context, friendID string, status int64) ([]*friendsmodel.Friendships, error) {
	if status != friendsmodel.FriendshipStatusAccepted {
		return nil, nil
	}
	var rows []*friendsmodel.Friendships
	for accountID, friends := range f.accepted {
		for _, id := range friends {
			if id == friendID {
				rows = append(rows, &friendsmodel.Friendships{AccountId: accountID, FriendAccountId: friendID, Status: status})
			}
		}
	}
	return rows, nil
}

type fakeMomentsModel struct {
	momentmodel.MomentsModel
	moments  map[int64]*momentmodel.Moment
	media    map[int64][]*momentmodel.MomentMedia
	comments map[int64][]*momentmodel.MomentComment
	likes    map[int64]map[string]struct{}
	seq      int64
}

func newFakeMomentsModel() *fakeMomentsModel {
	return &fakeMomentsModel{
		moments:  map[int64]*momentmodel.Moment{},
		media:    map[int64][]*momentmodel.MomentMedia{},
		comments: map[int64][]*momentmodel.MomentComment{},
		likes:    map[int64]map[string]struct{}{},
	}
}

func (f *fakeMomentsModel) WithSession(sqlx.Session) momentmodel.MomentsModel { return f }

func (f *fakeMomentsModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return fn(ctx, nil)
}

func (f *fakeMomentsModel) CreateMoment(_ context.Context, authorID, content string, visibility int64, mediaIDs []int64) (*momentmodel.Moment, error) {
	f.seq++
	row := &momentmodel.Moment{
		Id:         f.seq,
		PublicId:   "mom_00000000000000000000" + strconv.FormatInt(f.seq, 10),
		AuthorId:   authorID,
		Content:    content,
		Visibility: visibility,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	f.moments[row.Id] = row
	for position, mediaID := range mediaIDs {
		f.media[row.Id] = append(f.media[row.Id], &momentmodel.MomentMedia{MomentId: row.Id, MediaId: mediaID, Position: int64(position)})
	}
	return row, nil
}

func (f *fakeMomentsModel) ListFeed(_ context.Context, viewerID string, friendIDs []string, _ *momentmodel.FeedCursor, limit int) ([]*momentmodel.Moment, error) {
	friends := make(map[string]struct{}, len(friendIDs))
	for _, id := range friendIDs {
		friends[id] = struct{}{}
	}
	var out []*momentmodel.Moment
	for id := f.seq; id >= 1; id-- {
		row := f.moments[id]
		if row == nil {
			continue
		}
		// 与 model.ListFeed 的 SQL 语义一致：作者本人全部可见；非作者必须是
		// accepted 好友且动态为 public/friends。非好友的 public 不进入好友流。
		visible := row.AuthorId == viewerID
		if !visible {
			_, isFriend := friends[row.AuthorId]
			visible = isFriend && row.Visibility != momentmodel.VisibilityPrivate
		}
		if visible {
			out = append(out, row)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeMomentsModel) FindByPublicID(_ context.Context, publicID string) (*momentmodel.Moment, error) {
	for _, row := range f.moments {
		if row.PublicId == publicID {
			copy := *row
			return &copy, nil
		}
	}
	return nil, momentmodel.ErrNotFound
}

func (f *fakeMomentsModel) FindByID(_ context.Context, id int64) (*momentmodel.Moment, error) {
	if row, ok := f.moments[id]; ok {
		copy := *row
		return &copy, nil
	}
	return nil, momentmodel.ErrNotFound
}

func (f *fakeMomentsModel) SoftDelete(_ context.Context, id int64) (bool, error) {
	if _, ok := f.moments[id]; !ok {
		return false, nil
	}
	delete(f.moments, id)
	return true, nil
}

func (f *fakeMomentsModel) ListMedia(_ context.Context, ids []int64) ([]*momentmodel.MomentMedia, error) {
	var out []*momentmodel.MomentMedia
	for _, id := range ids {
		out = append(out, f.media[id]...)
	}
	return out, nil
}

func (f *fakeMomentsModel) ListComments(_ context.Context, ids []int64, _ int) ([]*momentmodel.MomentComment, error) {
	var out []*momentmodel.MomentComment
	for _, id := range ids {
		out = append(out, f.comments[id]...)
	}
	return out, nil
}

func (f *fakeMomentsModel) LikeCounts(_ context.Context, ids []int64) (map[int64]int32, error) {
	out := make(map[int64]int32, len(ids))
	for _, id := range ids {
		out[id] = int32(len(f.likes[id]))
	}
	return out, nil
}

func (f *fakeMomentsModel) CommentCounts(_ context.Context, ids []int64) (map[int64]int32, error) {
	out := make(map[int64]int32, len(ids))
	for _, id := range ids {
		out[id] = int32(len(f.comments[id]))
	}
	return out, nil
}

func (f *fakeMomentsModel) LikedBy(_ context.Context, ids []int64, viewer string) (map[int64]bool, error) {
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		_, out[id] = f.likes[id][viewer]
	}
	return out, nil
}

func (f *fakeMomentsModel) Like(_ context.Context, momentID int64, accountID string) (int32, error) {
	if f.likes[momentID] == nil {
		f.likes[momentID] = map[string]struct{}{}
	}
	f.likes[momentID][accountID] = struct{}{}
	return int32(len(f.likes[momentID])), nil
}

func (f *fakeMomentsModel) Unlike(_ context.Context, momentID int64, accountID string) (int32, error) {
	delete(f.likes[momentID], accountID)
	return int32(len(f.likes[momentID])), nil
}

func (f *fakeMomentsModel) CreateComment(_ context.Context, momentID int64, authorID, content string) (*momentmodel.MomentComment, int32, error) {
	comment := &momentmodel.MomentComment{
		Id:        int64(len(f.comments[momentID]) + 1),
		PublicId:  "mcm_00000000000000000000" + strconv.FormatInt(int64(len(f.comments[momentID])+1), 10),
		MomentId:  momentID,
		AuthorId:  authorID,
		Content:   content,
		CreatedAt: time.Now().UTC(),
	}
	f.comments[momentID] = append(f.comments[momentID], comment)
	return comment, int32(len(f.comments[momentID])), nil
}

func newTestSvc(model *fakeMomentsModel, friends *fakeFriendships) *svc.ServiceContext {
	return &svc.ServiceContext{
		MomentModel:     model,
		FriendshipModel: friends,
		Directory:       newFakeDirectory(),
	}
}

func assertCode(t *testing.T, err error, want codes.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with code %s, got nil", want)
	}
	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("expected grpc status, got %v", err)
	}
	if st.Code() != want {
		t.Fatalf("code = %s, want %s (message %q)", st.Code(), want, st.Message())
	}
}

func TestCreateMomentValidation(t *testing.T) {
	svcCtx := newTestSvc(newFakeMomentsModel(), &fakeFriendships{})
	ctx := context.Background()

	_, err := NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{ViewerId: alice})
	assertCode(t, err, codes.InvalidArgument)

	_, err = NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
		ViewerId: alice, Visibility: "everyone", Content: "hi",
	})
	assertCode(t, err, codes.InvalidArgument)

	_, err = NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
		ViewerId: alice, Content: "hi",
		MediaIds: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
	})
	assertCode(t, err, codes.InvalidArgument)

	_, err = NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
		ViewerId: alice, Content: strings.Repeat("x", maxContentRunes+1),
	})
	assertCode(t, err, codes.InvalidArgument)

	_, err = NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
		ViewerId: "", Content: "hi",
	})
	assertCode(t, err, codes.Unauthenticated)
}

func TestCreateMomentStoresMediaAndResolvesPublicIDs(t *testing.T) {
	model := newFakeMomentsModel()
	svcCtx := newTestSvc(model, &fakeFriendships{})
	resp, err := NewCreateMomentLogic(context.Background(), svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
		ViewerId:   alice,
		Content:    "  今天天气不错  ",
		Visibility: "friends",
		MediaIds:   []string{medA},
	})
	if err != nil {
		t.Fatalf("CreateMoment: %v", err)
	}
	moment := resp.GetMoment()
	if moment.GetContent() != "今天天气不错" {
		t.Fatalf("content = %q, want trimmed", moment.GetContent())
	}
	if moment.GetVisibility() != "friends" {
		t.Fatalf("visibility = %q", moment.GetVisibility())
	}
	if got := moment.GetMediaIds(); len(got) != 1 || got[0] != medA {
		t.Fatalf("media ids = %v, want [%s]", got, medA)
	}
	if moment.GetPublicAuthorId() != humA {
		t.Fatalf("public author = %q, want %q", moment.GetPublicAuthorId(), humA)
	}
	if moment.GetMomentId() == "" || !strings.HasPrefix(moment.GetMomentId(), "mom_") {
		t.Fatalf("moment id = %q, want mom_ public id", moment.GetMomentId())
	}
}

func TestGetMomentVisibility(t *testing.T) {
	model := newFakeMomentsModel()
	friends := &fakeFriendships{accepted: map[string][]string{alice: {bob}, bob: {alice}}}
	svcCtx := newTestSvc(model, friends)
	ctx := context.Background()

	create := func(viewer, visibility string) string {
		t.Helper()
		resp, err := NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
			ViewerId: viewer, Content: "hello", Visibility: visibility,
		})
		if err != nil {
			t.Fatalf("create %s: %v", visibility, err)
		}
		return resp.GetMoment().GetMomentId()
	}

	privateID := create(alice, "private")
	friendsID := create(alice, "friends")
	publicID := create(alice, "public")

	// 作者本人：三条都可见。
	for _, id := range []string{privateID, friendsID, publicID} {
		if _, err := NewGetMomentLogic(ctx, svcCtx).GetMoment(&momentspb.GetMomentRequest{ViewerId: alice, MomentId: id}); err != nil {
			t.Fatalf("author get %s: %v", id, err)
		}
	}

	// 好友：private 不可见，friends/public 可见。
	if _, err := NewGetMomentLogic(ctx, svcCtx).GetMoment(&momentspb.GetMomentRequest{ViewerId: bob, MomentId: privateID}); err == nil {
		t.Fatal("friend must not see private moment")
	} else {
		assertCode(t, err, codes.NotFound)
	}
	for _, id := range []string{friendsID, publicID} {
		if _, err := NewGetMomentLogic(ctx, svcCtx).GetMoment(&momentspb.GetMomentRequest{ViewerId: bob, MomentId: id}); err != nil {
			t.Fatalf("friend get %s: %v", id, err)
		}
	}

	// 非好友：只有 public 可见。
	if _, err := NewGetMomentLogic(ctx, svcCtx).GetMoment(&momentspb.GetMomentRequest{ViewerId: carol, MomentId: friendsID}); err == nil {
		t.Fatal("stranger must not see friends moment")
	} else {
		assertCode(t, err, codes.NotFound)
	}
	if _, err := NewGetMomentLogic(ctx, svcCtx).GetMoment(&momentspb.GetMomentRequest{ViewerId: carol, MomentId: publicID}); err != nil {
		t.Fatalf("stranger get public: %v", err)
	}
}

func TestListFeedOnlySelfAndFriends(t *testing.T) {
	model := newFakeMomentsModel()
	friends := &fakeFriendships{accepted: map[string][]string{alice: {bob}, bob: {alice}}}
	svcCtx := newTestSvc(model, friends)
	ctx := context.Background()

	create := func(viewer, visibility string) {
		t.Helper()
		if _, err := NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
			ViewerId: viewer, Content: "x", Visibility: visibility,
		}); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	create(bob, "public")    // 好友的 public -> 可见
	create(bob, "friends")   // 好友的 friends -> 可见
	create(bob, "private")   // 好友的 private -> 不可见
	create(alice, "private") // 自己的 private -> 可见
	create(carol, "public")  // 非好友的 public -> 不进入好友流

	resp, err := NewListFeedLogic(ctx, svcCtx).ListFeed(&momentspb.ListFeedRequest{ViewerId: alice, Limit: 20})
	if err != nil {
		t.Fatalf("ListFeed: %v", err)
	}
	if got := len(resp.GetMoments()); got != 3 {
		t.Fatalf("feed size = %d, want 3", got)
	}
	for _, item := range resp.GetMoments() {
		if item.GetAuthorId() == carol {
			t.Fatal("feed must not contain non-friend public moments")
		}
		if item.GetAuthorId() == bob && item.GetVisibility() == "private" {
			t.Fatal("feed must not contain friend private moments")
		}
	}
}

func TestDeleteMomentOnlyAuthor(t *testing.T) {
	model := newFakeMomentsModel()
	svcCtx := newTestSvc(model, &fakeFriendships{})
	ctx := context.Background()

	created, err := NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
		ViewerId: alice, Content: "delete me",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := created.GetMoment().GetMomentId()

	_, err = NewDeleteMomentLogic(ctx, svcCtx).DeleteMoment(&momentspb.DeleteMomentRequest{ViewerId: bob, MomentId: id})
	assertCode(t, err, codes.NotFound)

	resp, err := NewDeleteMomentLogic(ctx, svcCtx).DeleteMoment(&momentspb.DeleteMomentRequest{ViewerId: alice, MomentId: id})
	if err != nil {
		t.Fatalf("author delete: %v", err)
	}
	if !resp.GetDeleted() {
		t.Fatal("deleted = false, want true")
	}
	if _, err := NewGetMomentLogic(ctx, svcCtx).GetMoment(&momentspb.GetMomentRequest{ViewerId: alice, MomentId: id}); err == nil {
		t.Fatal("deleted moment must not be readable")
	}
}

func TestLikeIdempotentAndUnlike(t *testing.T) {
	model := newFakeMomentsModel()
	friends := &fakeFriendships{accepted: map[string][]string{alice: {bob}, bob: {alice}}}
	svcCtx := newTestSvc(model, friends)
	ctx := context.Background()

	created, err := NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
		ViewerId: alice, Content: "like me", Visibility: "friends",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := created.GetMoment().GetMomentId()

	first, err := NewLikeMomentLogic(ctx, svcCtx).LikeMoment(&momentspb.LikeMomentRequest{ViewerId: bob, MomentId: id})
	if err != nil {
		t.Fatalf("like: %v", err)
	}
	second, err := NewLikeMomentLogic(ctx, svcCtx).LikeMoment(&momentspb.LikeMomentRequest{ViewerId: bob, MomentId: id})
	if err != nil {
		t.Fatalf("like twice: %v", err)
	}
	if first.GetLikeCount() != 1 || second.GetLikeCount() != 1 || !second.GetLiked() {
		t.Fatalf("like counts = %d/%d, want 1/1", first.GetLikeCount(), second.GetLikeCount())
	}

	unliked, err := NewUnlikeMomentLogic(ctx, svcCtx).UnlikeMoment(&momentspb.UnlikeMomentRequest{ViewerId: bob, MomentId: id})
	if err != nil {
		t.Fatalf("unlike: %v", err)
	}
	if unliked.GetLikeCount() != 0 || unliked.GetLiked() {
		t.Fatalf("after unlike: count=%d liked=%v", unliked.GetLikeCount(), unliked.GetLiked())
	}

	// 非好友不能点赞 friends 动态。
	_, err = NewLikeMomentLogic(ctx, svcCtx).LikeMoment(&momentspb.LikeMomentRequest{ViewerId: carol, MomentId: id})
	assertCode(t, err, codes.NotFound)
}

func TestCreateCommentValidationAndCount(t *testing.T) {
	model := newFakeMomentsModel()
	friends := &fakeFriendships{accepted: map[string][]string{alice: {bob}, bob: {alice}}}
	svcCtx := newTestSvc(model, friends)
	ctx := context.Background()

	created, err := NewCreateMomentLogic(ctx, svcCtx).CreateMoment(&momentspb.CreateMomentRequest{
		ViewerId: alice, Content: "comment me", Visibility: "friends",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := created.GetMoment().GetMomentId()

	_, err = NewCreateCommentLogic(ctx, svcCtx).CreateComment(&momentspb.CreateCommentRequest{
		ViewerId: bob, MomentId: id, Content: "   ",
	})
	assertCode(t, err, codes.InvalidArgument)

	_, err = NewCreateCommentLogic(ctx, svcCtx).CreateComment(&momentspb.CreateCommentRequest{
		ViewerId: bob, MomentId: id, Content: strings.Repeat("评", maxCommentRunes+1),
	})
	assertCode(t, err, codes.InvalidArgument)

	resp, err := NewCreateCommentLogic(ctx, svcCtx).CreateComment(&momentspb.CreateCommentRequest{
		ViewerId: bob, MomentId: id, Content: "  好看  ",
	})
	if err != nil {
		t.Fatalf("comment: %v", err)
	}
	if resp.GetComment().GetContent() != "好看" || resp.GetCommentCount() != 1 {
		t.Fatalf("comment = %q count=%d", resp.GetComment().GetContent(), resp.GetCommentCount())
	}
	if resp.GetComment().GetPublicAuthorId() != humB {
		t.Fatalf("comment author = %q, want %q", resp.GetComment().GetPublicAuthorId(), humB)
	}

	// 非好友不能评论 friends 动态。
	_, err = NewCreateCommentLogic(ctx, svcCtx).CreateComment(&momentspb.CreateCommentRequest{
		ViewerId: carol, MomentId: id, Content: "hi",
	})
	assertCode(t, err, codes.NotFound)
}

func TestFeedCursorRoundTrip(t *testing.T) {
	row := &momentmodel.Moment{Id: 42, CreatedAt: time.Date(2026, 12, 7, 9, 8, 7, 123456000, time.UTC)}
	cursor := encodeFeedCursor(row)
	decoded, err := decodeFeedCursor(cursor)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Id != row.Id || !decoded.CreatedAt.Equal(row.CreatedAt) {
		t.Fatalf("decoded = %+v, want id=%d time=%v", decoded, row.Id, row.CreatedAt)
	}
	if _, err := decodeFeedCursor("not-base64!"); err == nil {
		t.Fatal("malformed cursor must fail")
	}
}
