package msg

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
)

// getConversationSeqsForUser serves the seq-state read for one resolved user.
// Existing human handlers pass the token user; the agent-scoped handlers pass
// the server-resolved paired Agent. Ownership of every explicit conversation id
// is enforced by msg-rpc's access checker, and the unfiltered list is filtered
// for the same user by the owning RPC.
func getConversationSeqsForUser(ctx context.Context, svcCtx *svc.ServiceContext, userID string, req *types.ConversationSeqsReq) (*types.ConversationSeqsResp, error) {
	conversationIDs := splitCommaQuery(req.ConversationIDs)
	if len(conversationIDs) == 0 {
		return &types.ConversationSeqsResp{
			Code:    string(apperror.CodeOK),
			Message: "ok",
			Data:    types.ConversationSeqsData{States: []types.ConversationSeqState{}},
		}, nil
	}

	result, err := svcCtx.MsgRPC.GetConversationsSeqState(ctx, &msgpb.GetConversationsSeqStateRequest{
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

// pullMessagesForUser reads one conversation page for one resolved user. The
// owning msg-rpc authorizes the reader against the conversation participants
// (single) or group membership (group) before returning any message.
func pullMessagesForUser(ctx context.Context, svcCtx *svc.ServiceContext, userID string, req *types.PullMessagesReq) (*types.PullMessagesResp, error) {
	result, err := svcCtx.MsgRPC.PullMessages(ctx, &msgpb.PullMessagesRequest{
		UserId:         userID,
		ConversationId: req.ConversationID,
		FromSeq:        req.FromSeq,
		ToSeq:          req.ToSeq,
		Limit:          int32(req.Limit),
		Order:          req.Order,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}

	messages := make([]types.Message, 0, len(result.GetMessages()))
	for _, m := range result.GetMessages() {
		messages = append(messages, pbToMessage(m))
	}
	return &types.PullMessagesResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.PullMessagesData{
			Messages: messages,
			IsEnd:    result.GetIsEnd(),
			NextSeq:  result.GetNextSeq(),
		},
	}, nil
}

// markConversationAsReadForUser advances one resolved user's read watermark.
// msg-rpc verifies that the user participates in the conversation.
func markConversationAsReadForUser(ctx context.Context, svcCtx *svc.ServiceContext, userID string, req *types.MarkConversationAsReadReq) (*types.MarkConversationAsReadResp, error) {
	result, err := svcCtx.MsgRPC.MarkConversationAsRead(ctx, &msgpb.MarkConversationAsReadRequest{
		UserId:         userID,
		ConversationId: req.ConversationID,
		HasReadSeq:     req.HasReadSeq,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	return &types.MarkConversationAsReadResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.MarkConversationAsReadData{
			ConversationID: result.GetConversationId(),
			HasReadSeq:     result.GetHasReadSeq(),
			MaxSeq:         result.GetMaxSeq(),
			UnreadCount:    result.GetUnreadCount(),
			Updated:        result.GetUpdated(),
		},
	}, nil
}
