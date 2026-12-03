package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	groups "github.com/wujunhui99/agents_im_protocol/groups/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type JoinGroupLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewJoinGroupLogic(ctx context.Context, svcCtx *svc.ServiceContext) *JoinGroupLogic {
	return &JoinGroupLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *JoinGroupLogic) JoinGroup(in *groups.JoinGroupRequest) (*groups.MemberResponse, error) {
	groupID, err := resolveGroupID(l.ctx, l.svcCtx, in.GetGroupId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	userID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetUserId(), "user_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	group, err := l.svcCtx.GroupsModel.FindOne(l.ctx, groupID)
	if err != nil {
		return nil, rpcerror.ToStatus(notFoundAs(err, "group not found"))
	}

	member, alreadyMember, err := addActiveMember(l.ctx, l.svcCtx.GroupMembersModel, group, userID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	resp, err := memberResponse(l.ctx, l.svcCtx, group, member, alreadyMember)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
