package groups

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/types"
	groupspb "github.com/wujunhui99/agents_im_protocol/groups/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type LeaveGroupLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLeaveGroupLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LeaveGroupLogic {
	return &LeaveGroupLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *LeaveGroupLogic) LeaveGroup(req *types.LeaveGroupReq) (*types.MemberResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.GroupsRPC.LeaveGroup(l.ctx, &groupspb.LeaveGroupRequest{GroupId: req.GroupID, UserId: userID})
	if err != nil {
		return nil, apiError(err)
	}
	member, err := hydrateMember(l.ctx, l.svcCtx, resp.GetMember())
	if err != nil {
		return nil, err
	}
	return memberRespWith(member, resp.GetAlreadyMember()), nil
}
