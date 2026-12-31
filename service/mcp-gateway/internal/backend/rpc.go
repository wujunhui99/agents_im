package backend

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

// RPCBackend maps the MCP tools onto the existing msg / social / identity RPCs.
type RPCBackend struct {
	msg         msgclient.Msg
	groups      groupsclient.Groups
	friends     friendsclient.Friends
	users       userclient.User
	media       mediaclient.Media
	agentOwners agentownersv1.AgentOwnersClient
	agentSocial agentsocialv1.AgentSocialClient
}

// NewRPCBackend wires the existing generated clients.
func NewRPCBackend(msg msgclient.Msg, groups groupsclient.Groups, friends friendsclient.Friends, users userclient.User) *RPCBackend {
	return &RPCBackend{msg: msg, groups: groups, friends: friends, users: users}
}

// WithMedia attaches the media (resource) RPC client used by the media upload
// and download tools. It returns the receiver so main can chain it onto
// NewRPCBackend without changing the existing constructor contract.
func (b *RPCBackend) WithMedia(media mediaclient.Media) *RPCBackend {
	b.media = media
	return b
}

// SendMessage calls msg.v1.Msg.SendMessage with sender_id forced to the token
// subject and message_origin=ai. client_msg_id provides idempotency.
func (b *RPCBackend) SendMessage(ctx context.Context, in SendMessageInput) (*Message, bool, error) {
	resp, err := b.msg.SendMessage(ctx, &msgpb.SendMessageRequest{
		SenderId:       in.SenderID,
		ReceiverId:     in.ReceiverID,
		GroupId:        in.GroupID,
		ChatType:       in.ChatType,
		ClientMsgId:    in.ClientMessageID,
		ContentType:    in.ContentType,
		Content:        in.Content,
		MessageOrigin:  "ai",
		AgentAccountId: in.SenderID,
	})
	if err != nil {
		return nil, false, rpcerror.FromStatus(err)
	}
	message, ok := messageFromPB(resp.GetMessage())
	if !ok {
		return nil, false, apperror.Internal("message public projection is unavailable")
	}
	return message, resp.GetDeduplicated(), nil
}

// PullMessages calls msg.v1.Msg.PullMessages for one public-form conversation.
func (b *RPCBackend) PullMessages(ctx context.Context, in PullMessagesInput) ([]Message, bool, int64, error) {
	resp, err := b.msg.PullMessages(ctx, &msgpb.PullMessagesRequest{
		UserId:         in.UserID,
		ConversationId: in.ConversationID,
		FromSeq:        in.FromSeq,
		ToSeq:          in.ToSeq,
		Limit:          in.Limit,
		Order:          in.Order,
	})
	if err != nil {
		return nil, false, 0, rpcerror.FromStatus(err)
	}
	messages := make([]Message, 0, len(resp.GetMessages()))
	for _, item := range resp.GetMessages() {
		if message, ok := messageFromPB(item); ok {
			messages = append(messages, *message)
		}
	}
	return messages, resp.GetIsEnd(), resp.GetNextSeq(), nil
}

// ConversationStates lists seq state. An empty conversationIDs means "all of the
// agent's conversations", which is how list_conversations is implemented.
func (b *RPCBackend) ConversationStates(ctx context.Context, userID string, conversationIDs []string) ([]ConversationState, error) {
	resp, err := b.msg.GetConversationsSeqState(ctx, &msgpb.GetConversationsSeqStateRequest{
		UserId:          userID,
		ConversationIds: conversationIDs,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	states := make([]ConversationState, 0, len(resp.GetStates()))
	for _, item := range resp.GetStates() {
		state, ok := stateFromPB(item)
		if !ok {
			continue
		}
		states = append(states, *state)
	}
	return states, nil
}

// MarkConversationRead calls msg.v1.Msg.MarkConversationAsRead.
func (b *RPCBackend) MarkConversationRead(ctx context.Context, userID, conversationID string, hasReadSeq int64) (*ConversationState, bool, error) {
	resp, err := b.msg.MarkConversationAsRead(ctx, &msgpb.MarkConversationAsReadRequest{
		UserId:         userID,
		ConversationId: conversationID,
		HasReadSeq:     hasReadSeq,
	})
	if err != nil {
		return nil, false, rpcerror.FromStatus(err)
	}
	if !ValidConversationID(resp.GetConversationId()) {
		return nil, false, apperror.Internal("conversation public projection is unavailable")
	}
	return &ConversationState{
		ConversationID: resp.GetConversationId(),
		MaxSeq:         resp.GetMaxSeq(),
		HasReadSeq:     resp.GetHasReadSeq(),
		UnreadCount:    resp.GetUnreadCount(),
	}, resp.GetUpdated(), nil
}

// ListGroups calls groups.v1.Groups.ListGroups for the authenticated agent.
func (b *RPCBackend) ListGroups(ctx context.Context, userID string) ([]Group, error) {
	resp, err := b.groups.ListGroups(ctx, &groupsclient.ListGroupsRequest{UserId: userID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	groups := make([]Group, 0, len(resp.GetGroups()))
	for _, item := range resp.GetGroups() {
		groupID := item.GetPublicGroupId()
		if !IsGroupPublicID(groupID) {
			continue
		}
		groups = append(groups, Group{
			GroupID:         groupID,
			Name:            item.GetName(),
			Description:     item.GetDescription(),
			Announcement:    item.GetAnnouncement(),
			AvatarURL:       item.GetAvatarUrl(),
			CurrentUserRole: item.GetCurrentUserRole(),
			CreatedAt:       item.GetCreatedAt(),
			UpdatedAt:       item.GetUpdatedAt(),
		})
	}
	return groups, nil
}

// ListGroupMembers calls groups.v1.Groups.ListMembers; requester is the agent so
// group membership is enforced by the domain.
func (b *RPCBackend) ListGroupMembers(ctx context.Context, userID, groupID string) ([]GroupMember, error) {
	resp, err := b.groups.ListMembers(ctx, &groupsclient.ListMembersRequest{
		GroupId:         groupID,
		RequesterUserId: userID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	members := make([]GroupMember, 0, len(resp.GetMembers()))
	for _, item := range resp.GetMembers() {
		memberID := item.GetPublicUserId()
		if !IsAccountPublicID(memberID) {
			continue
		}
		members = append(members, GroupMember{
			UserID:      memberID,
			Role:        item.GetRole(),
			State:       item.GetState(),
			DisplayName: item.GetDisplayName(),
			Name:        item.GetName(),
			AvatarURL:   item.GetAvatarUrl(),
			JoinedAt:    item.GetJoinedAt(),
		})
	}
	return members, nil
}

// ListContacts calls friends.v1.Friends.ListFriends and enriches display fields
// through identity user.v1.User.GetUsersByIDs (public id lookup).
func (b *RPCBackend) ListContacts(ctx context.Context, userID string) ([]Contact, error) {
	resp, err := b.friends.ListFriends(ctx, &friendsclient.ListFriendsRequest{UserId: userID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	ids := make([]string, 0, len(resp.GetFriends()))
	for _, item := range resp.GetFriends() {
		if id := item.GetPublicFriendId(); IsAccountPublicID(id) {
			ids = append(ids, id)
		}
	}
	profiles := map[string]*userpb.UserEntity{}
	if len(ids) > 0 {
		users, err := b.users.GetUsersByIDs(ctx, &userclient.GetUsersByIDsRequest{UserIds: ids})
		if err != nil {
			return nil, rpcerror.FromStatus(err)
		}
		for _, entity := range users.GetUsers() {
			if IsAccountPublicID(entity.GetPublicUserId()) {
				profiles[entity.GetPublicUserId()] = entity
			}
		}
	}
	contacts := make([]Contact, 0, len(ids))
	agentIDs := make([]string, 0)
	for _, item := range resp.GetFriends() {
		friendID := item.GetPublicFriendId()
		if IsAccountPublicID(friendID) && strings.HasPrefix(friendID, "agt_") {
			agentIDs = append(agentIDs, friendID)
		}
	}
	agentCards := map[string]*AgentCard{}
	if len(agentIDs) > 0 && b.agentOwners != nil {
		cardsResp, err := b.agentOwners.GetAgentCards(ctx, &agentownersv1.GetAgentCardsRequest{AgentIds: agentIDs})
		if err != nil {
			return nil, rpcerror.FromStatus(err)
		}
		for _, item := range cardsResp.GetAgents() {
			if card, ok := agentCardFromPB(item); ok {
				agentCards[card.AgentID] = card
			}
		}
	}
	for _, item := range resp.GetFriends() {
		friendID := item.GetPublicFriendId()
		if !IsAccountPublicID(friendID) {
			continue
		}
		contact := Contact{UserID: friendID}
		if profile := profiles[friendID]; profile != nil {
			contact.DisplayName = profile.GetDisplayName()
			contact.Name = profile.GetName()
			contact.AccountType = profile.GetAccountType()
			contact.AvatarURL = profile.GetAvatarUrl()
		}
		if card := agentCards[friendID]; card != nil {
			contact.Email = card.Email
			contact.Description = card.Description
			contact.Capabilities = card.Capabilities
			contact.Model = card.Model
			contact.Visibility = card.Visibility
			if card.AvatarURL != "" {
				contact.AvatarURL = card.AvatarURL
			}
		}
		contacts = append(contacts, contact)
	}
	return contacts, nil
}

// accountPublicOrEmpty keeps value only when it is a hum_/agt_ public id.
func accountPublicOrEmpty(value string) string {
	if IsAccountPublicID(strings.TrimSpace(value)) {
		return strings.TrimSpace(value)
	}
	return ""
}

// groupPublicOrEmpty keeps value only when it is a grp_ public id.
func groupPublicOrEmpty(value string) string {
	if IsGroupPublicID(strings.TrimSpace(value)) {
		return strings.TrimSpace(value)
	}
	return ""
}

// messageFromPB projects a proto message onto public ids. Messages whose public
// projection is unavailable (legacy rows without public ids) are dropped.
func messageFromPB(item *msgpb.Message) (*Message, bool) {
	if item == nil {
		return nil, false
	}
	serverID := item.GetPublicServerMsgId()
	senderID := item.GetPublicSenderId()
	conversationID := item.GetConversationId()
	if !IsMessagePublicID(serverID) || !IsAccountPublicID(senderID) || !ValidConversationID(conversationID) {
		return nil, false
	}
	return &Message{
		ServerMessageID:   serverID,
		ClientMessageID:   item.GetClientMsgId(),
		ConversationID:    conversationID,
		Seq:               item.GetSeq(),
		SenderID:          senderID,
		ReceiverID:        accountPublicOrEmpty(item.GetPublicReceiverId()),
		GroupID:           groupPublicOrEmpty(item.GetPublicGroupId()),
		ChatType:          item.GetChatType(),
		ContentType:       item.GetContentType(),
		Content:           item.GetContent(),
		MessageOrigin:     item.GetMessageOrigin(),
		MediaURL:          item.GetMediaUrl(),
		MediaURLExpiresAt: item.GetMediaUrlExpiresAt(),
		SendTime:          item.GetSendTime(),
		CreatedAt:         item.GetCreatedAt(),
	}, true
}

func stateFromPB(item *msgpb.ConversationSeqState) (*ConversationState, bool) {
	if item == nil || !ValidConversationID(item.GetConversationId()) {
		return nil, false
	}
	state := &ConversationState{
		ConversationID: item.GetConversationId(),
		MaxSeq:         item.GetMaxSeq(),
		HasReadSeq:     item.GetHasReadSeq(),
		UnreadCount:    item.GetUnreadCount(),
		MaxSeqTime:     item.GetMaxSeqTime(),
	}
	if last, ok := messageFromPB(item.GetLastMessage()); ok {
		state.LastMessage = last
	}
	return state, true
}
