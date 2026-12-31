// Package creditclient adapts the payment CreditGranter interface to
// CreditService.Grant over gRPC. It replaces the old Node BFF's
// POST /admin/credit/grant HTTP call.
package creditclient

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	creditv1 "github.com/wujunhui99/agents_im/service/credit/pb/creditv1"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/payment"
)

// Client is the gRPC CreditGranter.
type Client struct {
	rpc   creditv1.CreditClient
	token string
}

// New wraps an existing connection (bufconn in tests, a grpc.ClientConn in
// main). The shared internal token is sent as x-internal-token metadata.
func New(conn grpc.ClientConnInterface, internalToken string) *Client {
	return &Client{rpc: creditv1.NewCreditClient(conn), token: internalToken}
}

func (c *Client) Grant(ctx context.Context, in payment.CreditGrant) error {
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if c.token != "" {
		callCtx = metadata.AppendToOutgoingContext(callCtx, "x-internal-token", c.token)
	}
	expiresAt, err := time.Parse(time.RFC3339, in.ExpiresAt)
	if err != nil {
		return fmt.Errorf("invalid expires_at: %w", err)
	}
	resp, err := c.rpc.Grant(callCtx, &creditv1.GrantRequest{
		OwnerType:      in.OwnerType,
		OwnerId:        in.OwnerID,
		Currency:       in.Currency,
		Amount:         in.Amount,
		GrantKind:      in.GrantKind,
		ExpiresAt:      expiresAt.UTC().Format(time.RFC3339),
		Reason:         in.Reason,
		IdempotencyKey: in.IdempotencyKey,
		OperatorId:     in.OperatorID,
	})
	if err != nil {
		return err
	}
	if resp.GetGrantId() == "" {
		return fmt.Errorf("credit grant response did not include grant_id")
	}
	return nil
}
