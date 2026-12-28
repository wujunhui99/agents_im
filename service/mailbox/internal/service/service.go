// Package service contains mailbox use cases: prefix/Agent validation, mailbox
// claiming, inbound delivery routing, inbox listing and read-message access.
// It depends only on the Store interface; PostgreSQL and HTTP live in adapters.
package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/mailmessage"
)

const (
	defaultInboxLimit = 20
	maxInboxLimit     = 50
	defaultDomain     = "agtim.xyz"
)

// Store is the persistence port used by the use-case layer. Every message
// query is scoped by mailbox_id; callers resolve the mailbox from the
// authenticated Agent first.
type Store interface {
	Ping(ctx context.Context) error
	GetMailboxByAgent(ctx context.Context, agentID string) (Mailbox, bool, error)
	InsertMailbox(ctx context.Context, mailbox Mailbox) (Mailbox, bool, error)
	MailboxesByAddresses(ctx context.Context, addresses []string) (map[string]Mailbox, error)
	InsertInboundMessages(ctx context.Context, mailboxIDs []uuid.UUID, message InboundMessage) error
	ListMessages(ctx context.Context, mailboxID uuid.UUID, beforeSeq int64, limit int, unreadOnly bool) ([]InboxMessage, bool, error)
	MarkReadAndGet(ctx context.Context, mailboxID, messageID uuid.UUID) (Message, bool, error)
}

// Options configures the domain service.
type Options struct {
	Domain string
}

// Service implements the mailbox use cases.
type Service struct {
	store  Store
	domain string
}

// New constructs the service. Domain is normalized to lowercase and any
// trailing root dot is removed.
func New(store Store, opts Options) *Service {
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(opts.Domain)), ".")
	if domain == "" {
		domain = defaultDomain
	}
	return &Service{store: store, domain: domain}
}

// Domain returns the configured mailbox domain.
func (s *Service) Domain() string {
	return s.domain
}

// Claim validates a prefix and claims the single mailbox allowed for agentID.
// Re-claiming the same prefix is idempotent. A different prefix or an address
// owned by another Agent is ALREADY_EXISTS.
func (s *Service) Claim(ctx context.Context, agentID, rawPrefix string) (Mailbox, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return Mailbox{}, invalidArgument("agent_id", "invalid agent id")
	}
	prefix, err := NormalizePrefix(rawPrefix)
	if err != nil {
		return Mailbox{}, err
	}

	existing, found, err := s.store.GetMailboxByAgent(ctx, agentID)
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: load mailbox by agent: %w", err)
	}
	if found {
		if existing.Prefix == prefix {
			return existing, nil
		}
		return Mailbox{}, alreadyExists(
			"prefix",
			"agent already has a mailbox with a different prefix; each agent may claim only one mailbox",
		)
	}

	candidate := Mailbox{
		AgentID: agentID,
		Address: prefix + "@" + s.domain,
		Prefix:  prefix,
		Domain:  s.domain,
	}
	created, inserted, err := s.store.InsertMailbox(ctx, candidate)
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: insert mailbox: %w", err)
	}
	if inserted {
		return created, nil
	}

	// The insert lost a race on one of the two unique constraints. Re-read the
	// Agent's mailbox: the conflict might be an idempotent re-claim, a second
	// prefix for the same Agent, or an address owned by another Agent.
	existing, found, err = s.store.GetMailboxByAgent(ctx, agentID)
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: reload mailbox by agent: %w", err)
	}
	if found {
		if existing.Prefix == prefix {
			return existing, nil
		}
		return Mailbox{}, alreadyExists(
			"prefix",
			"agent already has a mailbox with a different prefix; each agent may claim only one mailbox",
		)
	}
	return Mailbox{}, alreadyExists("prefix", "mailbox address is already claimed; choose a different prefix")
}

// GetMailbox returns the calling Agent's claimed mailbox.
func (s *Service) GetMailbox(ctx context.Context, agentID string) (Mailbox, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return Mailbox{}, invalidArgument("agent_id", "invalid agent id")
	}
	mailbox, found, err := s.store.GetMailboxByAgent(ctx, agentID)
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: load mailbox by agent: %w", err)
	}
	if !found {
		return Mailbox{}, notFound("mailbox not claimed")
	}
	return mailbox, nil
}

// ListInbox validates list options and returns the newest-first page for the
// calling Agent's mailbox. next_cursor is set only when an older page may exist.
func (s *Service) ListInbox(ctx context.Context, agentID string, query InboxQuery) (InboxPage, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return InboxPage{}, invalidArgument("agent_id", "invalid agent id")
	}

	limit := defaultInboxLimit
	if query.Limit != "" {
		n, err := strconv.Atoi(query.Limit)
		if err != nil || n < 1 || n > maxInboxLimit {
			return InboxPage{}, invalidArgument("limit", "limit must be an integer between 1 and 50")
		}
		limit = n
	}

	unreadOnly := false
	if query.UnreadOnly != "" {
		switch strings.ToLower(query.UnreadOnly) {
		case "true":
			unreadOnly = true
		case "false":
			unreadOnly = false
		default:
			return InboxPage{}, invalidArgument("unread_only", "unread_only must be true or false")
		}
	}

	var beforeSeq int64
	if query.Cursor != "" {
		seq, err := decodeCursor(query.Cursor)
		if err != nil {
			return InboxPage{}, invalidArgument("cursor", "invalid cursor")
		}
		beforeSeq = seq
	}

	mailbox, found, err := s.store.GetMailboxByAgent(ctx, agentID)
	if err != nil {
		return InboxPage{}, fmt.Errorf("mailbox: load mailbox by agent: %w", err)
	}
	if !found {
		return InboxPage{}, notFound("mailbox not claimed")
	}

	messages, hasMore, err := s.store.ListMessages(ctx, mailbox.ID, beforeSeq, limit, unreadOnly)
	if err != nil {
		return InboxPage{}, fmt.Errorf("mailbox: list messages: %w", err)
	}
	if messages == nil {
		messages = []InboxMessage{}
	}
	page := InboxPage{Messages: messages, NextCursor: ""}
	if hasMore && len(messages) > 0 {
		page.NextCursor = encodeCursor(messages[len(messages)-1].Seq)
	}
	return page, nil
}

// GetMessage reads one message belonging to the calling Agent's mailbox and
// marks it read atomically. Unknown, malformed and foreign IDs all return the
// same NOT_FOUND error so message IDs cannot be probed across mailboxes.
func (s *Service) GetMessage(ctx context.Context, agentID, rawID string) (Message, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return Message{}, invalidArgument("agent_id", "invalid agent id")
	}
	messageID, ok := ParseMessageID(rawID)
	if !ok {
		return Message{}, notFound("message not found")
	}
	mailbox, found, err := s.store.GetMailboxByAgent(ctx, agentID)
	if err != nil {
		return Message{}, fmt.Errorf("mailbox: load mailbox by agent: %w", err)
	}
	if !found {
		return Message{}, notFound("message not found")
	}
	message, found, err := s.store.MarkReadAndGet(ctx, mailbox.ID, messageID)
	if err != nil {
		return Message{}, fmt.Errorf("mailbox: read message: %w", err)
	}
	if !found {
		return Message{}, notFound("message not found")
	}
	message.To = nonNilStrings(message.To)
	message.Cc = nonNilStrings(message.Cc)
	if message.Attachments == nil {
		message.Attachments = []Attachment{}
	}
	return message, nil
}

// Inbound parses raw RFC 822 bytes and delivers them to every claimed mailbox
// in the configured domain named by To/Cc. Unknown and external addresses are
// counted as ignored and are never echoed back to the caller.
func (s *Service) Inbound(ctx context.Context, raw []byte) (InboundResult, error) {
	parsed, err := mailmessage.Parse(raw)
	if err != nil {
		return InboundResult{}, invalidArgument("", "unable to parse message headers")
	}

	seen := make(map[string]struct{}, len(parsed.To)+len(parsed.Cc))
	var inDomain []string
	ignored := 0
	for _, list := range [][]string{parsed.To, parsed.Cc} {
		for _, address := range list {
			local, domain, ok := splitAddress(address)
			if !ok {
				ignored++
				continue
			}
			normalized := strings.ToLower(local) + "@" + strings.ToLower(domain)
			if _, duplicate := seen[normalized]; duplicate {
				continue
			}
			seen[normalized] = struct{}{}
			if strings.ToLower(domain) != s.domain {
				ignored++
				continue
			}
			inDomain = append(inDomain, normalized)
		}
	}

	result := InboundResult{Ignored: ignored}
	if len(inDomain) == 0 {
		return result, nil
	}
	found, err := s.store.MailboxesByAddresses(ctx, inDomain)
	if err != nil {
		return InboundResult{}, fmt.Errorf("mailbox: resolve recipient mailboxes: %w", err)
	}
	mailboxIDs := make([]uuid.UUID, 0, len(inDomain))
	delivered := make(map[uuid.UUID]struct{}, len(inDomain))
	for _, address := range inDomain {
		mailbox, ok := found[address]
		if !ok {
			result.Ignored++
			continue
		}
		if _, duplicate := delivered[mailbox.ID]; duplicate {
			continue
		}
		delivered[mailbox.ID] = struct{}{}
		mailboxIDs = append(mailboxIDs, mailbox.ID)
	}
	if len(mailboxIDs) == 0 {
		return result, nil
	}

	attachments := make([]Attachment, 0, len(parsed.Attachments))
	for _, attachment := range parsed.Attachments {
		attachments = append(attachments, Attachment{
			Filename:    attachment.Filename,
			ContentType: attachment.ContentType,
			Size:        attachment.Size,
		})
	}
	headers := parsed.Headers
	if headers == nil {
		headers = map[string][]string{}
	}
	message := InboundMessage{
		MessageIDHeader: parsed.MessageID,
		FromAddress:     parsed.FromAddress,
		FromName:        parsed.FromName,
		To:              nonNilStrings(parsed.To),
		Cc:              nonNilStrings(parsed.Cc),
		Subject:         parsed.Subject,
		TextBody:        parsed.TextBody,
		HTMLBody:        parsed.HTMLBody,
		Snippet:         parsed.Snippet,
		Headers:         headers,
		Attachments:     attachments,
		Raw:             raw,
	}
	if err := s.store.InsertInboundMessages(ctx, mailboxIDs, message); err != nil {
		return InboundResult{}, fmt.Errorf("mailbox: insert inbound messages: %w", err)
	}
	result.Delivered = len(mailboxIDs)
	return result, nil
}

func splitAddress(address string) (local, domain string, ok bool) {
	at := strings.LastIndexByte(address, '@')
	if at <= 0 || at == len(address)-1 {
		return "", "", false
	}
	return address[:at], address[at+1:], true
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
