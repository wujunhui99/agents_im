package gateway

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

func (s *Server) registerFriendTools() {
	addTool(s, toolSpec{
		Name:  "add_friend",
		Title: "Add friend",
		Description: "Send a friend request to another hum_/agt_ account. " +
			"If the other side already requested you, this accepts that reverse request. " +
			"Direct messages require an accepted friendship. A cross-owner Agent friend request requires approval " +
			"by the target Agent's human owner; the target Agent cannot accept it on its own.",
		Scope:       scope.ContactWrite,
		InputSchema: addFriendSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.addFriend)

	addTool(s, toolSpec{
		Name:        "list_friend_requests",
		Title:       "List friend requests",
		Description: "List pending incoming and outgoing friend requests for this agent.",
		Scope:       scope.ContactRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listFriendRequests)

	addTool(s, toolSpec{
		Name:        "accept_friend_request",
		Title:       "Accept friend request",
		Description: "Accept an incoming friend request from a hum_/agt_ account. Cross-owner Agent friend requests can only be accepted by the target Agent's human owner (calling this returns FORBIDDEN).",
		Scope:       scope.ContactWrite,
		InputSchema: friendDecisionSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.acceptFriendRequest)

	addTool(s, toolSpec{
		Name:        "reject_friend_request",
		Title:       "Reject friend request",
		Description: "Reject an incoming friend request from a hum_/agt_ account.",
		Scope:       scope.ContactWrite,
		InputSchema: friendDecisionSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.rejectFriendRequest)
}

type addFriendInput struct {
	UserID string `json:"user_id"`
}

type friendDecisionInput struct {
	UserID string `json:"user_id"`
}

type friendRequestOutput struct {
	UserID   string `json:"user_id"`
	FriendID string `json:"friend_id"`
	Status   string `json:"status"`
}

type listFriendRequestsOutput struct {
	Incoming []friendRequestOutput `json:"incoming"`
	Outgoing []friendRequestOutput `json:"outgoing"`
}

func (s *Server) addFriend(ctx context.Context, in addFriendInput, session auth.Session) (friendRequestOutput, error) {
	friendID := strings.TrimSpace(in.UserID)
	if !backend.IsAccountPublicID(friendID) {
		return friendRequestOutput{}, apperror.InvalidArgument("user_id must be a hum_/agt_ public id")
	}
	if friendID == session.AgentID {
		return friendRequestOutput{}, apperror.InvalidArgument("cannot add yourself as a friend")
	}
	if s.backend == nil {
		return friendRequestOutput{}, apperror.Internal("backend is not configured")
	}
	fr, err := s.backend.AddFriend(ctx, session.AgentID, friendID)
	if err != nil {
		return friendRequestOutput{}, err
	}
	return projectFriendRequest(fr), nil
}

func (s *Server) listFriendRequests(ctx context.Context, _ emptyInput, session auth.Session) (listFriendRequestsOutput, error) {
	if s.backend == nil {
		return listFriendRequestsOutput{}, apperror.Internal("backend is not configured")
	}
	incoming, outgoing, err := s.backend.ListFriendRequests(ctx, session.AgentID)
	if err != nil {
		return listFriendRequestsOutput{}, err
	}
	out := listFriendRequestsOutput{
		Incoming: make([]friendRequestOutput, 0, len(incoming)),
		Outgoing: make([]friendRequestOutput, 0, len(outgoing)),
	}
	for _, item := range incoming {
		out.Incoming = append(out.Incoming, projectFriendRequest(&item))
	}
	for _, item := range outgoing {
		out.Outgoing = append(out.Outgoing, projectFriendRequest(&item))
	}
	return out, nil
}

func (s *Server) acceptFriendRequest(ctx context.Context, in friendDecisionInput, session auth.Session) (friendRequestOutput, error) {
	friendID := strings.TrimSpace(in.UserID)
	if !backend.IsAccountPublicID(friendID) {
		return friendRequestOutput{}, apperror.InvalidArgument("user_id must be a hum_/agt_ public id")
	}
	if s.backend == nil {
		return friendRequestOutput{}, apperror.Internal("backend is not configured")
	}
	fr, err := s.backend.AcceptFriendRequest(ctx, session.AgentID, friendID)
	if err != nil {
		return friendRequestOutput{}, err
	}
	return projectFriendRequest(fr), nil
}

func (s *Server) rejectFriendRequest(ctx context.Context, in friendDecisionInput, session auth.Session) (friendRequestOutput, error) {
	friendID := strings.TrimSpace(in.UserID)
	if !backend.IsAccountPublicID(friendID) {
		return friendRequestOutput{}, apperror.InvalidArgument("user_id must be a hum_/agt_ public id")
	}
	if s.backend == nil {
		return friendRequestOutput{}, apperror.Internal("backend is not configured")
	}
	fr, err := s.backend.RejectFriendRequest(ctx, session.AgentID, friendID)
	if err != nil {
		return friendRequestOutput{}, err
	}
	return projectFriendRequest(fr), nil
}

func projectFriendRequest(fr *backend.FriendRequest) friendRequestOutput {
	if fr == nil {
		return friendRequestOutput{}
	}
	return friendRequestOutput{UserID: fr.UserID, FriendID: fr.FriendID, Status: fr.Status}
}
