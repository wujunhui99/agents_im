// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package msg

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetConversationSeqsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetConversationSeqsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetConversationSeqsLogic {
	return &GetConversationSeqsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetConversationSeqsLogic) GetConversationSeqs(req *types.ConversationSeqsReq) (resp *types.ConversationSeqsResp, err error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}

	conversationIDs := splitCommaQuery(req.ConversationIDs)
	if len(conversationIDs) == 0 {
		return &types.ConversationSeqsResp{
			Code:    string(apperror.CodeOK),
			Message: "ok",
			Data:    types.ConversationSeqsData{States: []types.ConversationSeqState{}},
		}, nil
	}

	result, err := l.svcCtx.MsgRPC.GetConversationsSeqState(l.ctx, &msgpb.GetConversationsSeqStateRequest{
		UserId:          userID,
		ConversationIds: conversationIDs,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}

	states := make([]types.ConversationSeqState, 0, len(result.GetStates()))
	for _, s := range result.GetStates() {
		states = append(states, pbToSeqState(s))
	}
	return &types.ConversationSeqsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.ConversationSeqsData{States: states},
	}, nil
}
