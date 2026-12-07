package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreateCommentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateCommentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateCommentLogic {
	return &CreateCommentLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// CreateComment 发表评论：不可见的动态不能评论（返回 NotFound），内容 1..500 字。
func (l *CreateCommentLogic) CreateComment(in *momentspb.CreateCommentRequest) (*momentspb.CreateCommentResponse, error) {
	viewer, err := viewerID(in.GetViewerId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	row, err := resolveMoment(l.ctx, l.svcCtx, in.GetMomentId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	friends, err := friendSetOf(l.ctx, l.svcCtx, viewer)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if !canView(viewer, row, friends) {
		return nil, rpcerror.ToStatus(apperror.NotFound(errMomentNotFound))
	}
	content, err := normalizeCommentContent(in.GetContent())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	comment, total, err := l.svcCtx.MomentModel.CreateComment(l.ctx, row.Id, viewer, content)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	publicAccounts, err := accountPublicIDs(l.ctx, l.svcCtx, []string{comment.AuthorId})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &momentspb.CreateCommentResponse{
		Comment: &momentspb.MomentComment{
			CommentId:      comment.PublicId,
			AuthorId:       comment.AuthorId,
			PublicAuthorId: publicIDOrInternal(publicAccounts, comment.AuthorId),
			Content:        comment.Content,
			CreatedAt:      formatTime(comment.CreatedAt),
		},
		CommentCount: total,
	}, nil
}
