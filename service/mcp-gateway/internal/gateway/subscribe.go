package gateway

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
)

func boolPtr(v bool) *bool { return &v }

func (s *Server) handleResourceSubscribe(ctx context.Context, req *mcp.SubscribeRequest) error {
	session, ok := auth.SessionFrom(ctx)
	if !ok {
		return fmt.Errorf("authenticated agent is required")
	}
	if req == nil || req.Params == nil {
		return fmt.Errorf("subscribe params required")
	}
	listenerID, err := parseListenerInboxURI(req.Params.URI)
	if err != nil {
		return err
	}
	if s.listeners == nil {
		return fmt.Errorf("listener store is not configured")
	}
	item, err := s.listeners.GetListener(ctx, session.AgentID, listenerID)
	if err != nil {
		return err
	}
	if item == nil {
		return fmt.Errorf("listener not registered")
	}
	_ = strings.TrimSpace(listenerID)
	return nil
}


func (s *Server) handleResourceUnsubscribe(ctx context.Context, req *mcp.UnsubscribeRequest) error {
	// Stateless gateway: subscription state lives in the SDK session for the
	// duration of subscriptions/listen. Nothing durable to clear here.
	_ = ctx
	_ = req
	_ = s
	return nil
}
