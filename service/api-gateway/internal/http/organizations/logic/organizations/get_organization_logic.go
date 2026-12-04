package organizations

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type GetOrganizationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetOrganizationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetOrganizationLogic {
	return &GetOrganizationLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *GetOrganizationLogic) GetOrganization(req *types.GetOrganizationReq) (*types.OrganizationResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.OrganizationsRPC.GetOrganization(l.ctx, &orgpb.GetOrganizationRequest{
		OrgId:              req.OrgID,
		RequesterAccountId: accountID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	if err := hydrateOrganizationCreators(l.ctx, l.svcCtx, []*orgpb.Organization{resp.GetOrganization()}); err != nil {
		return nil, err
	}
	return organizationResp(resp.GetOrganization()), nil
}
