package groups

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/types"
	groupspb "github.com/wujunhui99/agents_im_protocol/groups/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type UpdateGroupLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateGroupLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateGroupLogic {
	return &UpdateGroupLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *UpdateGroupLogic) UpdateGroup(req *types.UpdateGroupReq) (*types.GroupResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	resp, err := l.svcCtx.GroupsRPC.UpdateGroup(l.ctx, &groupspb.UpdateGroupRequest{GroupId: req.GroupID, OperatorUserId: userID, Name: req.Name, Description: req.Description, Announcement: req.Announcement})
	if err != nil {
		return nil, apiError(err)
	}
	return groupResp(resp.GetGroup()), nil
}
