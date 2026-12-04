package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	groups "github.com/wujunhui99/agents_im_protocol/groups/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListGroupsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListGroupsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListGroupsLogic {
	return &ListGroupsLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *ListGroupsLogic) ListGroups(in *groups.ListGroupsRequest) (*groups.ListGroupsResponse, error) {
	userID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetUserId(), "user_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// org_id 是「当前组织上下文」的查询过滤：客户端切换组织时传它（HTTP 层也
	// 接受 X-Org-ID header），服务端只把它当查询范围，不写进 JWT、不改变身份。
	var filterOrgID int64
	if in.GetOrgId() != "" {
		filterOrgID, err = resolveOrganizationID(l.ctx, l.svcCtx, in.GetOrgId())
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		if err := ensureOrganizationMember(l.ctx, l.svcCtx, filterOrgID, userID); err != nil {
			return nil, rpcerror.ToStatus(err)
		}
	}
	rows, err := l.svcCtx.GroupsModel.FindGroupsByMember(l.ctx, userID, filterOrgID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	publicOrgs, err := organizationPublicIDs(l.ctx, l.svcCtx, rows)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	items := make([]*groups.Group, 0, len(rows))
	for _, g := range rows {
		_, publicOrgID := groupOrgIDs(g, publicOrgs)
		items = append(items, toGroup(g, "", publicOrgID))
	}
	return &groups.ListGroupsResponse{Groups: items}, nil
}
