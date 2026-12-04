package groups

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/types"
	groupspb "github.com/wujunhui99/agents_im_protocol/groups/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type KickMemberLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewKickMemberLogic(ctx context.Context, svcCtx *svc.ServiceContext) *KickMemberLogic {
	return &KickMemberLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *KickMemberLogic) KickMember(req *types.KickMemberReq) (*types.MemberResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.GroupsRPC.KickMember(l.ctx, &groupspb.KickMemberRequest{GroupId: req.GroupID, OperatorUserId: userID, UserId: req.UserID})
	if err != nil {
		return nil, apiError(err)
	}
	member, err := hydrateMember(l.ctx, l.svcCtx, resp.GetMember())
	if err != nil {
		return nil, err
	}
	return memberRespWith(member, resp.GetAlreadyMember()), nil
}
