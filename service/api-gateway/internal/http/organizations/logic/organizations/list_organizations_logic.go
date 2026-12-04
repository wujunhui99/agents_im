package organizations

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type ListOrganizationsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListOrganizationsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListOrganizationsLogic {
	return &ListOrganizationsLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *ListOrganizationsLogic) ListOrganizations(req *types.ListOrganizationsReq) (*types.ListOrganizationsResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.OrganizationsRPC.ListOrganizations(l.ctx, &orgpb.ListOrganizationsRequest{
		AccountId: accountID,
		OrgId:     req.OrgID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	if err := hydrateOrganizationCreators(l.ctx, l.svcCtx, resp.GetOrganizations()); err != nil {
		return nil, err
	}
	items := make([]types.Organization, 0, len(resp.GetOrganizations()))
	for _, org := range resp.GetOrganizations() {
		items = append(items, toOrganization(org))
	}
	return &types.ListOrganizationsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.ListOrganizationsData{Organizations: items},
	}, nil
}
