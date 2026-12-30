package msg

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

// AgentSendMessageLogic serves POST /agent/messages. The authenticated human is
// operating as the paired Agent in the Agent's original conversations: the
// persisted sender is the paired Agent and the persisted origin is human. The
// client cannot override either.
type AgentSendMessageLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentSendMessageLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentSendMessageLogic {
	return &AgentSendMessageLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AgentSendMessageLogic) SendMessage(req *types.SendMessageReq) (resp *types.SendMessageResp, err error) {
	agent, err := resolvePairedAgent(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	if senderID := strings.TrimSpace(req.SenderID); senderID != "" && !isPairedAgentRef(agent, senderID) {
		return nil, apperror.InvalidArgument("sender_id must match paired agent")
	}
	// message_origin / agent 元数据由入口控制：人类操作 Agent 身份发送时固定
	// 标记为 human，客户端不允许指定或改成 ai，也不允许伪造 agent 元数据。
	if strings.TrimSpace(req.MessageOrigin) != "" ||
		strings.TrimSpace(req.AgentAccountID) != "" ||
		strings.TrimSpace(req.TriggerServerMsgID) != "" ||
		strings.TrimSpace(req.AgentRunID) != "" ||
		req.AllowRecursiveTrigger {
		return nil, apperror.InvalidArgument("message origin and agent metadata are controlled by Message Service")
	}
	if l.svcCtx == nil || l.svcCtx.MsgRPC == nil {
		return nil, apperror.ServiceUnavailable("message service is unavailable")
	}

	result, err := l.svcCtx.MsgRPC.SendMessage(l.ctx, &msgpb.SendMessageRequest{
		SenderId:      strings.TrimSpace(agent.GetUserId()),
		ReceiverId:    req.ReceiverID,
		GroupId:       req.GroupID,
		ChatType:      req.ChatType,
		ClientMsgId:   req.ClientMsgID,
		ContentType:   req.ContentType,
		Content:       req.Content,
		MessageOrigin: "human",
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	return &types.SendMessageResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.SendMessageData{
			Message:      pbToMessage(result.GetMessage()),
			Deduplicated: result.GetDeduplicated(),
		},
	}, nil
}
