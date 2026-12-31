package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

func (s *Server) registerListenerTools() {
	addTool(s, toolSpec{
		Name:  "register_listener",
		Title: "Register inbox listener",
		Description: "Register this host session's listener_id under the authenticated agent account. " +
			"The server cannot infer DSH/Trae/Grok session ids; the client must supply a stable listener_id " +
			"(8-128 chars). Returns the inbox resource URI to subscribe or await.",
		Scope:       scope.MessageRead,
		InputSchema: registerListenerSchema(),
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.registerListener)

	addTool(s, toolSpec{
		Name:  "set_private_listen",
		Title: "Set private listening",
		Description: "Enable or disable private-chat listening for a listener_id. " +
			"Only one private listener is kept per agent account; a later enable replaces the previous one. " +
			"When listening, new 1:1 messages are pushed/awaitable on this listener. " +
			"When not listening, messages stay in the account inbox and pull_messages still works.",
		Scope:       scope.MessageRead,
		InputSchema: setPrivateListenSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.setPrivateListen)

	addTool(s, toolSpec{
		Name:  "set_group_listen",
		Title: "Set group listening",
		Description: "Enable or disable listening for one grp_ group on a listener_id. " +
			"Private listen and group listen may use the same or different listener_ids. " +
			"The agent must already be a group member.",
		Scope:       scope.MessageRead,
		InputSchema: setGroupListenSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.setGroupListen)

	addTool(s, toolSpec{
		Name:        "get_listener",
		Title:       "Get listener settings",
		Description: "Read the listen preferences for a listener_id: private_listen flag and bound groups.",
		Scope:       scope.MessageRead,
		InputSchema: getListenerSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getListener)

	addTool(s, toolSpec{
		Name:  "await_inbox",
		Title: "Wait for inbox messages",
		Description: "Block until this listener_id has a matching new message (private and/or bound groups) " +
			"or timeout_seconds elapses (default 25, max 55). " +
			"Returns conversation ids whose max_seq advanced past the provided cursors. " +
			"This is the practical delivery path for tool-only MCP clients that cannot hold subscriptions/listen. " +
			"After a hit, call pull_messages for message bodies. Disconnect does not lose messages.",
		Scope:       scope.MessageRead,
		InputSchema: awaitInboxSchema(),
		ReadOnly:    true,
		Destructive: false,
		OpenWorld:   false,
	}, s.awaitInbox)
}

type registerListenerInput struct {
	ListenerID string `json:"listener_id"`
}

type registerListenerOutput struct {
	ListenerID string `json:"listener_id"`
	InboxURI   string `json:"inbox_uri"`
}

type setPrivateListenInput struct {
	ListenerID string `json:"listener_id"`
	Listen     bool   `json:"listen"`
}

type setPrivateListenOutput struct {
	ListenerID    string `json:"listener_id"`
	PrivateListen bool   `json:"private_listen"`
	InboxURI      string `json:"inbox_uri"`
}

type setGroupListenInput struct {
	ListenerID string `json:"listener_id"`
	GroupID    string `json:"group_id"`
	Listen     bool   `json:"listen"`
}

type setGroupListenOutput struct {
	ListenerID string `json:"listener_id"`
	GroupID    string `json:"group_id"`
	Listening  bool   `json:"listening"`
}

type getListenerInput struct {
	ListenerID string `json:"listener_id"`
}

type getListenerOutput struct {
	ListenerID    string   `json:"listener_id"`
	PrivateListen bool     `json:"private_listen"`
	GroupIDs      []string `json:"group_ids"`
	InboxURI      string   `json:"inbox_uri"`
}

type awaitInboxCursor struct {
	ConversationID string `json:"conversation_id"`
	MaxSeq         int64  `json:"max_seq"`
}

type awaitInboxInput struct {
	ListenerID     string             `json:"listener_id"`
	TimeoutSeconds int64              `json:"timeout_seconds"`
	Cursors        []awaitInboxCursor `json:"cursors"`
}

type awaitInboxHit struct {
	ConversationID string `json:"conversation_id"`
	MaxSeq         int64  `json:"max_seq"`
	ChatType       string `json:"chat_type"`
}

type awaitInboxOutput struct {
	TimedOut bool            `json:"timed_out"`
	Hits     []awaitInboxHit `json:"hits"`
}

func inboxURI(listenerID string) string {
	return "agents-im://listeners/" + strings.TrimSpace(listenerID) + "/inbox"
}

func validateListenerID(listenerID string) error {
	listenerID = strings.TrimSpace(listenerID)
	if len(listenerID) < 8 || len(listenerID) > 128 {
		return apperror.InvalidArgument("listener_id must be 8-128 characters")
	}
	for _, r := range listenerID {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return apperror.InvalidArgument("listener_id may only contain letters, digits, _-.")
	}
	return nil
}

func (s *Server) registerListener(ctx context.Context, in registerListenerInput, session auth.Session) (registerListenerOutput, error) {
	if err := validateListenerID(in.ListenerID); err != nil {
		return registerListenerOutput{}, err
	}
	if s.listeners == nil {
		return registerListenerOutput{}, apperror.Internal("listener store is not configured")
	}
	if _, err := s.listeners.UpsertListener(ctx, session.AgentID, in.ListenerID, nil); err != nil {
		return registerListenerOutput{}, apperror.Internal("failed to register listener")
	}
	return registerListenerOutput{
		ListenerID: strings.TrimSpace(in.ListenerID),
		InboxURI:   inboxURI(in.ListenerID),
	}, nil
}

func (s *Server) setPrivateListen(ctx context.Context, in setPrivateListenInput, session auth.Session) (setPrivateListenOutput, error) {
	if err := validateListenerID(in.ListenerID); err != nil {
		return setPrivateListenOutput{}, err
	}
	if s.listeners == nil {
		return setPrivateListenOutput{}, apperror.Internal("listener store is not configured")
	}
	listen := in.Listen
	item, err := s.listeners.UpsertListener(ctx, session.AgentID, in.ListenerID, &listen)
	if err != nil {
		return setPrivateListenOutput{}, apperror.Internal("failed to update private listen")
	}
	return setPrivateListenOutput{
		ListenerID:    item.ListenerID,
		PrivateListen: item.PrivateListen,
		InboxURI:      inboxURI(item.ListenerID),
	}, nil
}

func (s *Server) setGroupListen(ctx context.Context, in setGroupListenInput, session auth.Session) (setGroupListenOutput, error) {
	if err := validateListenerID(in.ListenerID); err != nil {
		return setGroupListenOutput{}, err
	}
	groupID := strings.TrimSpace(in.GroupID)
	if !backend.IsGroupPublicID(groupID) {
		return setGroupListenOutput{}, apperror.InvalidArgument("group_id must be a grp_ public id")
	}
	if s.listeners == nil {
		return setGroupListenOutput{}, apperror.Internal("listener store is not configured")
	}
	if s.backend == nil {
		return setGroupListenOutput{}, apperror.Internal("backend is not configured")
	}
	members, err := s.backend.ListGroupMembers(ctx, session.AgentID, groupID)
	if err != nil {
		return setGroupListenOutput{}, err
	}
	isMember := false
	for _, m := range members {
		if m.UserID == session.AgentID {
			isMember = true
			break
		}
	}
	if !isMember {
		return setGroupListenOutput{}, apperror.Forbidden("only group members can listen to a group")
	}
	if err := s.listeners.SetGroupListen(ctx, session.AgentID, in.ListenerID, groupID, in.Listen); err != nil {
		return setGroupListenOutput{}, apperror.Internal("failed to update group listen")
	}
	return setGroupListenOutput{
		ListenerID: strings.TrimSpace(in.ListenerID),
		GroupID:    groupID,
		Listening:  in.Listen,
	}, nil
}

func (s *Server) getListener(ctx context.Context, in getListenerInput, session auth.Session) (getListenerOutput, error) {
	if err := validateListenerID(in.ListenerID); err != nil {
		return getListenerOutput{}, err
	}
	if s.listeners == nil {
		return getListenerOutput{}, apperror.Internal("listener store is not configured")
	}
	item, err := s.listeners.GetListener(ctx, session.AgentID, in.ListenerID)
	if err != nil {
		return getListenerOutput{}, apperror.Internal("failed to load listener")
	}
	if item == nil {
		return getListenerOutput{}, apperror.NotFound("listener not registered")
	}
	groups, err := s.listeners.ListGroupListens(ctx, session.AgentID, in.ListenerID)
	if err != nil {
		return getListenerOutput{}, apperror.Internal("failed to list group listens")
	}
	groupIDs := make([]string, 0, len(groups))
	for _, g := range groups {
		groupIDs = append(groupIDs, g.GroupID)
	}
	return getListenerOutput{
		ListenerID:    item.ListenerID,
		PrivateListen: item.PrivateListen,
		GroupIDs:      groupIDs,
		InboxURI:      inboxURI(item.ListenerID),
	}, nil
}

func (s *Server) awaitInbox(ctx context.Context, in awaitInboxInput, session auth.Session) (awaitInboxOutput, error) {
	if err := validateListenerID(in.ListenerID); err != nil {
		return awaitInboxOutput{}, err
	}
	if s.listeners == nil || s.backend == nil {
		return awaitInboxOutput{}, apperror.Internal("listener store/backend is not configured")
	}
	timeout := in.TimeoutSeconds
	if timeout <= 0 {
		timeout = 25
	}
	if timeout > 55 {
		return awaitInboxOutput{}, apperror.InvalidArgument("timeout_seconds must be <= 55")
	}
	cursorMap := map[string]int64{}
	for _, c := range in.Cursors {
		cid := strings.TrimSpace(c.ConversationID)
		if !backend.ValidConversationID(cid) {
			return awaitInboxOutput{}, apperror.InvalidArgument("cursors.conversation_id must use public conversation form")
		}
		cursorMap[cid] = c.MaxSeq
	}

	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		hits, err := s.collectInboxHits(ctx, session.AgentID, in.ListenerID, cursorMap)
		if err != nil {
			return awaitInboxOutput{}, err
		}
		if len(hits) > 0 {
			return awaitInboxOutput{TimedOut: false, Hits: hits}, nil
		}
		if time.Now().After(deadline) {
			return awaitInboxOutput{TimedOut: true, Hits: []awaitInboxHit{}}, nil
		}
		timer := time.NewTimer(800 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return awaitInboxOutput{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *Server) collectInboxHits(ctx context.Context, userID, listenerID string, cursors map[string]int64) ([]awaitInboxHit, error) {
	item, err := s.listeners.GetListener(ctx, userID, listenerID)
	if err != nil {
		return nil, apperror.Internal("failed to load listener")
	}
	if item == nil {
		return nil, apperror.NotFound("listener not registered")
	}
	states, err := s.backend.ConversationStates(ctx, userID, nil)
	if err != nil {
		return nil, err
	}
	groupSet := map[string]struct{}{}
	if groups, err := s.listeners.ListGroupListens(ctx, userID, listenerID); err == nil {
		for _, g := range groups {
			groupSet[g.GroupID] = struct{}{}
		}
	}
	hits := make([]awaitInboxHit, 0)
	for _, st := range states {
		cid := st.ConversationID
		prev, watched := cursors[cid]
		// Without an explicit cursor, treat max_seq as baseline only when >0 and
		// the client asked to watch all by omitting cursors entirely? Prefer:
		// if cursors provided, only those keys; if empty, any matching listen with max_seq>0
		// that is "new" relative to 0 is too noisy. Require cursors OR detect unread.
		chatType := ""
		matched := false
		switch {
		case strings.HasPrefix(cid, "single:"):
			if item.PrivateListen {
				matched = true
				chatType = "single"
			}
		case strings.HasPrefix(cid, "group:"):
			gid := strings.TrimPrefix(cid, "group:")
			if _, ok := groupSet[gid]; ok {
				matched = true
				chatType = "group"
			}
		}
		if !matched {
			continue
		}
		if len(cursors) > 0 {
			if !watched {
				continue
			}
			if st.MaxSeq <= prev {
				continue
			}
		} else if st.UnreadCount <= 0 {
			// No cursors: surface conversations with unread peer messages.
			continue
		}
		hits = append(hits, awaitInboxHit{
			ConversationID: cid,
			MaxSeq:         st.MaxSeq,
			ChatType:       chatType,
		})
	}
	return hits, nil
}

// ensure json import used when encoding optional debug payloads in tests.
var _ = json.Marshal
