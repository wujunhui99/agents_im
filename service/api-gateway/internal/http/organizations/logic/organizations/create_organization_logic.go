package organizations

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type CreateOrganizationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateOrganizationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateOrganizationLogic {
	return &CreateOrganizationLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *CreateOrganizationLogic) CreateOrganization(req *types.CreateOrganizationReq) (*types.OrganizationResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.OrganizationsRPC.CreateOrganization(l.ctx, &orgpb.CreateOrganizationRequest{
		CreatorAccountId: accountID,
		Name:             req.Name,
		Description:      req.Description,
		MaxMembers:       req.MaxMembers,
		AvatarMediaId:    req.AvatarMediaID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	if err := hydrateOrganizationCreators(l.ctx, l.svcCtx, []*orgpb.Organization{resp.GetOrganization()}); err != nil {
		return nil, err
	}
	return organizationResp(resp.GetOrganization()), nil
}
