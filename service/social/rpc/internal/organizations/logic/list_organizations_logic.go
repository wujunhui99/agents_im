package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type ListOrganizationsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListOrganizationsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListOrganizationsLogic {
	return &ListOrganizationsLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *ListOrganizationsLogic) ListOrganizations(in *orgpb.ListOrganizationsRequest) (*orgpb.ListOrganizationsResponse, error) {
	accountID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetAccountId(), "account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	var filterOrgID int64
	if in.GetOrgId() != "" {
		org, err := resolveOrganization(l.ctx, l.svcCtx, in.GetOrgId())
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		filterOrgID = org.OrgId
	}
	orgs, err := l.svcCtx.OrganizationsModel.ListByMember(l.ctx, accountID, filterOrgID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	items := make([]*orgpb.Organization, 0, len(orgs))
	for _, summary := range orgs {
		org := summary.Organization
		items = append(items, toOrganization(&org, organizationRoleToString(summary.CurrentRole), summary.MemberCount))
	}
	return &orgpb.ListOrganizationsResponse{Organizations: items}, nil
}
