package logic

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	agentsocialmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/svc"
	friendmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	auditActionFriendApproved = "agent_friend_request_approved"
	auditActionFriendRejected = "agent_friend_request_rejected"
)

// ListPendingAgentFriendRequests lists pending friend requests targeting any
// Agent owned by owner_account_id from a cross-owner Agent. Only the human
// owner can see and decide these requests.
func ListPendingAgentFriendRequests(ctx context.Context, svcCtx *svc.ServiceContext, ownerRef string) (*agentsocialv1.ListPendingAgentFriendRequestsResponse, error) {
	owner, err := resolveHumanOwner(ctx, svcCtx, ownerRef)
	if err != nil {
		return nil, err
	}
	targetIDs, err := svcCtx.Directory.OwnedAgentIDs(ctx, owner.AccountID)
	if err != nil {
		return nil, err
	}
	type pendingItem struct {
		targetID    string
		requesterID string
		createdAt   string
		sortKey     string
	}
	items := make([]pendingItem, 0)
	for _, targetID := range targetIDs {
		rows, err := svcCtx.FriendshipModel.ListByFriendStatus(ctx, targetID, friendmodel.FriendshipStatusPending)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			required, err := svcCtx.Directory.RequiresOwnerApproval(ctx, row.AccountId, targetID)
			if err != nil {
				return nil, err
			}
			if !required {
				continue
			}
			items = append(items, pendingItem{
				targetID:    targetID,
				requesterID: row.AccountId,
				createdAt:   formatTime(row.CreatedAt),
				sortKey:     row.CreatedAt.UTC().Format("2006-01-02T15:04:05.000000000Z") + "|" + targetID + "|" + row.AccountId,
			})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].sortKey < items[j].sortKey })
	ids := make([]string, 0, len(items)*2)
	for _, item := range items {
		ids = append(ids, item.targetID, item.requesterID)
	}
	publicIDs, err := accountPublicMap(ctx, svcCtx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*agentsocialv1.PendingAgentFriendRequest, 0, len(items))
	for _, item := range items {
		out = append(out, &agentsocialv1.PendingAgentFriendRequest{
			TargetAgentId:    publicOrInternal(publicIDs, item.targetID),
			RequesterAgentId: publicOrInternal(publicIDs, item.requesterID),
			CreatedAt:        item.createdAt,
		})
	}
	return &agentsocialv1.ListPendingAgentFriendRequestsResponse{Requests: out}, nil
}

// DecideAgentFriendRequest lets the human owner of target_agent_id approve or
// reject a pending cross-owner Agent friend request from requester_agent_id.
// It writes an audit row in the same transaction as the friendship update.
func DecideAgentFriendRequest(ctx context.Context, svcCtx *svc.ServiceContext, in *agentsocialv1.DecideAgentFriendRequestRequest) (*agentsocialv1.DecideAgentFriendRequestResponse, error) {
	owner, err := resolveHumanOwner(ctx, svcCtx, in.GetOwnerAccountId())
	if err != nil {
		return nil, err
	}
	targetRef := strings.TrimSpace(in.GetTargetAgentId())
	requesterRef := strings.TrimSpace(in.GetRequesterAgentId())
	if targetRef == "" {
		return nil, apperror.InvalidArgumentField("target_agent_id is required", "target_agent_id")
	}
	if requesterRef == "" {
		return nil, apperror.InvalidArgumentField("requester_agent_id is required", "requester_agent_id")
	}
	target, err := resolveAccount(ctx, svcCtx, targetRef, "target_agent_id")
	if err != nil {
		return nil, err
	}
	requester, err := resolveAccount(ctx, svcCtx, requesterRef, "requester_agent_id")
	if err != nil {
		return nil, err
	}
	if target.AccountType != 2 {
		return nil, apperror.InvalidArgument("target_agent_id must reference an Agent")
	}
	if target.OwnerAccountID != owner.AccountID {
		// Do not reveal whether the Agent exists for a different owner.
		return nil, apperror.NotFound("owned agent not found")
	}
	if requester.AccountType != 2 {
		return nil, apperror.InvalidArgument("requester_agent_id must reference an Agent")
	}
	required, err := svcCtx.Directory.RequiresOwnerApproval(ctx, requester.AccountID, target.AccountID)
	if err != nil {
		return nil, err
	}
	if !required {
		return nil, apperror.InvalidArgument("friend request does not require owner approval")
	}
	newStatus := friendmodel.FriendshipStatusRejected
	action := auditActionFriendRejected
	if in.GetAccept() {
		newStatus = friendmodel.FriendshipStatusAccepted
		action = auditActionFriendApproved
	}
	err = svcCtx.FriendshipModel.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		fm := svcCtx.FriendshipModel.WithSession(session)
		pending, err := fm.FindPairForUpdate(ctx, requester.AccountID, target.AccountID)
		if err != nil {
			if errors.Is(err, friendmodel.ErrNotFound) {
				return apperror.NotFound("friend request not found")
			}
			return err
		}
		if pending.Status != friendmodel.FriendshipStatusPending {
			return apperror.NotFound("friend request not found")
		}
		if _, err := fm.UpsertStatus(ctx, requester.AccountID, target.AccountID, newStatus); err != nil {
			return err
		}
		if _, err := fm.UpsertStatus(ctx, target.AccountID, requester.AccountID, newStatus); err != nil {
			return err
		}
		return svcCtx.AuditModel.WithSession(session).InsertAudit(ctx, agentsocialmodel.AuditRecord{
			Action:           action,
			ActorAccountID:   owner.AccountID,
			SubjectAccountID: target.AccountID,
			Detail: map[string]any{
				"target_agent_id":    target.AccountID,
				"requester_agent_id": requester.AccountID,
				"decision":           decisionLabel(newStatus),
			},
		})
	})
	if err != nil {
		return nil, err
	}
	publicIDs, err := accountPublicMap(ctx, svcCtx, []string{target.AccountID, requester.AccountID})
	if err != nil {
		return nil, err
	}
	status := "rejected"
	if in.GetAccept() {
		status = "accepted"
	}
	return &agentsocialv1.DecideAgentFriendRequestResponse{
		Status:           status,
		TargetAgentId:    publicOrInternal(publicIDs, target.AccountID),
		RequesterAgentId: publicOrInternal(publicIDs, requester.AccountID),
	}, nil
}

func decisionLabel(status int64) string {
	if status == friendmodel.FriendshipStatusAccepted {
		return "approved"
	}
	return "rejected"
}
