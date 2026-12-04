package gateway

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

// registerTools registers the P1 minimal tool set. Each tool maps onto an
// existing domain RPC; the sender is always the token subject and every output
// field is a public id.
func (s *Server) registerTools() {
	addTool(s, toolSpec{
		Name: "send_message",
		Description: "Send a chat message as this agent. `to` is a hum_/agt_ account " +
			"(direct message) or a grp_ group id. `client_msg_id` makes retries idempotent.",
		Scope: scope.MessageWrite,
	}, s.sendMessage)

	addTool(s, toolSpec{
		Name:        "pull_messages",
		Description: "Pull messages from one conversation in ascending or descending seq order. `conversation_id` uses the public form group:<grp_...> / single:<hum_/agt_>:<hum_/agt_>.",
		Scope:       scope.MessageRead,
	}, s.pullMessages)

	addTool(s, toolSpec{
		Name:        "list_conversations",
		Description: "List every conversation visible to this agent with its max/has-read seq, unread count and last message.",
		Scope:       scope.MessageRead,
	}, s.listConversations)

	addTool(s, toolSpec{
		Name:        "get_conversation_seqs",
		Description: "Read the seq state (max/has-read/unread, last message) for specific conversations.",
		Scope:       scope.MessageRead,
	}, s.getConversationSeqs)

	addTool(s, toolSpec{
		Name:        "mark_conversation_read",
		Description: "Advance this agent's read watermark in one conversation.",
		Scope:       scope.MessageWrite,
	}, s.markConversationRead)

	addTool(s, toolSpec{
		Name:        "list_groups",
		Description: "List the groups this agent is an active member of.",
		Scope:       scope.GroupRead,
	}, s.listGroups)

	addTool(s, toolSpec{
		Name:        "list_group_members",
		Description: "List the active members of one group the agent belongs to.",
		Scope:       scope.GroupRead,
	}, s.listGroupMembers)

	addTool(s, toolSpec{
		Name:        "list_contacts",
		Description: "List this agent's accepted contacts (friends) with public ids and display names.",
		Scope:       scope.ContactRead,
	}, s.listContacts)
}

type sendMessageInput struct {
	To              string `json:"to" jsonschema:"recipient public id: hum_..., agt_... for a direct message or grp_... for a group"`
	Content         string `json:"content" jsonschema:"message body"`
	ContentType     string `json:"content_type,omitempty" jsonschema:"text (default), image or file"`
	ClientMessageID string `json:"client_msg_id,omitempty" jsonschema:"idempotency key; retrying with the same value returns the original message"`
}

type sendMessageOutput struct {
	Message      backend.Message `json:"message"`
	Deduplicated bool            `json:"deduplicated"`
}

func (s *Server) sendMessage(ctx context.Context, in sendMessageInput, session auth.Session) (sendMessageOutput, error) {
	if s.backend == nil {
		return sendMessageOutput{}, apperror.Internal("message backend is not configured")
	}
	to := strings.TrimSpace(in.To)
	input := backend.SendMessageInput{
		SenderID:        session.AgentID,
		Content:         in.Content,
		ContentType:     strings.ToLower(strings.TrimSpace(in.ContentType)),
		ClientMessageID: strings.TrimSpace(in.ClientMessageID),
	}
	if input.ContentType == "" {
		input.ContentType = "text"
	}
	switch {
	case backend.IsGroupPublicID(to):
		input.GroupID = to
		input.ChatType = "group"
	case backend.IsAccountPublicID(to):
		input.ReceiverID = to
		input.ChatType = "single"
	default:
		return sendMessageOutput{}, apperror.InvalidArgument("to must be a hum_/agt_ account id or a grp_ group id")
	}
	if strings.TrimSpace(in.Content) == "" {
		return sendMessageOutput{}, apperror.InvalidArgument("content is required")
	}
	message, deduplicated, err := s.backend.SendMessage(ctx, input)
	if err != nil {
		return sendMessageOutput{}, err
	}
	return sendMessageOutput{Message: *message, Deduplicated: deduplicated}, nil
}

type pullMessagesInput struct {
	ConversationID string `json:"conversation_id" jsonschema:"public conversation id: group:<grp_...> or single:<hum_/agt_>:<hum_/agt_>"`
	FromSeq        int64  `json:"from_seq,omitempty" jsonschema:"inclusive lower seq bound (0 = from the beginning)"`
	ToSeq          int64  `json:"to_seq,omitempty" jsonschema:"inclusive upper seq bound (0 = no upper bound)"`
	Limit          int32  `json:"limit,omitempty" jsonschema:"maximum number of messages to return"`
	Order          string `json:"order,omitempty" jsonschema:"asc (default) or desc"`
}

type pullMessagesOutput struct {
	Messages []backend.Message `json:"messages"`
	IsEnd    bool              `json:"is_end"`
	NextSeq  int64             `json:"next_seq"`
}

func (s *Server) pullMessages(ctx context.Context, in pullMessagesInput, session auth.Session) (pullMessagesOutput, error) {
	if s.backend == nil {
		return pullMessagesOutput{}, apperror.Internal("message backend is not configured")
	}
	conversationID := strings.TrimSpace(in.ConversationID)
	if !backend.ValidConversationID(conversationID) {
		return pullMessagesOutput{}, apperror.InvalidArgument("conversation_id must be group:<grp_...> or single:<hum_/agt_>:<hum_/agt_>")
	}
	order := strings.ToLower(strings.TrimSpace(in.Order))
	if order != "" && order != "asc" && order != "desc" {
		return pullMessagesOutput{}, apperror.InvalidArgument("order must be asc or desc")
	}
	if in.Limit < 0 {
		return pullMessagesOutput{}, apperror.InvalidArgument("limit must be non-negative")
	}
	messages, isEnd, nextSeq, err := s.backend.PullMessages(ctx, backend.PullMessagesInput{
		UserID:         session.AgentID,
		ConversationID: conversationID,
		FromSeq:        in.FromSeq,
		ToSeq:          in.ToSeq,
		Limit:          in.Limit,
		Order:          order,
	})
	if err != nil {
		return pullMessagesOutput{}, err
	}
	return pullMessagesOutput{Messages: messages, IsEnd: isEnd, NextSeq: nextSeq}, nil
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
	ConversationIDs []string `json:"conversation_ids" jsonschema:"public conversation ids (group:<grp_...> or single:<hum_/agt_>:<hum_/agt_>)"`
}

type conversationSeqsOutput struct {
	Conversations []backend.ConversationState `json:"conversations"`
}

func (s *Server) getConversationSeqs(ctx context.Context, in getConversationSeqsInput, session auth.Session) (conversationSeqsOutput, error) {
	if s.backend == nil {
		return conversationSeqsOutput{}, apperror.Internal("message backend is not configured")
	}
	if len(in.ConversationIDs) == 0 {
		return conversationSeqsOutput{}, apperror.InvalidArgument("conversation_ids is required")
	}
	ids := make([]string, 0, len(in.ConversationIDs))
	for _, raw := range in.ConversationIDs {
		id := strings.TrimSpace(raw)
		if !backend.ValidConversationID(id) {
			return conversationSeqsOutput{}, apperror.InvalidArgument("invalid conversation_id: " + raw)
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
	ConversationID string `json:"conversation_id" jsonschema:"public conversation id"`
	HasReadSeq     int64  `json:"has_read_seq" jsonschema:"read watermark; must not exceed the conversation max_seq"`
}

type markConversationReadOutput struct {
	ConversationID string `json:"conversation_id"`
	HasReadSeq     int64  `json:"has_read_seq"`
	MaxSeq         int64  `json:"max_seq"`
	UnreadCount    int64  `json:"unread_count"`
	Updated        bool   `json:"updated"`
}

func (s *Server) markConversationRead(ctx context.Context, in markConversationReadInput, session auth.Session) (markConversationReadOutput, error) {
	if s.backend == nil {
		return markConversationReadOutput{}, apperror.Internal("message backend is not configured")
	}
	conversationID := strings.TrimSpace(in.ConversationID)
	if !backend.ValidConversationID(conversationID) {
		return markConversationReadOutput{}, apperror.InvalidArgument("conversation_id must be group:<grp_...> or single:<hum_/agt_>:<hum_/agt_>")
	}
	if in.HasReadSeq < 0 {
		return markConversationReadOutput{}, apperror.InvalidArgument("has_read_seq must be non-negative")
	}
	state, updated, err := s.backend.MarkConversationRead(ctx, session.AgentID, conversationID, in.HasReadSeq)
	if err != nil {
		return markConversationReadOutput{}, err
	}
	return markConversationReadOutput{
		ConversationID: state.ConversationID,
		HasReadSeq:     state.HasReadSeq,
		MaxSeq:         state.MaxSeq,
		UnreadCount:    state.UnreadCount,
		Updated:        updated,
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
	GroupID string `json:"group_id" jsonschema:"public group id (grp_...)"`
}

type listGroupMembersOutput struct {
	Members []backend.GroupMember `json:"members"`
}

func (s *Server) listGroupMembers(ctx context.Context, in listGroupMembersInput, session auth.Session) (listGroupMembersOutput, error) {
	if s.backend == nil {
		return listGroupMembersOutput{}, apperror.Internal("group backend is not configured")
	}
	groupID := strings.TrimSpace(in.GroupID)
	if !backend.IsGroupPublicID(groupID) {
		return listGroupMembersOutput{}, apperror.InvalidArgument("group_id must be a grp_ public id")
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
