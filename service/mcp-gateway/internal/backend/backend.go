// Package backend is the domain boundary of the MCP tools.
//
// Tool inputs/outputs only ever carry public ids (hum_/agt_/grp_/msg_ and the
// public-form conversation id). The RPC implementation maps proto internals to
// these structs and drops anything whose public projection is unavailable, so a
// legacy internal id can never leak through the MCP surface.
package backend

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/publicid"
)

// Message is the public projection of a chat message.
type Message struct {
	ServerMessageID   string `json:"server_msg_id"`
	ClientMessageID   string `json:"client_msg_id,omitempty"`
	ConversationID    string `json:"conversation_id"`
	Seq               int64  `json:"seq"`
	SenderID          string `json:"sender_id"`
	ReceiverID        string `json:"receiver_id,omitempty"`
	GroupID           string `json:"group_id,omitempty"`
	ChatType          string `json:"chat_type"`
	ContentType       string `json:"content_type"`
	Content           string `json:"content"`
	MessageOrigin     string `json:"message_origin,omitempty"`
	MediaURL          string `json:"media_url,omitempty"`
	MediaURLExpiresAt int64  `json:"media_url_expires_at,omitempty"`
	SendTime          int64  `json:"send_time"`
	CreatedAt         int64  `json:"created_at"`
}

// ConversationState is the seq view of one conversation for the authenticated agent.
type ConversationState struct {
	ConversationID string   `json:"conversation_id"`
	MaxSeq         int64    `json:"max_seq"`
	HasReadSeq     int64    `json:"has_read_seq"`
	UnreadCount    int64    `json:"unread_count"`
	MaxSeqTime     int64    `json:"max_seq_time"`
	LastMessage    *Message `json:"last_message,omitempty"`
}

// Group is the public projection of a group.
type Group struct {
	GroupID         string `json:"group_id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	Announcement    string `json:"announcement,omitempty"`
	AvatarURL       string `json:"avatar_url,omitempty"`
	CurrentUserRole string `json:"current_user_role,omitempty"`
	OrgID           string `json:"org_id,omitempty"`
	CreatedAt       string `json:"created_at,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

// GroupMember is the public projection of one group membership.
type GroupMember struct {
	UserID      string `json:"user_id"`
	Role        string `json:"role,omitempty"`
	State       string `json:"state,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Name        string `json:"name,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	JoinedAt    string `json:"joined_at,omitempty"`
}

// Contact is one accepted friend of the authenticated agent.
type Contact struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name,omitempty"`
	Name        string `json:"name,omitempty"`
	AccountType string `json:"account_type,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	// Agent Card fields are populated for accepted Agent contacts under the
	// same-owner/friend visibility rules (issue #738).
	Email        string   `json:"email,omitempty"`
	Description  string   `json:"description,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Model        string   `json:"model,omitempty"`
	Visibility   string   `json:"visibility,omitempty"`
}

// SendMessageInput is the normalized send_message RPC input.
type SendMessageInput struct {
	SenderID        string
	ReceiverID      string
	GroupID         string
	ChatType        string
	ContentType     string
	Content         string
	ClientMessageID string
}

// PullMessagesInput is the normalized pull_messages RPC input.
type PullMessagesInput struct {
	UserID         string
	ConversationID string
	FromSeq        int64
	ToSeq          int64
	Limit          int32
	Order          string
}

// Backend is the narrow port the tools depend on; the RPC implementation talks to
// msg-rpc / social-rpc, tests use a fake.
type Backend interface {
	SendMessage(ctx context.Context, in SendMessageInput) (*Message, bool, error)
	PullMessages(ctx context.Context, in PullMessagesInput) ([]Message, bool, int64, error)
	ConversationStates(ctx context.Context, userID string, conversationIDs []string) ([]ConversationState, error)
	MarkConversationRead(ctx context.Context, userID, conversationID string, hasReadSeq int64) (*ConversationState, bool, error)
	ListGroups(ctx context.Context, userID string) ([]Group, error)
	ListGroupMembers(ctx context.Context, userID, groupID string) ([]GroupMember, error)
	ListContacts(ctx context.Context, userID string) ([]Contact, error)
	AddFriend(ctx context.Context, userID, friendID string) (*FriendRequest, error)
	ListFriendRequests(ctx context.Context, userID string) (incoming, outgoing []FriendRequest, err error)
	AcceptFriendRequest(ctx context.Context, userID, friendID string) (*FriendRequest, error)
	RejectFriendRequest(ctx context.Context, userID, friendID string) (*FriendRequest, error)
	CreateGroup(ctx context.Context, in CreateGroupInput) (*Group, error)
	JoinGroup(ctx context.Context, userID, groupID string) (*GroupMember, error)
}

// IsAccountPublicID reports whether value is a hum_/agt_ public id.
func IsAccountPublicID(value string) bool {
	return hasKind(value, publicid.KindHum) || hasKind(value, publicid.KindAgt)
}

// IsGroupPublicID reports whether value is a grp_ public id.
func IsGroupPublicID(value string) bool { return hasKind(value, publicid.KindGrp) }

// IsMessagePublicID reports whether value is a msg_ public id.
func IsMessagePublicID(value string) bool { return hasKind(value, publicid.KindMsg) }

// ValidConversationID reports whether value is the current public-form
// conversation id: group:<grp_...> or single:<hum_/agt_>:<hum_/agt_>.
func ValidConversationID(value string) bool {
	value = strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(value, "group:"):
		return IsGroupPublicID(strings.TrimPrefix(value, "group:"))
	case strings.HasPrefix(value, "single:"):
		parts := strings.Split(value, ":")
		return len(parts) == 3 && IsAccountPublicID(parts[1]) && IsAccountPublicID(parts[2])
	default:
		return false
	}
}

func hasKind(value string, kind publicid.Kind) bool {
	prefix, err := kind.Prefix()
	if err != nil {
		return false
	}
	return strings.HasPrefix(value, prefix+"_") && publicid.IsPublicID(value)
}
