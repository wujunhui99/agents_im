package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	groups "github.com/wujunhui99/agents_im_protocol/groups/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListMembersLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListMembersLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListMembersLogic {
	return &ListMembersLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *ListMembersLogic) ListMembers(in *groups.ListMembersRequest) (*groups.ListMembersResponse, error) {
	groupID, err := resolveGroupID(l.ctx, l.svcCtx, in.GetGroupId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	requesterUserID, err := resolveOptionalAccountID(l.ctx, l.svcCtx, in.GetRequesterUserId(), "requester_user_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	group, err := l.svcCtx.GroupsModel.FindOne(l.ctx, groupID)
	if err != nil {
		return nil, rpcerror.ToStatus(notFoundAs(err, "group not found"))
	}
	members, err := l.svcCtx.GroupMembersModel.FindActiveByGroup(l.ctx, groupID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if requesterUserID != "" && !containsActiveMember(members, requesterUserID) {
		return nil, rpcerror.ToStatus(apperror.Forbidden("requester is not a group member"))
	}

	accountIDs := make([]string, 0, len(members))
	for _, m := range members {
		accountIDs = append(accountIDs, m.AccountId)
	}
	publicUsers, err := accountPublicIDs(l.ctx, l.svcCtx, accountIDs)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	publicGroupID := groupPublicID(group)
	items := make([]*groups.GroupMember, 0, len(members))
	for _, m := range members {
		items = append(items, toGroupMember(m, publicGroupID, publicIDOrInternal(publicUsers, m.AccountId)))
	}
	// group_id 保持内部主键（BFF 用成员的 PublicGroupId 对外展示）。
	return &groups.ListMembersResponse{GroupId: groupID, Members: items}, nil
}
