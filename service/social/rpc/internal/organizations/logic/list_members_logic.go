package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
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

func (l *ListMembersLogic) ListMembers(in *orgpb.ListOrganizationMembersRequest) (*orgpb.ListOrganizationMembersResponse, error) {
	org, err := resolveOrganization(l.ctx, l.svcCtx, in.GetOrgId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	requesterID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetRequesterAccountId(), "requester_account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if _, err := requireActiveMember(l.ctx, l.svcCtx.OrganizationMembersModel, org.OrgId, requesterID); err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	limit, offset := validateMemberPage(in.GetLimit(), in.GetOffset())
	total, err := l.svcCtx.OrganizationMembersModel.CountActive(l.ctx, org.OrgId)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	members, err := l.svcCtx.OrganizationMembersModel.ListActivePage(l.ctx, org.OrgId, limit, offset)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	accountIDs := make([]string, 0, len(members))
	for _, member := range members {
		accountIDs = append(accountIDs, member.AccountId)
	}
	publicAccounts, err := accountPublicIDs(l.ctx, l.svcCtx, accountIDs)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	kinds, err := accountKinds(l.ctx, l.svcCtx, accountIDs)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	publicOrgID := organizationPublicID(org)
	items := make([]*orgpb.OrganizationMember, 0, len(members))
	for _, member := range members {
		items = append(items, toOrganizationMember(
			member,
			publicOrgID,
			publicIDOrInternal(publicAccounts, member.AccountId),
			kinds[member.AccountId],
		))
	}
	return &orgpb.ListOrganizationMembersResponse{
		OrgId:   in.GetOrgId(),
		Members: items,
		Total:   int32(total),
		Limit:   int32(limit),
		Offset:  int32(offset),
	}, nil
}
