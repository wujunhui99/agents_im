package moments

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentsclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"google.golang.org/grpc"
)

// 「朋友动态」BFF 单测：验证跨域聚合（作者资料 + 图片 URL）、can_delete 判定、
// 发布前图片归属校验与错误码映射。下游 rpc 全部用 fake 实现。

const (
	viewer   = "1001"
	friend   = "1002"
	humView  = "hum_00000000000000000000AA"
	humFrnd  = "hum_00000000000000000000BB"
	medPub   = "med_00000000000000000000M1"
	momPub   = "mom_0000000000000000000001"
	imageURL = "https://cos.example/moment.jpg"
)

type fakeMoments struct {
	momentsclient.Moments
	feed         *momentspb.ListFeedResponse
	created      *momentspb.CreateMomentResponse
	get          *momentspb.GetMomentResponse
	deleted      *momentspb.DeleteMomentResponse
	like         *momentspb.LikeMomentResponse
	unlike       *momentspb.UnlikeMomentResponse
	comment      *momentspb.CreateCommentResponse
	lastCreate   *momentspb.CreateMomentRequest
	lastListFeed *momentspb.ListFeedRequest
	lastComment  *momentspb.CreateCommentRequest
}

func (f *fakeMoments) ListFeed(_ context.Context, in *momentspb.ListFeedRequest, _ ...grpc.CallOption) (*momentspb.ListFeedResponse, error) {
	f.lastListFeed = in
	return f.feed, nil
}

func (f *fakeMoments) CreateMoment(_ context.Context, in *momentspb.CreateMomentRequest, _ ...grpc.CallOption) (*momentspb.CreateMomentResponse, error) {
	f.lastCreate = in
	return f.created, nil
}

func (f *fakeMoments) GetMoment(_ context.Context, _ *momentspb.GetMomentRequest, _ ...grpc.CallOption) (*momentspb.GetMomentResponse, error) {
	return f.get, nil
}

func (f *fakeMoments) DeleteMoment(_ context.Context, _ *momentspb.DeleteMomentRequest, _ ...grpc.CallOption) (*momentspb.DeleteMomentResponse, error) {
	return f.deleted, nil
}

func (f *fakeMoments) LikeMoment(_ context.Context, _ *momentspb.LikeMomentRequest, _ ...grpc.CallOption) (*momentspb.LikeMomentResponse, error) {
	return f.like, nil
}

func (f *fakeMoments) UnlikeMoment(_ context.Context, _ *momentspb.UnlikeMomentRequest, _ ...grpc.CallOption) (*momentspb.UnlikeMomentResponse, error) {
	return f.unlike, nil
}

func (f *fakeMoments) CreateComment(_ context.Context, in *momentspb.CreateCommentRequest, _ ...grpc.CallOption) (*momentspb.CreateCommentResponse, error) {
	f.lastComment = in
	return f.comment, nil
}

type fakeUsers struct {
	userclient.User
	users []*userpb.UserEntity
}

func (f *fakeUsers) GetUsersByIDs(_ context.Context, _ *userpb.GetUsersByIDsRequest, _ ...grpc.CallOption) (*userpb.GetUsersByIDsResponse, error) {
	return &userpb.GetUsersByIDsResponse{Users: f.users}, nil
}

type fakeMedia struct {
	mediaclient.Media
	media map[string]*mediaclient.MediaObject
	urls  map[string]string
}

func (f *fakeMedia) GetMedia(_ context.Context, in *mediaclient.GetMediaRequest, _ ...grpc.CallOption) (*mediaclient.MediaObject, error) {
	if meta, ok := f.media[in.GetMediaId()]; ok {
		return meta, nil
	}
	return nil, sqlx.ErrNotFound
}

func (f *fakeMedia) GetDownloadURLs(_ context.Context, in *mediaclient.GetDownloadURLsRequest, _ ...grpc.CallOption) (*mediaclient.GetDownloadURLsResponse, error) {
	resp := &mediaclient.GetDownloadURLsResponse{}
	for _, id := range in.GetMediaIds() {
		if url, ok := f.urls[id]; ok {
			resp.Urls = append(resp.Urls, &mediaclient.GetDownloadURLResponse{
				MediaId:       id,
				PublicMediaId: id,
				DownloadUrl:   url,
				ExpiresAt:     1893456000000,
			})
		}
	}
	return resp, nil
}

func testSvcCtx(moments *fakeMoments, users *fakeUsers, media *fakeMedia) *svc.ServiceContext {
	return &svc.ServiceContext{MomentsRPC: moments, UserRPC: users, ResourceRPC: media}
}

func testContext() context.Context {
	return context.WithValue(context.Background(), ctxuser.UserIDClaim, viewer)
}

func testMoment() *momentspb.Moment {
	return &momentspb.Moment{
		MomentId:       momPub,
		AuthorId:       viewer,
		PublicAuthorId: humView,
		Content:        "hello",
		Visibility:     "friends",
		MediaIds:       []string{medPub},
		LikeCount:      2,
		CommentCount:   1,
		LikedByMe:      true,
		CreatedAt:      "2026-12-07T09:00:00Z",
		UpdatedAt:      "2026-12-07T09:00:00Z",
		Comments: []*momentspb.MomentComment{{
			CommentId:      "mcm_0000000000000000000001",
			AuthorId:       friend,
			PublicAuthorId: humFrnd,
			Content:        "nice",
			CreatedAt:      "2026-12-07T09:01:00Z",
		}},
	}
}

func testUsers() *fakeUsers {
	return &fakeUsers{users: []*userpb.UserEntity{
		{UserId: viewer, PublicUserId: humView, DisplayName: "Alice", AvatarUrl: "https://cos.example/a.jpg", PublicAvatarMediaId: medPub},
		{UserId: friend, PublicUserId: humFrnd, DisplayName: "Bob"},
	}}
}

func TestListMomentsHydratesAuthorAndImages(t *testing.T) {
	fake := &fakeMoments{feed: &momentspb.ListFeedResponse{
		Moments:    []*momentspb.Moment{testMoment()},
		NextCursor: "next",
		HasMore:    true,
	}}
	media := &fakeMedia{urls: map[string]string{medPub: imageURL}}
	svcCtx := testSvcCtx(fake, testUsers(), media)

	resp, err := NewListMomentsLogic(testContext(), svcCtx).ListMoments(&types.ListMomentsReq{Limit: 20})
	if err != nil {
		t.Fatalf("ListMoments: %v", err)
	}
	if fake.lastListFeed.GetViewerId() != viewer {
		t.Fatalf("viewer id = %q, want %q", fake.lastListFeed.GetViewerId(), viewer)
	}
	moment := resp.Data.Moments[0]
	if moment.Author.DisplayName != "Alice" || moment.Author.AvatarURL != "https://cos.example/a.jpg" {
		t.Fatalf("author not hydrated: %+v", moment.Author)
	}
	if moment.Author.UserID != humView {
		t.Fatalf("author public id = %q", moment.Author.UserID)
	}
	if len(moment.Images) != 1 || moment.Images[0].URL != imageURL {
		t.Fatalf("image not hydrated: %+v", moment.Images)
	}
	if !moment.CanDelete {
		t.Fatal("author must be able to delete their own moment")
	}
	if len(moment.Comments) != 1 || moment.Comments[0].Author.DisplayName != "Bob" {
		t.Fatalf("comment author not hydrated: %+v", moment.Comments)
	}
	if !resp.Data.HasMore || resp.Data.NextCursor != "next" {
		t.Fatalf("pagination = %+v", resp.Data)
	}
}

func TestCreateMomentRejectsForeignMedia(t *testing.T) {
	fake := &fakeMoments{}
	media := &fakeMedia{media: map[string]*mediaclient.MediaObject{
		medPub: {MediaId: "1", PublicMediaId: medPub, OwnerUserId: friend, Status: "ready", Purpose: "message_image", ContentType: "image/jpeg"},
	}}
	svcCtx := testSvcCtx(fake, testUsers(), media)

	_, err := NewCreateMomentLogic(testContext(), svcCtx).CreateMoment(&types.CreateMomentReq{
		Content: "steal", MediaIDs: []string{medPub},
	})
	if err == nil {
		t.Fatal("expected forbidden for foreign media")
	}
	if fake.lastCreate != nil {
		t.Fatal("rpc must not be called when media validation fails")
	}
}

func TestCreateMomentPassesValidatedMedia(t *testing.T) {
	moment := testMoment()
	fake := &fakeMoments{created: &momentspb.CreateMomentResponse{Moment: moment}}
	media := &fakeMedia{
		media: map[string]*mediaclient.MediaObject{
			medPub: {MediaId: "1", PublicMediaId: medPub, OwnerUserId: viewer, Status: "ready", Purpose: "message_image", ContentType: "image/jpeg"},
		},
		urls: map[string]string{medPub: imageURL},
	}
	svcCtx := testSvcCtx(fake, testUsers(), media)

	resp, err := NewCreateMomentLogic(testContext(), svcCtx).CreateMoment(&types.CreateMomentReq{
		Content: "hi", Visibility: "friends", MediaIDs: []string{medPub},
	})
	if err != nil {
		t.Fatalf("CreateMoment: %v", err)
	}
	if fake.lastCreate.GetContent() != "hi" || fake.lastCreate.GetVisibility() != "friends" {
		t.Fatalf("request = %+v", fake.lastCreate)
	}
	if resp.Data.Moment.MomentID != momPub || len(resp.Data.Moment.Images) != 1 {
		t.Fatalf("response = %+v", resp.Data.Moment)
	}
}

func TestCanDeleteFalseForOtherAuthor(t *testing.T) {
	moment := testMoment()
	moment.AuthorId = friend
	moment.PublicAuthorId = humFrnd
	fake := &fakeMoments{feed: &momentspb.ListFeedResponse{Moments: []*momentspb.Moment{moment}}}
	svcCtx := testSvcCtx(fake, testUsers(), &fakeMedia{urls: map[string]string{medPub: imageURL}})

	resp, err := NewListMomentsLogic(testContext(), svcCtx).ListMoments(&types.ListMomentsReq{})
	if err != nil {
		t.Fatalf("ListMoments: %v", err)
	}
	if resp.Data.Moments[0].CanDelete {
		t.Fatal("non-author must not see delete entry")
	}
}

func TestCreateCommentHydratesAuthor(t *testing.T) {
	fake := &fakeMoments{comment: &momentspb.CreateCommentResponse{
		Comment: &momentspb.MomentComment{
			CommentId:      "mcm_0000000000000000000002",
			AuthorId:       viewer,
			PublicAuthorId: humView,
			Content:        "hi",
			CreatedAt:      "2026-12-07T09:02:00Z",
		},
		CommentCount: 3,
	}}
	svcCtx := testSvcCtx(fake, testUsers(), &fakeMedia{})

	resp, err := NewCreateCommentLogic(testContext(), svcCtx).CreateComment(&types.CreateCommentReq{
		MomentID: momPub, Content: "hi",
	})
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	if resp.Data.Comment.Author.DisplayName != "Alice" || resp.Data.CommentCount != 3 {
		t.Fatalf("response = %+v", resp.Data)
	}
	if fake.lastComment.GetMomentId() != momPub {
		t.Fatalf("moment id = %q", fake.lastComment.GetMomentId())
	}
}
