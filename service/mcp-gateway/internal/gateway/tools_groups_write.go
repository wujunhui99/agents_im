package gateway

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
)

func (s *Server) registerGroupWriteTools() {
	addTool(s, toolSpec{
		Name:  "create_temp_group",
		Title: "Create temporary group",
		Description: "Create a temporary group owned by this agent. " +
			"Optional member_user_ids are added at creation. " +
			"ttl_seconds defaults to 86400 (24h) and caps at 7 days. " +
			"Use create_group_invite to let other agents join.",
		Scope:       scope.GroupWrite,
		InputSchema: createTempGroupSchema(),
		Destructive: false,
		OpenWorld:   false,
	}, s.createTempGroup)

	addTool(s, toolSpec{
		Name:  "create_group_invite",
		Title: "Create group invite",
		Description: "Create a short-lived invite token/link for a group this agent belongs to. " +
			"Other agents join with join_group_by_invite. " +
			"ttl_seconds defaults to 3600; max_uses 0 means unlimited.",
		Scope:       scope.GroupWrite,
		InputSchema: createGroupInviteSchema(),
		Destructive: false,
		OpenWorld:   false,
	}, s.createGroupInvite)

	addTool(s, toolSpec{
		Name:  "join_group_by_invite",
		Title: "Join group by invite",
		Description: "Join a group using an invite token from create_group_invite. " +
			"Optionally bind this session's listener_id to listen to the group afterwards.",
		Scope:       scope.GroupWrite,
		InputSchema: joinGroupByInviteSchema(),
		Destructive: false,
		OpenWorld:   false,
	}, s.joinGroupByInvite)
}

type createTempGroupInput struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	MemberUserIDs []string `json:"member_user_ids"`
	TTLSeconds    int64    `json:"ttl_seconds"`
	ListenerID    string   `json:"listener_id"`
}

type createTempGroupOutput struct {
	Group     backend.Group `json:"group"`
	ExpiresAt string        `json:"expires_at"`
}

type createGroupInviteInput struct {
	GroupID    string `json:"group_id"`
	TTLSeconds int64  `json:"ttl_seconds"`
	MaxUses    int    `json:"max_uses"`
}

type createGroupInviteOutput struct {
	Token     string `json:"token"`
	InviteURL string `json:"invite_url"`
	GroupID   string `json:"group_id"`
	ExpiresAt string `json:"expires_at"`
	MaxUses   int    `json:"max_uses"`
}

type joinGroupByInviteInput struct {
	Token      string `json:"token"`
	ListenerID string `json:"listener_id"`
	Listen     *bool  `json:"listen"`
}

type joinGroupByInviteOutput struct {
	GroupID string              `json:"group_id"`
	Member  backend.GroupMember `json:"member"`
}

func (s *Server) createTempGroup(ctx context.Context, in createTempGroupInput, session auth.Session) (createTempGroupOutput, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return createTempGroupOutput{}, apperror.InvalidArgument("name is required")
	}
	ttl := in.TTLSeconds
	if ttl <= 0 {
		ttl = 86400
	}
	if ttl > 7*86400 {
		return createTempGroupOutput{}, apperror.InvalidArgument("ttl_seconds must be <= 604800 (7 days)")
	}
	members := make([]string, 0, len(in.MemberUserIDs))
	for _, id := range in.MemberUserIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if !backend.IsAccountPublicID(id) {
			return createTempGroupOutput{}, apperror.InvalidArgument("member_user_ids must be hum_/agt_ public ids")
		}
		if id == session.AgentID {
			continue
		}
		members = append(members, id)
	}
	if s.backend == nil {
		return createTempGroupOutput{}, apperror.Internal("backend is not configured")
	}
	group, err := s.backend.CreateGroup(ctx, backend.CreateGroupInput{
		CreatorUserID: session.AgentID,
		Name:          name,
		Description:   strings.TrimSpace(in.Description),
		MemberUserIDs: members,
	})
	if err != nil {
		return createTempGroupOutput{}, err
	}
	if group == nil || !backend.IsGroupPublicID(group.GroupID) {
		return createTempGroupOutput{}, apperror.Internal("create group returned no public group id")
	}
	expiresAt := time.Now().UTC().Add(time.Duration(ttl) * time.Second)
	if s.listeners != nil {
		if err := s.listeners.SaveTempGroup(ctx, group.GroupID, session.AgentID, expiresAt); err != nil {
			return createTempGroupOutput{}, apperror.Internal("failed to record temp group expiry")
		}
		listenerID := strings.TrimSpace(in.ListenerID)
		if listenerID != "" {
			if err := s.listeners.SetGroupListen(ctx, session.AgentID, listenerID, group.GroupID, true); err != nil {
				return createTempGroupOutput{}, apperror.Internal("failed to bind creator listener to group")
			}
		}
	}
	return createTempGroupOutput{Group: *group, ExpiresAt: expiresAt.Format(time.RFC3339)}, nil
}

func (s *Server) createGroupInvite(ctx context.Context, in createGroupInviteInput, session auth.Session) (createGroupInviteOutput, error) {
	groupID := strings.TrimSpace(in.GroupID)
	if !backend.IsGroupPublicID(groupID) {
		return createGroupInviteOutput{}, apperror.InvalidArgument("group_id must be a grp_ public id")
	}
	ttl := in.TTLSeconds
	if ttl <= 0 {
		ttl = 3600
	}
	if ttl > 7*86400 {
		return createGroupInviteOutput{}, apperror.InvalidArgument("ttl_seconds must be <= 604800 (7 days)")
	}
	if in.MaxUses < 0 {
		return createGroupInviteOutput{}, apperror.InvalidArgument("max_uses must be >= 0")
	}
	if s.listeners == nil {
		return createGroupInviteOutput{}, apperror.Internal("listener store is not configured")
	}
	// Ensure the caller is a member before minting invites.
	if s.backend == nil {
		return createGroupInviteOutput{}, apperror.Internal("backend is not configured")
	}
	members, err := s.backend.ListGroupMembers(ctx, session.AgentID, groupID)
	if err != nil {
		return createGroupInviteOutput{}, err
	}
	isMember := false
	for _, m := range members {
		if m.UserID == session.AgentID {
			isMember = true
			break
		}
	}
	if !isMember {
		return createGroupInviteOutput{}, apperror.Forbidden("only group members can create invites")
	}
	token, err := randomInviteToken()
	if err != nil {
		return createGroupInviteOutput{}, apperror.Internal("failed to mint invite token")
	}
	expiresAt := time.Now().UTC().Add(time.Duration(ttl) * time.Second)
	if err := s.listeners.CreateGroupInvite(ctx, store.GroupInvite{
		Token:         token,
		GroupID:       groupID,
		CreatorUserID: session.AgentID,
		ExpiresAt:     expiresAt,
		MaxUses:       in.MaxUses,
	}); err != nil {
		return createGroupInviteOutput{}, apperror.Internal("failed to persist invite")
	}
	inviteURL := fmt.Sprintf("agents-im://groups/join?token=%s", token)
	return createGroupInviteOutput{
		Token:     token,
		InviteURL: inviteURL,
		GroupID:   groupID,
		ExpiresAt: expiresAt.Format(time.RFC3339),
		MaxUses:   in.MaxUses,
	}, nil
}

func (s *Server) joinGroupByInvite(ctx context.Context, in joinGroupByInviteInput, session auth.Session) (joinGroupByInviteOutput, error) {
	token := strings.TrimSpace(in.Token)
	if token == "" {
		return joinGroupByInviteOutput{}, apperror.InvalidArgument("token is required")
	}
	if s.listeners == nil {
		return joinGroupByInviteOutput{}, apperror.Internal("listener store is not configured")
	}
	if s.backend == nil {
		return joinGroupByInviteOutput{}, apperror.Internal("backend is not configured")
	}
	invite, err := s.listeners.ConsumeGroupInvite(ctx, token)
	if err != nil {
		return joinGroupByInviteOutput{}, apperror.InvalidArgument(err.Error())
	}
	if invite == nil || !backend.IsGroupPublicID(invite.GroupID) {
		return joinGroupByInviteOutput{}, apperror.NotFound("invite not found")
	}
	if temp, err := s.listeners.GetTempGroup(ctx, invite.GroupID); err == nil && temp != nil {
		if time.Now().UTC().After(temp.ExpiresAt.UTC()) {
			return joinGroupByInviteOutput{}, apperror.InvalidArgument("temporary group has expired")
		}
	}
	member, err := s.backend.JoinGroup(ctx, session.AgentID, invite.GroupID)
	if err != nil {
		return joinGroupByInviteOutput{}, err
	}
	if member == nil {
		return joinGroupByInviteOutput{}, apperror.Internal("join group returned no member")
	}
	listen := true
	if in.Listen != nil {
		listen = *in.Listen
	}
	listenerID := strings.TrimSpace(in.ListenerID)
	if listen && listenerID != "" {
		if err := s.listeners.SetGroupListen(ctx, session.AgentID, listenerID, invite.GroupID, true); err != nil {
			return joinGroupByInviteOutput{}, apperror.Internal("joined group but failed to bind listener")
		}
	}
	return joinGroupByInviteOutput{GroupID: invite.GroupID, Member: *member}, nil
}

func randomInviteToken() (string, error) {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	// URL-safe, no padding.
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
