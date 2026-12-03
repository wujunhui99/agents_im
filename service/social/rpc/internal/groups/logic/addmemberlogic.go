package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	groups "github.com/wujunhui99/agents_im_protocol/groups/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type AddMemberLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewAddMemberLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AddMemberLogic {
	return &AddMemberLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *AddMemberLogic) AddMember(in *groups.AddMemberRequest) (*groups.MemberResponse, error) {
	groupID, err := resolveGroupID(l.ctx, l.svcCtx, in.GetGroupId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	operatorUserID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetOperatorUserId(), "operator_user_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	userID := operatorUserID
	if in.GetUserId() != "" {
		userID, err = resolveAccountID(l.ctx, l.svcCtx, in.GetUserId(), "user_id")
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
	}

	group, err := l.svcCtx.GroupsModel.FindOne(l.ctx, groupID)
	if err != nil {
		return nil, rpcerror.ToStatus(notFoundAs(err, "group not found"))
	}
	if userID != operatorUserID && group.CreatorAccountId != operatorUserID {
		return nil, rpcerror.ToStatus(apperror.Forbidden("only group owner can add another member"))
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
