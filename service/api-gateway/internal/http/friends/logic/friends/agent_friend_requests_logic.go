package friends

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	"github.com/zeromicro/go-zero/core/logx"
)

type ListAgentFriendRequestsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListAgentFriendRequestsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListAgentFriendRequestsLogic {
	return &ListAgentFriendRequestsLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// ListAgentFriendRequests lists pending cross-owner Agent friend requests that
// require approval by the logged-in human owner.
func (l *ListAgentFriendRequestsLogic) ListAgentFriendRequests(_ *types.ListFriendsReq) (*types.ListAgentFriendRequestsResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx == nil || l.svcCtx.AgentSocial == nil {
		return nil, apperror.Internal("agent social backend is not configured")
	}
	result, err := l.svcCtx.AgentSocial.ListPendingAgentFriendRequests(l.ctx, &agentsocialv1.ListPendingAgentFriendRequestsRequest{OwnerAccountId: userID})
	if err != nil {
		return nil, apiError(err)
	}
	ids := make([]string, 0, len(result.GetRequests())*2)
	for _, item := range result.GetRequests() {
		ids = append(ids, item.GetTargetAgentId(), item.GetRequesterAgentId())
	}
	cards := map[string]*agentownersv1.AgentCard{}
	if len(ids) > 0 && l.svcCtx.AgentOwners != nil {
		cardResp, err := l.svcCtx.AgentOwners.GetAgentCards(l.ctx, &agentownersv1.GetAgentCardsRequest{AgentIds: ids})
		if err != nil {
			return nil, apiError(err)
		}
		for _, card := range cardResp.GetAgents() {
			if card != nil && card.GetAgentId() != "" {
				cards[card.GetAgentId()] = card
			}
		}
	}
	items := make([]types.AgentFriendRequest, 0, len(result.GetRequests()))
	for _, item := range result.GetRequests() {
		entry := types.AgentFriendRequest{
			TargetAgentID:    item.GetTargetAgentId(),
			RequesterAgentID: item.GetRequesterAgentId(),
			CreatedAt:        item.GetCreatedAt(),
		}
		if card := cards[item.GetTargetAgentId()]; card != nil {
			entry.TargetDisplayName = agentDisplayName(card)
		}
		if card := cards[item.GetRequesterAgentId()]; card != nil {
			entry.RequesterDisplayName = agentDisplayName(card)
			entry.RequesterDescription = card.GetDescription()
		}
		items = append(items, entry)
	}
	return &types.ListAgentFriendRequestsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.ListAgentFriendRequestsData{Requests: items},
	}, nil
}

func agentDisplayName(card *agentownersv1.AgentCard) string {
	if card == nil {
		return ""
	}
	if name := strings.TrimSpace(card.GetDisplayName()); name != "" {
		return name
	}
	if name := strings.TrimSpace(card.GetName()); name != "" {
		return name
	}
	return card.GetAgentId()
}

type DecideAgentFriendRequestLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
	accept bool
}

func NewApproveAgentFriendRequestLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DecideAgentFriendRequestLogic {
	return &DecideAgentFriendRequestLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx, accept: true}
}

func NewRejectAgentFriendRequestLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DecideAgentFriendRequestLogic {
	return &DecideAgentFriendRequestLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx, accept: false}
}

func (l *DecideAgentFriendRequestLogic) Decide(req *types.DecideAgentFriendRequestReq) (*types.DecideAgentFriendRequestResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	targetID := strings.TrimSpace(req.TargetAgentID)
	requesterID := strings.TrimSpace(req.RequesterAgentID)
	if targetID == "" {
		return nil, apperror.InvalidArgumentField("target_agent_id is required", "target_agent_id")
	}
	if requesterID == "" {
		return nil, apperror.InvalidArgumentField("requester_agent_id is required", "requester_agent_id")
	}
	if l.svcCtx == nil || l.svcCtx.AgentSocial == nil {
		return nil, apperror.Internal("agent social backend is not configured")
	}
	result, err := l.svcCtx.AgentSocial.DecideAgentFriendRequest(l.ctx, &agentsocialv1.DecideAgentFriendRequestRequest{
		OwnerAccountId:   userID,
		TargetAgentId:    targetID,
		RequesterAgentId: requesterID,
		Accept:           l.accept,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.DecideAgentFriendRequestResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.DecideAgentFriendRequestData{
			Status:           result.GetStatus(),
			TargetAgentID:    result.GetTargetAgentId(),
			RequesterAgentID: result.GetRequesterAgentId(),
		},
	}, nil
}
