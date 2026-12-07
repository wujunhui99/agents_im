// Package momentsclient 是 api-gateway(BFF) 调用 social-rpc moments.v1 的薄客户端。
// 契约 pb 与 social-rpc 同仓（service/social/rpc/momentspb），不发布到 protocol 仓库。
package momentsclient

import (
	"context"

	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
)

type (
	Moment                = momentspb.Moment
	MomentComment         = momentspb.MomentComment
	CreateMomentRequest   = momentspb.CreateMomentRequest
	CreateMomentResponse  = momentspb.CreateMomentResponse
	ListFeedRequest       = momentspb.ListFeedRequest
	ListFeedResponse      = momentspb.ListFeedResponse
	GetMomentRequest      = momentspb.GetMomentRequest
	GetMomentResponse     = momentspb.GetMomentResponse
	DeleteMomentRequest   = momentspb.DeleteMomentRequest
	DeleteMomentResponse  = momentspb.DeleteMomentResponse
	LikeMomentRequest     = momentspb.LikeMomentRequest
	LikeMomentResponse    = momentspb.LikeMomentResponse
	UnlikeMomentRequest   = momentspb.UnlikeMomentRequest
	UnlikeMomentResponse  = momentspb.UnlikeMomentResponse
	CreateCommentRequest  = momentspb.CreateCommentRequest
	CreateCommentResponse = momentspb.CreateCommentResponse

	Moments interface {
		CreateMoment(ctx context.Context, in *CreateMomentRequest, opts ...grpc.CallOption) (*CreateMomentResponse, error)
		ListFeed(ctx context.Context, in *ListFeedRequest, opts ...grpc.CallOption) (*ListFeedResponse, error)
		GetMoment(ctx context.Context, in *GetMomentRequest, opts ...grpc.CallOption) (*GetMomentResponse, error)
		DeleteMoment(ctx context.Context, in *DeleteMomentRequest, opts ...grpc.CallOption) (*DeleteMomentResponse, error)
		LikeMoment(ctx context.Context, in *LikeMomentRequest, opts ...grpc.CallOption) (*LikeMomentResponse, error)
		UnlikeMoment(ctx context.Context, in *UnlikeMomentRequest, opts ...grpc.CallOption) (*UnlikeMomentResponse, error)
		CreateComment(ctx context.Context, in *CreateCommentRequest, opts ...grpc.CallOption) (*CreateCommentResponse, error)
	}

	defaultMoments struct {
		cli zrpc.Client
	}
)

func NewMoments(cli zrpc.Client) Moments {
	return &defaultMoments{cli: cli}
}

func (m *defaultMoments) CreateMoment(ctx context.Context, in *CreateMomentRequest, opts ...grpc.CallOption) (*CreateMomentResponse, error) {
	return momentspb.NewMomentsClient(m.cli.Conn()).CreateMoment(ctx, in, opts...)
}

func (m *defaultMoments) ListFeed(ctx context.Context, in *ListFeedRequest, opts ...grpc.CallOption) (*ListFeedResponse, error) {
	return momentspb.NewMomentsClient(m.cli.Conn()).ListFeed(ctx, in, opts...)
}

func (m *defaultMoments) GetMoment(ctx context.Context, in *GetMomentRequest, opts ...grpc.CallOption) (*GetMomentResponse, error) {
	return momentspb.NewMomentsClient(m.cli.Conn()).GetMoment(ctx, in, opts...)
}

func (m *defaultMoments) DeleteMoment(ctx context.Context, in *DeleteMomentRequest, opts ...grpc.CallOption) (*DeleteMomentResponse, error) {
	return momentspb.NewMomentsClient(m.cli.Conn()).DeleteMoment(ctx, in, opts...)
}

func (m *defaultMoments) LikeMoment(ctx context.Context, in *LikeMomentRequest, opts ...grpc.CallOption) (*LikeMomentResponse, error) {
	return momentspb.NewMomentsClient(m.cli.Conn()).LikeMoment(ctx, in, opts...)
}

func (m *defaultMoments) UnlikeMoment(ctx context.Context, in *UnlikeMomentRequest, opts ...grpc.CallOption) (*UnlikeMomentResponse, error) {
	return momentspb.NewMomentsClient(m.cli.Conn()).UnlikeMoment(ctx, in, opts...)
}

func (m *defaultMoments) CreateComment(ctx context.Context, in *CreateCommentRequest, opts ...grpc.CallOption) (*CreateCommentResponse, error) {
	return momentspb.NewMomentsClient(m.cli.Conn()).CreateComment(ctx, in, opts...)
}
