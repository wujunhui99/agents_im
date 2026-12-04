package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type GetOrganizationLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetOrganizationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetOrganizationLogic {
	return &GetOrganizationLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *GetOrganizationLogic) GetOrganization(in *orgpb.GetOrganizationRequest) (*orgpb.OrganizationResponse, error) {
	org, err := resolveOrganization(l.ctx, l.svcCtx, in.GetOrgId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if org.Status != model.OrgStatusActive {
		return nil, rpcerror.ToStatus(apperror.NotFound("organization not found"))
	}
	requesterID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetRequesterAccountId(), "requester_account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// 组织是邀请制的：详情只对 active 成员可见（含 invite_code，便于分享）。
	member, err := requireActiveMember(l.ctx, l.svcCtx.OrganizationMembersModel, org.OrgId, requesterID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	count, err := l.svcCtx.OrganizationMembersModel.CountActive(l.ctx, org.OrgId)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &orgpb.OrganizationResponse{Organization: toOrganization(org, organizationRoleToString(member.Role), count)}, nil
}
