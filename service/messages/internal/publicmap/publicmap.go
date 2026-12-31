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

	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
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

	// Trim empty refs and de-duplicate before any lookup: one page can repeat the
	// same sender/receiver dozens of times, and a single-chat page has no group or
	// trigger refs at all. Empty buckets skip the directory call entirely.
	var accounts map[string]string
	if accountIDs = normalizeIDs(accountIDs); len(accountIDs) > 0 {
		var err error
		if accounts, err = e.dir.AccountPublicIDs(ctx, accountIDs); err != nil {
			logx.WithContext(ctx).Errorf("public id enrichment: account lookup failed: %v", err)
			return
		}
	}
	var groups map[string]string
	if groupIDs = normalizeIDs(groupIDs); len(groupIDs) > 0 {
		var err error
		if groups, err = e.dir.GroupPublicIDs(ctx, groupIDs); err != nil {
			logx.WithContext(ctx).Errorf("public id enrichment: group lookup failed: %v", err)
			return
		}
	}
	var triggers map[string]string
	if messageIDs = normalizeIDs(messageIDs); len(messageIDs) > 0 {
		var err error
		if triggers, err = e.dir.MessagePublicIDs(ctx, messageIDs); err != nil {
			logx.WithContext(ctx).Errorf("public id enrichment: trigger message lookup failed: %v", err)
			return
		}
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
	// Same trim/de-dupe/skip-empty contract as Enrich: a page of conversations
	// often shares peers, and a group-only page has no account refs.
	var accounts map[string]string
	if accountIDs = normalizeIDs(accountIDs); len(accountIDs) > 0 {
		var err error
		if accounts, err = e.dir.AccountPublicIDs(ctx, accountIDs); err != nil {
			logx.WithContext(ctx).Errorf("public id enrichment: conversation account lookup failed: %v", err)
			accounts = nil
		}
	}
	var groups map[string]string
	if groupIDs = normalizeIDs(groupIDs); len(groupIDs) > 0 {
		var err error
		if groups, err = e.dir.GroupPublicIDs(ctx, groupIDs); err != nil {
			logx.WithContext(ctx).Errorf("public id enrichment: conversation group lookup failed: %v", err)
			groups = nil
		}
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

// normalizeIDs trims, drops empty values and de-duplicates ids while preserving
// first-seen order. It mirrors the directory's own normalisation so an Enricher
// without a cache also queries each id at most once.
//
// Small batches (the overwhelmingly common case: one sender + one receiver) use a
// linear scan instead of a map: this runs three times per enrichment on the hot
// path, and avoiding two map allocations per call matters under load.
func normalizeIDs(values []string) []string {
	const linearScanMax = 8
	out := make([]string, 0, len(values))
	if len(values) <= linearScanMax {
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value == "" || containsID(out, value) {
				continue
			}
			out = append(out, value)
		}
		return out
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func containsID(ids []string, id string) bool {
	for _, existing := range ids {
		if existing == id {
			return true
		}
	}
	return false
}

func lookup(mapping map[string]string, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	return mapping[key]
}
