package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
)

const listenerInboxTemplate = "agents-im://listeners/{listener_id}/inbox"

func (s *Server) registerResources() {
	s.mcpServer.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: listenerInboxTemplate,
		Name:        "listener_inbox",
		Description: "Per-session inbox for an agents_im MCP listener_id. " +
			"Subscribe or call await_inbox; on update, pull_messages for message bodies.",
		MIMEType: "application/json",
	}, s.readListenerInbox)
}

func (s *Server) readListenerInbox(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	session, ok := auth.SessionFrom(ctx)
	if !ok {
		return nil, fmt.Errorf("authenticated agent is required")
	}
	listenerID, err := parseListenerInboxURI(req.Params.URI)
	if err != nil {
		return nil, err
	}
	if s.listeners == nil {
		return nil, fmt.Errorf("listener store is not configured")
	}
	item, err := s.listeners.GetListener(ctx, session.AgentID, listenerID)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, fmt.Errorf("listener not registered")
	}
	groups, err := s.listeners.ListGroupListens(ctx, session.AgentID, listenerID)
	if err != nil {
		return nil, err
	}
	groupIDs := make([]string, 0, len(groups))
	for _, g := range groups {
		groupIDs = append(groupIDs, g.GroupID)
	}
	payload, _ := json.Marshal(map[string]any{
		"listener_id":    item.ListenerID,
		"private_listen": item.PrivateListen,
		"group_ids":      groupIDs,
		"inbox_uri":      inboxURI(item.ListenerID),
		"note":           "resource updates signal new matching messages; use pull_messages or await_inbox for delivery",
	})
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      req.Params.URI,
			MIMEType: "application/json",
			Text:     string(payload),
		}},
	}, nil
}

func parseListenerInboxURI(uri string) (string, error) {
	const prefix = "agents-im://listeners/"
	const suffix = "/inbox"
	if !strings.HasPrefix(uri, prefix) || !strings.HasSuffix(uri, suffix) {
		return "", fmt.Errorf("unsupported resource uri")
	}
	listenerID := strings.TrimSuffix(strings.TrimPrefix(uri, prefix), suffix)
	listenerID = strings.Trim(listenerID, "/")
	if err := validateListenerID(listenerID); err != nil {
		return "", err
	}
	return listenerID, nil
}
