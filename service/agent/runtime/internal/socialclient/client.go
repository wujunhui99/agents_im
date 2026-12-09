// Package socialclient is the runtime's narrow friends-rpc client.
//
// The only operation it needs is auto-accepting incoming friend requests for an
// internal Agent: an Agent has no public login/UI, so a user who finds it by
// public id and sends a request would otherwise wait forever. Agent-initiated
// requests are intentionally not implemented (no directory scanning).
package socialclient

import (
	"context"
	"fmt"
	"strings"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/agent"
	friendspb "github.com/wujunhui99/agents_im_protocol/friends/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Client wraps friends-rpc.
type Client struct {
	conn         *grpc.ClientConn
	client       friendspb.FriendsClient
	serviceToken string
}

// New dials friends-rpc.
func New(addr, serviceToken string) (*Client, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil, fmt.Errorf("socialclient: address is required")
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("socialclient: dial %s: %w", addr, err)
	}
	return &Client{conn: conn, client: friendspb.NewFriendsClient(conn), serviceToken: serviceToken}, nil
}

// Close releases the connection.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// RequestFriend makes the Agent the requester: the target human receives a
// normal pending request and must accept/reject it. Exactly one explicit target
// is allowed per call; there is no directory search/iteration here.
func (c *Client) RequestFriend(ctx context.Context, agentID, targetRef string) (string, error) {
	if c == nil || c.client == nil {
		return "", fmt.Errorf("socialclient: not configured")
	}
	callCtx := ctx
	if c.serviceToken != "" {
		callCtx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+c.serviceToken)
	}
	response, err := c.client.AddFriend(callCtx, &friendspb.AddFriendRequest{
		UserId:   agentID,
		FriendId: targetRef,
	})
	if err != nil {
		if status.Code(err) == codes.ResourceExhausted {
			return "", agent.ErrFriendRequestRateLimited
		}
		return "", fmt.Errorf("socialclient: add friend %s: %w", targetRef, err)
	}
	return response.GetFriendship().GetStatus(), nil
}

// AcceptIncoming accepts every pending incoming request addressed to agentID and
// returns how many were accepted. Errors are aggregated so one bad row does not
// stop the rest of the batch.
func (c *Client) AcceptIncoming(ctx context.Context, agentID string) (int, error) {
	if c == nil || c.client == nil {
		return 0, fmt.Errorf("socialclient: not configured")
	}
	callCtx := ctx
	if c.serviceToken != "" {
		callCtx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+c.serviceToken)
	}
	response, err := c.client.ListFriendRequests(callCtx, &friendspb.ListFriendRequestsRequest{UserId: agentID})
	if err != nil {
		return 0, fmt.Errorf("socialclient: list friend requests: %w", err)
	}
	accepted := 0
	var firstErr error
	for _, friendship := range response.GetIncoming() {
		if friendship.GetStatus() != "pending" {
			continue
		}
		requester := strings.TrimSpace(friendship.GetUserId())
		if requester == "" {
			continue
		}
		if _, err := c.client.AcceptFriendRequest(callCtx, &friendspb.FriendRequestDecisionRequest{
			UserId:   agentID,
			FriendId: requester,
		}); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("socialclient: accept request from %s: %w", requester, err)
			}
			continue
		}
		accepted++
	}
	return accepted, firstErr
}
