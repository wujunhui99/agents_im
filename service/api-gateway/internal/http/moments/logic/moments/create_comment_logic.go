// Code scaffolded by goctl. Safe to edit.

package moments

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/types"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreateCommentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateCommentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateCommentLogic {
	return &CreateCommentLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// CreateComment 发表评论，返回带作者资料的评论与最新评论数。
func (l *CreateCommentLogic) CreateComment(req *types.CreateCommentReq) (*types.CreateCommentResp, error) {
	viewer, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.MomentsRPC.CreateComment(l.ctx, &momentspb.CreateCommentRequest{
		ViewerId: viewer,
		MomentId: req.MomentID,
		Content:  req.Content,
	})
	if err != nil {
		return nil, apiError(err)
	}
	comment := result.GetComment()
	author, err := hydrateAuthor(l.ctx, l.svcCtx, comment.GetAuthorId(), comment.GetPublicAuthorId())
	if err != nil {
		return nil, err
	}
	return &types.CreateCommentResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.CreateCommentData{
			Comment: types.MomentComment{
				CommentID: comment.GetCommentId(),
				Author:    author,
				Content:   comment.GetContent(),
				CreatedAt: comment.GetCreatedAt(),
			},
			CommentCount: result.GetCommentCount(),
		},
	}, nil
}
