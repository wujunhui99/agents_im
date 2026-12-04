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

type ListMembersLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListMembersLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListMembersLogic {
	return &ListMembersLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *ListMembersLogic) ListMembers(req *types.ListOrganizationMembersReq) (*types.ListOrganizationMembersResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.OrganizationsRPC.ListMembers(l.ctx, &orgpb.ListOrganizationMembersRequest{
		OrgId:              req.OrgID,
		RequesterAccountId: accountID,
		Limit:              req.Limit,
		Offset:             req.Offset,
	})
	if err != nil {
		return nil, apiError(err)
	}
	members, err := hydrateMembers(l.ctx, l.svcCtx, resp.GetMembers())
	if err != nil {
		return nil, err
	}
	orgID := ""
	for _, member := range members {
		if member.OrgID != "" {
			orgID = member.OrgID
			break
		}
	}
	if orgID == "" {
		orgID = publicOrInternal(req.OrgID, resp.GetOrgId())
	}
	return &types.ListOrganizationMembersResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.ListOrganizationMembersData{
			OrgID:   orgID,
			Members: members,
			Total:   resp.GetTotal(),
			Limit:   resp.GetLimit(),
			Offset:  resp.GetOffset(),
		},
	}, nil
}
