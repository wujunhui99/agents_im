package gateway

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

const (
	defaultPullLimit int32 = 50
	maxPullLimit     int32 = 100
)

// registerTools registers the P1 minimal tool set. Each tool maps onto an
// existing domain RPC; the sender is always the token subject and every output
// field is a public id.
func (s *Server) registerTools() {
	addTool(s, toolSpec{
		Name:  "send_message",
		Title: "Send message",
		Description: "Send a chat message as this agent. `to` is a hum_/agt_ account " +
			"(direct message) or a grp_ group id. `client_msg_id` is REQUIRED and makes retries " +
			"idempotent: a retry returns the original message with deduplicated=true. " +
			"contents: text (default), at (JSON with text+atUserList), image/file (JSON media ref; " +
			"upload the media first with create_upload_intent + complete_upload and reference its media_id). A fresh send on the async write path ACKs with " +
			"seq=0 and pending=true: the message is durably queued and the real seq is assigned " +
			"asynchronously -- read it later with pull_messages or get_conversation_seqs. A retried " +
			"send with the same client_msg_id is deduplicated=true and NEVER pending=true: the " +
			"message already exists, and when its seq is still 0 (async path) fetch the assigned " +
			"seq with pull_messages or get_conversation_seqs. deduplicated=true takes precedence " +
			"over pending.",
		Scope:       scope.MessageWrite,
		InputSchema: sendMessageSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.sendMessage)

	addTool(s, toolSpec{
		Name:  "pull_messages",
		Title: "Pull messages",
		Description: "Pull messages from one conversation in ascending or descending seq order. " +
			"`conversation_id` uses the public form group:<grp_...> / single:<hum_/agt_>:<hum_/agt_>. " +
			"`limit` defaults to 50 and must be 1-100. The response also carries the conversation's " +
			"has_read_seq/unread_count when available, so no extra get_conversation_seqs call is needed. " +
			"unread_count counts peer-authored messages only; your own sends never count.",
		Scope:       scope.MessageRead,
		InputSchema: pullMessagesSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.pullMessages)

	addTool(s, toolSpec{
		Name:  "list_conversations",
		Title: "List conversations",
		Description: "List every conversation visible to this agent with its max/has-read seq, " +
			"unread count and last message.",
		Scope:       scope.MessageRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listConversations)

	addTool(s, toolSpec{
		Name:        "get_conversation_seqs",
		Title:       "Get conversation sequence state",
		Description: "Read the seq state (max/has-read/unread, last message) for specific conversations. `conversation_ids` must not be empty; use list_conversations for every conversation. unread_count counts peer-authored messages only; your own sends never count.",
		Scope:       scope.MessageRead,
		InputSchema: getConversationSeqsSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getConversationSeqs)

	addTool(s, toolSpec{
		Name:  "mark_conversation_read",
		Title: "Mark conversation as read",
		Description: "Advance this agent's read watermark in one conversation. This is the ONLY tool that " +
			"moves has_read_seq: sending a message never marks the peer's messages read. A request below " +
			"the current watermark is a no-op and returns updated=false with reason=below_current; a repeat " +
			"of the current watermark returns reason=already_current.",
		Scope:       scope.MessageWrite,
		InputSchema: markConversationReadSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.markConversationRead)

	addTool(s, toolSpec{
		Name:        "list_groups",
		Title:       "List groups",
		Description: "List the groups this agent is an active member of.",
		Scope:       scope.GroupRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listGroups)

	addTool(s, toolSpec{
		Name:        "list_group_members",
		Title:       "List group members",
		Description: "List the active members of one group the agent belongs to.",
		Scope:       scope.GroupRead,
		InputSchema: listGroupMembersSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listGroupMembers)

	addTool(s, toolSpec{
		Name:        "list_contacts",
		Title:       "List contacts",
		Description: "List this agent's accepted contacts (friends) with public ids, display names and (for Agent contacts) their card fields (email, description, capabilities, model, visibility). Same-owner agent siblings and org auto-connected Agents are always included automatically.",
		Scope:       scope.ContactRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listContacts)

	addTool(s, toolSpec{
		Name:  "list_my_agents",
		Title: "List my agents",
		Description: "List every Agent identity owned by the same human owner as this agent, including itself. " +
			"Each entry carries the agt_ public id, display name, email, description/capabilities/model/avatar/visibility and relation (self or sibling). " +
			"Ownerless/standalone agents return only themselves. Same-owner agents are automatically contacts " +
			"(friends) and can DM each other without a friend request.",
		Scope:       scope.ContactRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listMyAgents)

	s.registerFriendTools()
	s.registerAgentCardTools()
	s.registerGroupWriteTools()
	s.registerListenerTools()
	s.registerMailTools()
	s.registerUserCapabilityTools()
	s.registerMailBillingTools()
}

type sendMessageInput struct {
	To              string `json:"to"`
	Content         string `json:"content"`
	ContentType     string `json:"content_type"`
	ClientMessageID string `json:"client_msg_id"`
}

type sendMessageOutput struct {
	Message      backend.Message `json:"message"`
	Deduplicated bool            `json:"deduplicated"`
	// Pending is true only for a FRESH, seq-less ACK (message.seq == 0): the
	// message is durably queued on the async write path and the consumer
	// assigns the real seq later. A deduplicated retry is never pending: the
	// original send already exists (N2). When such a retry still carries seq=0
	// the assigned seq must be fetched with pull_messages /
	// get_conversation_seqs; deduplicated=true takes precedence over pending.
	Pending bool `json:"pending"`
}

func (s *Server) sendMessage(ctx context.Context, in sendMessageInput, session auth.Session) (sendMessageOutput, error) {
	if s.backend == nil {
		return sendMessageOutput{}, apperror.Internal("message backend is not configured")
	}
	to := strings.TrimSpace(in.To)
	if to == "" {
		return sendMessageOutput{}, apperror.InvalidArgumentField("to is required", "to")
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return sendMessageOutput{}, apperror.InvalidArgumentField("content must not be empty", "content")
	}
	clientMessageID := strings.TrimSpace(in.ClientMessageID)
	if clientMessageID == "" {
		return sendMessageOutput{}, apperror.InvalidArgumentField("client_msg_id is required", "client_msg_id")
	}
	contentType := strings.ToLower(strings.TrimSpace(in.ContentType))
	if contentType == "" {
		contentType = "text"
	}
	if !validContentType(contentType) {
		return sendMessageOutput{}, apperror.InvalidArgumentField("content_type must be one of text, image, file, at", "content_type")
	}

	input := backend.SendMessageInput{
		SenderID:        session.AgentID,
		Content:         in.Content,
		ContentType:     contentType,
		ClientMessageID: clientMessageID,
	}
	switch {
	case backend.IsGroupPublicID(to):
		input.GroupID = to
		input.ChatType = "group"
	case backend.IsAccountPublicID(to):
		input.ReceiverID = to
		input.ChatType = "single"
	default:
		return sendMessageOutput{}, apperror.InvalidArgumentField(recipientError(to), "to")
	}
	message, deduplicated, err := s.backend.SendMessage(ctx, input)
	if err != nil {
		return sendMessageOutput{}, rewriteRecipientNotFound(err)
	}
	return sendMessageOutput{
		Message:      *message,
		Deduplicated: deduplicated,
		// A deduplicated send already exists, so it is never a new pending
		// write even when the async snapshot is seq-less (N2). The seq on a
		// deduplicated async ACK may still be 0; callers resolve it with
		// pull_messages / get_conversation_seqs.
		Pending: message.Seq == 0 && !deduplicated,
	}, nil
}

// rewriteRecipientNotFound maps the RPC's internal field name back to the tool's
// `to` argument (B4): a well-formed but unknown recipient surfaces as
// "NOT_FOUND: receiver_id not found", which is meaningless to an MCP client that
// only ever passed `to`.
func rewriteRecipientNotFound(err error) error {
	appErr := apperror.From(err)
	if appErr == nil || appErr.Code != apperror.CodeNotFound {
		return err
	}
	switch appErr.Message {
	case "receiver_id not found", "group_id not found":
		return apperror.NotFound("to not found").WithField("to")
	default:
		return err
	}
}

// validContentType mirrors the domain enum (model.ParseContentType). image/file
// need an already-uploaded media object and at needs the text+atUserList JSON;
// those shapes are documented in the schema and validated by the domain.
func validContentType(value string) bool {
	switch value {
	case "text", "image", "file", "at":
		return true
	default:
		return false
	}
}

// recipientError names the precise malformed shape instead of claiming the id is
// not an account/group at all (B4: "agt_..." is an account prefix, just the
// wrong body).
func recipientError(to string) string {
	switch {
	case strings.HasPrefix(to, "hum_"), strings.HasPrefix(to, "agt_"):
		return "invalid account id: expected hum_ or agt_ followed by exactly 22 base62 characters"
	case strings.HasPrefix(to, "grp_"):
		return "invalid group id: expected grp_ followed by exactly 22 base62 characters"
	default:
		return "to must be a hum_/agt_ account id (22 base62 characters after the prefix) or a grp_ group id"
	}
}

type pullMessagesInput struct {
	ConversationID string `json:"conversation_id"`
	FromSeq        int64  `json:"from_seq"`
	ToSeq          int64  `json:"to_seq"`
	// Limit is a pointer so "omitted" (default 50) is distinguishable from an
	// explicit 0, which must be rejected instead of returning everything (N4).
	Limit *int32 `json:"limit"`
	Order string `json:"order"`
}

type pullMessagesOutput struct {
	Messages    []backend.Message `json:"messages"`
	IsEnd       bool              `json:"is_end"`
	NextSeq     int64             `json:"next_seq"`
	HasReadSeq  *int64            `json:"has_read_seq,omitempty"`
	UnreadCount *int64            `json:"unread_count,omitempty"`
}

func (s *Server) pullMessages(ctx context.Context, in pullMessagesInput, session auth.Session) (pullMessagesOutput, error) {
	if s.backend == nil {
		return pullMessagesOutput{}, apperror.Internal("message backend is not configured")
	}
	conversationID := strings.TrimSpace(in.ConversationID)
	if conversationID == "" {
		return pullMessagesOutput{}, apperror.InvalidArgumentField("conversation_id is required", "conversation_id")
	}
	if !backend.ValidConversationID(conversationID) {
		return pullMessagesOutput{}, apperror.InvalidArgumentField("conversation_id must be group:<grp_...> or single:<hum_/agt_>:<hum_/agt_>", "conversation_id")
	}
	order := strings.ToLower(strings.TrimSpace(in.Order))
	if order != "" && order != "asc" && order != "desc" {
		return pullMessagesOutput{}, apperror.InvalidArgumentField("order must be asc or desc", "order")
	}
	if order == "" {
		order = "asc"
	}
	limit := defaultPullLimit
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 1 || limit > maxPullLimit {
		return pullMessagesOutput{}, apperror.InvalidArgumentField("limit must be between 1 and 100", "limit")
	}
	if in.FromSeq < 0 {
		return pullMessagesOutput{}, apperror.InvalidArgumentField("from_seq must be non-negative", "from_seq")
	}
	if in.ToSeq < 0 {
		return pullMessagesOutput{}, apperror.InvalidArgumentField("to_seq must be non-negative", "to_seq")
	}
	messages, isEnd, nextSeq, err := s.backend.PullMessages(ctx, backend.PullMessagesInput{
		UserID:         session.AgentID,
		ConversationID: conversationID,
		FromSeq:        in.FromSeq,
		ToSeq:          in.ToSeq,
		Limit:          limit,
		Order:          order,
	})
	if err != nil {
		return pullMessagesOutput{}, err
	}
	out := pullMessagesOutput{Messages: messages, IsEnd: isEnd, NextSeq: nextSeq}
	// Best-effort state hint: the pull already succeeded, so a state lookup
	// failure must not turn it into an error.
	if states, stateErr := s.backend.ConversationStates(ctx, session.AgentID, []string{conversationID}); stateErr == nil {
		for i := range states {
			if states[i].ConversationID != conversationID {
				continue
			}
			hasRead := states[i].HasReadSeq
			unread := states[i].UnreadCount
			out.HasReadSeq = &hasRead
			out.UnreadCount = &unread
			break
		}
	}
	return out, nil
}

type emptyInput struct{}

type conversationListOutput struct {
	Conversations []backend.ConversationState `json:"conversations"`
}

func (s *Server) listConversations(ctx context.Context, _ emptyInput, session auth.Session) (conversationListOutput, error) {
	if s.backend == nil {
		return conversationListOutput{}, apperror.Internal("message backend is not configured")
	}
	states, err := s.backend.ConversationStates(ctx, session.AgentID, nil)
	if err != nil {
		return conversationListOutput{}, err
	}
	return conversationListOutput{Conversations: states}, nil
}

type getConversationSeqsInput struct {
	ConversationIDs []string `json:"conversation_ids"`
}

type conversationSeqsOutput struct {
	Conversations []backend.ConversationState `json:"conversations"`
}

func (s *Server) getConversationSeqs(ctx context.Context, in getConversationSeqsInput, session auth.Session) (conversationSeqsOutput, error) {
	if s.backend == nil {
		return conversationSeqsOutput{}, apperror.Internal("message backend is not configured")
	}
	if len(in.ConversationIDs) == 0 {
		return conversationSeqsOutput{}, apperror.InvalidArgumentField("conversation_ids must not be empty", "conversation_ids")
	}
	ids := make([]string, 0, len(in.ConversationIDs))
	for _, raw := range in.ConversationIDs {
		id := strings.TrimSpace(raw)
		if !backend.ValidConversationID(id) {
			return conversationSeqsOutput{}, apperror.InvalidArgumentField("invalid conversation_id: "+raw, "conversation_ids")
		}
		ids = append(ids, id)
	}
	states, err := s.backend.ConversationStates(ctx, session.AgentID, ids)
	if err != nil {
		return conversationSeqsOutput{}, err
	}
	return conversationSeqsOutput{Conversations: states}, nil
}

type markConversationReadInput struct {
	ConversationID string `json:"conversation_id"`
	HasReadSeq     int64  `json:"has_read_seq"`
}

type markConversationReadOutput struct {
	ConversationID string `json:"conversation_id"`
	HasReadSeq     int64  `json:"has_read_seq"`
	MaxSeq         int64  `json:"max_seq"`
	UnreadCount    int64  `json:"unread_count"`
	Updated        bool   `json:"updated"`
	// Reason explains a non-applied mark: "below_current" when the request is
	// behind the stored watermark, "already_current" when it repeats it, empty
	// when the watermark advanced.
	Reason string `json:"reason,omitempty"`
}

func (s *Server) markConversationRead(ctx context.Context, in markConversationReadInput, session auth.Session) (markConversationReadOutput, error) {
	if s.backend == nil {
		return markConversationReadOutput{}, apperror.Internal("message backend is not configured")
	}
	conversationID := strings.TrimSpace(in.ConversationID)
	if conversationID == "" {
		return markConversationReadOutput{}, apperror.InvalidArgumentField("conversation_id is required", "conversation_id")
	}
	if !backend.ValidConversationID(conversationID) {
		return markConversationReadOutput{}, apperror.InvalidArgumentField("conversation_id must be group:<grp_...> or single:<hum_/agt_>:<hum_/agt_>", "conversation_id")
	}
	if in.HasReadSeq < 0 {
		return markConversationReadOutput{}, apperror.InvalidArgumentField("has_read_seq must be non-negative", "has_read_seq")
	}
	state, updated, err := s.backend.MarkConversationRead(ctx, session.AgentID, conversationID, in.HasReadSeq)
	if err != nil {
		return markConversationReadOutput{}, err
	}
	reason := ""
	if !updated {
		if in.HasReadSeq < state.HasReadSeq {
			reason = "below_current"
		} else {
			reason = "already_current"
		}
	}
	return markConversationReadOutput{
		ConversationID: state.ConversationID,
		HasReadSeq:     state.HasReadSeq,
		MaxSeq:         state.MaxSeq,
		UnreadCount:    state.UnreadCount,
		Updated:        updated,
		Reason:         reason,
	}, nil
}

type listGroupsOutput struct {
	Groups []backend.Group `json:"groups"`
}

func (s *Server) listGroups(ctx context.Context, _ emptyInput, session auth.Session) (listGroupsOutput, error) {
	if s.backend == nil {
		return listGroupsOutput{}, apperror.Internal("group backend is not configured")
	}
	groups, err := s.backend.ListGroups(ctx, session.AgentID)
	if err != nil {
		return listGroupsOutput{}, err
	}
	return listGroupsOutput{Groups: groups}, nil
}

type listGroupMembersInput struct {
	GroupID string `json:"group_id"`
}

type listGroupMembersOutput struct {
	Members []backend.GroupMember `json:"members"`
}

func (s *Server) listGroupMembers(ctx context.Context, in listGroupMembersInput, session auth.Session) (listGroupMembersOutput, error) {
	if s.backend == nil {
		return listGroupMembersOutput{}, apperror.Internal("group backend is not configured")
	}
	groupID := strings.TrimSpace(in.GroupID)
	if groupID == "" {
		return listGroupMembersOutput{}, apperror.InvalidArgumentField("group_id is required", "group_id")
	}
	if !backend.IsGroupPublicID(groupID) {
		return listGroupMembersOutput{}, apperror.InvalidArgumentField("group_id must be a grp_ public id with 22 base62 characters", "group_id")
	}
	members, err := s.backend.ListGroupMembers(ctx, session.AgentID, groupID)
	if err != nil {
		return listGroupMembersOutput{}, err
	}
	return listGroupMembersOutput{Members: members}, nil
}

type listContactsOutput struct {
	Contacts []backend.Contact `json:"contacts"`
}

func (s *Server) listContacts(ctx context.Context, _ emptyInput, session auth.Session) (listContactsOutput, error) {
	if s.backend == nil {
		return listContactsOutput{}, apperror.Internal("contact backend is not configured")
	}
	contacts, err := s.backend.ListContacts(ctx, session.AgentID)
	if err != nil {
		return listContactsOutput{}, err
	}
	return listContactsOutput{Contacts: contacts}, nil
}
