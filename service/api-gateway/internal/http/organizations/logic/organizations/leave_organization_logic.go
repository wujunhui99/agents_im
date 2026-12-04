package organizations

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type LeaveOrganizationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLeaveOrganizationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LeaveOrganizationLogic {
	return &LeaveOrganizationLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *LeaveOrganizationLogic) LeaveOrganization(req *types.LeaveOrganizationReq) (*types.OrganizationMemberResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.OrganizationsRPC.LeaveOrganization(l.ctx, &orgpb.LeaveOrganizationRequest{
		OrgId:     req.OrgID,
		AccountId: accountID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	members, err := hydrateMembers(l.ctx, l.svcCtx, []*orgpb.OrganizationMember{resp.GetMember()})
	if err != nil {
		return nil, err
	}
	return organizationMemberResp(members[0], resp.GetAlreadyMember()), nil
}
