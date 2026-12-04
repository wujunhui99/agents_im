package groups

import (
	"context"
	"github.com/wujunhui99/agents_im/pkg/apperror"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/types"
	groupspb "github.com/wujunhui99/agents_im_protocol/groups/v1"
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

func (l *ListMembersLogic) ListMembers(req *types.ListMembersReq) (*types.ListMembersResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.GroupsRPC.ListMembers(l.ctx, &groupspb.ListMembersRequest{GroupId: req.GroupID, RequesterUserId: userID})
	if err != nil {
		return nil, apiError(err)
	}
	items, err := hydrateMembers(l.ctx, l.svcCtx, resp.GetMembers())
	if err != nil {
		return nil, err
	}
	// Members carry the public group id; prefer it over the RPC's internal group id
	// (the request may have used either representation).
	publicGroupID := ""
	for _, member := range items {
		if member.GroupID != "" {
			publicGroupID = member.GroupID
			break
		}
	}
	if publicGroupID == "" {
		publicGroupID = publicOrInternal(req.GroupID, resp.GetGroupId())
	}
	return &types.ListMembersResp{Code: string(apperror.CodeOK), Message: "ok", Data: types.ListMembersData{GroupID: publicGroupID, Members: items}}, nil
}
