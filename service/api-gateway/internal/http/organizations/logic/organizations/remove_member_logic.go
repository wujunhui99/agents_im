package organizations

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type RemoveMemberLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRemoveMemberLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RemoveMemberLogic {
	return &RemoveMemberLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *RemoveMemberLogic) RemoveMember(req *types.RemoveOrganizationMemberReq) (*types.OrganizationMemberResp, error) {
	operatorID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	// account_id = me 表示「自己退出」，与 owner/admin 移除其它成员共用 RPC，
	// owner 的退出规则在 org-rpc 内统一判定。
	targetID := strings.TrimSpace(req.AccountID)
	if targetID == "" || strings.EqualFold(targetID, "me") {
		targetID = operatorID
	}
	resp, err := l.svcCtx.OrganizationsRPC.RemoveMember(l.ctx, &orgpb.RemoveOrganizationMemberRequest{
		OrgId:             req.OrgID,
		OperatorAccountId: operatorID,
		AccountId:         targetID,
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
