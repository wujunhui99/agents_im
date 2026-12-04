package organizations

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type AddMemberLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAddMemberLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AddMemberLogic {
	return &AddMemberLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *AddMemberLogic) AddMember(req *types.AddOrganizationMemberReq) (*types.OrganizationMemberResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.OrganizationsRPC.AddMember(l.ctx, &orgpb.AddOrganizationMemberRequest{
		OrgId:             req.OrgID,
		OperatorAccountId: accountID,
		AccountId:         req.AccountID,
		Role:              req.Role,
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
