// Package msgclient sends assistant replies through the existing message-rpc.
//
// The runtime never writes the messages table directly: a reply enters the IM
// pipeline exactly like a human message (ACL, seq allocation, state projection,
// delivery, WebSocket push), with message_origin=ai and agent metadata so the
// client can render the [AI] badge and the server can prevent recursive
// agent-to-agent loops.
package msgclient

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/agent"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// Client wraps the message-rpc Msg client.
type Client struct {
	conn         *grpc.ClientConn
	client       msgpb.MsgClient
	serviceToken string
}

// Config configures the client.
type Config struct {
	Addr         string
	ServiceToken string
	DialTimeout  time.Duration
}

// New dials message-rpc. The service token is attached as an authorization
// header for future per-service auth; message-rpc currently trusts in-cluster
// callers, so the header is additive.
func New(ctx context.Context, cfg Config) (*Client, error) {
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		return nil, fmt.Errorf("msgclient: address is required")
	}
	timeout := cfg.DialTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(16<<20)),
	)
	if err != nil {
		return nil, fmt.Errorf("msgclient: dial %s: %w", addr, err)
	}
	client := &Client{conn: conn, client: msgpb.NewMsgClient(conn), serviceToken: strings.TrimSpace(cfg.ServiceToken)}
	pingCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := client.Ping(pingCtx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return client, nil
}

// Ping verifies message-rpc is reachable at startup / readiness.
//
// It checks the gRPC channel state instead of calling GetServerTime: that RPC is
// still a Phase-0 stub in msg-rpc (Unimplemented), so using it as a health
// probe made the runtime crashloop. Channel readiness proves DNS + TCP + HTTP/2
// without depending on a business RPC's implementation status.
func (c *Client) Ping(ctx context.Context) error {
	if c == nil || c.conn == nil {
		return fmt.Errorf("msgclient: not configured")
	}
	c.conn.Connect()
	for {
		state := c.conn.GetState()
		switch state {
		case connectivity.Ready:
			return nil
		case connectivity.Shutdown:
			return fmt.Errorf("msgclient: connection closed")
		}
		if !c.conn.WaitForStateChange(ctx, state) {
			return fmt.Errorf("msgclient: wait for message-rpc connection: %w", ctx.Err())
		}
	}
}

// Close releases the connection.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// SendReply sends the assistant reply and returns its client-facing message id.
func (c *Client) SendReply(ctx context.Context, reply agent.Reply) (string, error) {
	if strings.TrimSpace(reply.AgentID) == "" || strings.TrimSpace(reply.ReceiverID) == "" {
		return "", fmt.Errorf("msgclient: agent_id and receiver_id are required")
	}
	if strings.TrimSpace(reply.Text) == "" {
		return "", fmt.Errorf("msgclient: reply text is empty")
	}
	clientMsgID := "run-" + strings.TrimSpace(reply.RunID)
	callCtx := ctx
	if c.serviceToken != "" {
		callCtx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+c.serviceToken)
	}
	response, err := c.client.SendMessage(callCtx, &msgpb.SendMessageRequest{
		SenderId:              reply.AgentID,
		ReceiverId:            reply.ReceiverID,
		ChatType:              "single",
		ClientMsgId:           clientMsgID,
		ContentType:           "text",
		Content:               reply.Text,
		MessageOrigin:         "ai",
		AgentAccountId:        reply.AgentID,
		TriggerServerMsgId:    reply.TriggerPublicID,
		AgentRunId:            reply.RunID,
		AllowRecursiveTrigger: false,
	})
	if err != nil {
		return "", fmt.Errorf("msgclient: send reply: %w", err)
	}
	message := response.GetMessage()
	if message == nil {
		return "", fmt.Errorf("msgclient: send reply returned no message")
	}
	if public := strings.TrimSpace(message.GetPublicServerMsgId()); public != "" {
		return public, nil
	}
	return message.GetServerMsgId(), nil
}
