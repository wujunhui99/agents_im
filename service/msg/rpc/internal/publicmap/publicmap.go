// Package publicmap fills the external public ids of a message aggregate.
//
// The message row owns only its own public_id (server_msg_id). Sender, receiver,
// group and the trigger message belong to other domains, so their public ids are
// resolved on the read/delivery path through the shared public-id directory
// (migration 031). This is a read-only projection: it never mutates the stored
// message and it is best-effort by contract — the durable write has already
// happened, and a missing mapping only affects one response's presentation.
package publicmap

import (
	"context"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"

	domainmodel "github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/model"
)

// Directory is the narrow read model the enricher needs (internal -> public
// batch mappings). *publicidpg.Directory implements it; tests can pass a fake.
type Directory interface {
	AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
	GroupPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
	MessagePublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
}

// Enricher resolves cross-domain public ids for messages.
type Enricher struct {
	dir Directory
}

// New builds an Enricher. A nil directory makes Enrich a no-op (unit tests that
// do not care about public ids can keep constructing service contexts by hand).
func New(dir Directory) *Enricher {
	return &Enricher{dir: dir}
}

// Enrich fills SenderPublicID/ReceiverPublicID/GroupPublicID/AgentPublicID/
// TriggerPublicID on every message in one batched lookup per entity kind.
// Messages whose internal reference cannot be resolved keep empty public fields;
// the converter then falls back to the internal id for legacy compatibility.
func (e *Enricher) Enrich(ctx context.Context, messages ...*domainmodel.Message) {
	if e == nil || e.dir == nil || len(messages) == 0 {
		return
	}

	accountIDs := make([]string, 0, len(messages)*3)
	groupIDs := make([]string, 0, len(messages))
	messageIDs := make([]string, 0, len(messages))
	for _, m := range messages {
		if m == nil {
			continue
		}
		accountIDs = append(accountIDs, m.SenderID, m.ReceiverID, m.Agent.AgentAccountID)
		groupIDs = append(groupIDs, m.GroupID)
		messageIDs = append(messageIDs, m.Agent.TriggerMessageID)
	}

	accounts, err := e.dir.AccountPublicIDs(ctx, accountIDs)
	if err != nil {
		logx.WithContext(ctx).Errorf("public id enrichment: account lookup failed: %v", err)
		return
	}
	groups, err := e.dir.GroupPublicIDs(ctx, groupIDs)
	if err != nil {
		logx.WithContext(ctx).Errorf("public id enrichment: group lookup failed: %v", err)
		return
	}
	triggers, err := e.dir.MessagePublicIDs(ctx, messageIDs)
	if err != nil {
		logx.WithContext(ctx).Errorf("public id enrichment: trigger message lookup failed: %v", err)
		return
	}

	for _, m := range messages {
		if m == nil {
			continue
		}
		m.SenderPublicID = lookup(accounts, m.SenderID)
		m.ReceiverPublicID = lookup(accounts, m.ReceiverID)
		m.AgentPublicID = lookup(accounts, m.Agent.AgentAccountID)
		m.GroupPublicID = lookup(groups, m.GroupID)
		m.TriggerPublicID = lookup(triggers, m.Agent.TriggerMessageID)
		m.ConversationPublicID = conversationPublicID(m.ConversationID.String(), accounts, groups)
	}
}

// PublicConversationID projects a stored group:/single: conversation id onto
// its public components. It is a single best-effort lookup; unknown parts keep
// the internal value (legacy compatibility).
func (e *Enricher) PublicConversationID(ctx context.Context, internal string) string {
	if e == nil || e.dir == nil || strings.TrimSpace(internal) == "" {
		return internal
	}
	accounts, groups := e.refsForConversation(ctx, []string{internal})
	if ctx.Err() != nil {
		return internal
	}
	return conversationPublicID(internal, accounts, groups)
}

// EnrichStates fills public conversation ids and enriches each last message.
func (e *Enricher) EnrichStates(ctx context.Context, states []domainmodel.ConversationState) {
	if e == nil || e.dir == nil || len(states) == 0 {
		return
	}
	refs := make([]string, 0, len(states))
	lastMessages := make([]*domainmodel.Message, 0, len(states))
	for i := range states {
		refs = append(refs, states[i].ConversationID.String())
		if states[i].LastMessage != nil {
			lastMessages = append(lastMessages, states[i].LastMessage)
		}
	}
	e.Enrich(ctx, lastMessages...)
	accounts, groups := e.refsForConversation(ctx, refs)
	for i := range states {
		states[i].PublicConversationID = conversationPublicID(states[i].ConversationID.String(), accounts, groups)
		if states[i].LastMessage != nil && states[i].LastMessage.ConversationPublicID == "" {
			states[i].LastMessage.ConversationPublicID = states[i].PublicConversationID
		}
	}
}

// refsForConversation batch-resolves the group/account components of a set of
// conversation ids. Errors are logged by the caller's enrichment path; this
// helper returns partial maps so a failure never blocks a read.
func (e *Enricher) refsForConversation(ctx context.Context, conversationIDs []string) (map[string]string, map[string]string) {
	accountIDs := make([]string, 0, len(conversationIDs)*2)
	groupIDs := make([]string, 0, len(conversationIDs))
	for _, id := range conversationIDs {
		switch {
		case strings.HasPrefix(id, "group:"):
			groupIDs = append(groupIDs, strings.TrimPrefix(id, "group:"))
		case strings.HasPrefix(id, "single:"):
			parts := strings.Split(id, ":")
			if len(parts) == 3 {
				accountIDs = append(accountIDs, parts[1], parts[2])
			}
		}
	}
	accounts, err := e.dir.AccountPublicIDs(ctx, accountIDs)
	if err != nil {
		logx.WithContext(ctx).Errorf("public id enrichment: conversation account lookup failed: %v", err)
		accounts = nil
	}
	groups, err := e.dir.GroupPublicIDs(ctx, groupIDs)
	if err != nil {
		logx.WithContext(ctx).Errorf("public id enrichment: conversation group lookup failed: %v", err)
		groups = nil
	}
	return accounts, groups
}

// conversationPublicID rewrites the components of a conversation id. Unknown
// components keep their internal value so a legacy row still yields a usable id.
func conversationPublicID(internal string, accounts, groups map[string]string) string {
	switch {
	case strings.HasPrefix(internal, "group:"):
		groupID := strings.TrimPrefix(internal, "group:")
		return "group:" + lookupOrDefault(groups, groupID)
	case strings.HasPrefix(internal, "single:"):
		parts := strings.Split(internal, ":")
		if len(parts) != 3 {
			return internal
		}
		left := lookupOrDefault(accounts, parts[1])
		right := lookupOrDefault(accounts, parts[2])
		if left > right {
			left, right = right, left
		}
		return "single:" + left + ":" + right
	default:
		return internal
	}
}

func lookupOrDefault(mapping map[string]string, key string) string {
	if value := lookup(mapping, key); value != "" {
		return value
	}
	return key
}

func lookup(mapping map[string]string, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	return mapping[key]
}
