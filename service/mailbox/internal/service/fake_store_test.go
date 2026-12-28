package service

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
)

type fakeStoredMessage struct {
	message        Message
	seq            int64
	hasAttachments bool
}

type fakeDelivery struct {
	mailboxIDs []uuid.UUID
	message    InboundMessage
}

type fakeListCall struct {
	mailboxID  uuid.UUID
	beforeSeq  int64
	limit      int
	unreadOnly bool
}

type fakeStore struct {
	now        time.Time
	mailboxes  map[string]Mailbox
	byID       map[uuid.UUID]Mailbox
	byAddress  map[string]string // address -> agent id
	messages   map[uuid.UUID][]*fakeStoredMessage
	nextSeq    int64
	deliveries []fakeDelivery

	pingErr                 error
	getMailboxErr           error
	insertMailboxErr        error
	mailboxesByAddressesErr error
	insertMessagesErr       error
	listErr                 error
	markReadErr             error

	getMailboxFn    func(ctx context.Context, agentID string) (Mailbox, bool, error)
	insertMailboxFn func(ctx context.Context, mailbox Mailbox) (Mailbox, bool, error)
	listCalls       []fakeListCall
	lookupCalls     [][]string
	markReadCalls   []uuid.UUID
}

func newFakeStore(now time.Time) *fakeStore {
	return &fakeStore{
		now:       now,
		mailboxes: map[string]Mailbox{},
		byID:      map[uuid.UUID]Mailbox{},
		byAddress: map[string]string{},
		messages:  map[uuid.UUID][]*fakeStoredMessage{},
	}
}

func (f *fakeStore) Ping(context.Context) error {
	return f.pingErr
}

func (f *fakeStore) GetMailboxByAgent(ctx context.Context, agentID string) (Mailbox, bool, error) {
	if f.getMailboxFn != nil {
		return f.getMailboxFn(ctx, agentID)
	}
	if f.getMailboxErr != nil {
		return Mailbox{}, false, f.getMailboxErr
	}
	mailbox, ok := f.mailboxes[agentID]
	return mailbox, ok, nil
}

func (f *fakeStore) InsertMailbox(ctx context.Context, mailbox Mailbox) (Mailbox, bool, error) {
	if f.insertMailboxFn != nil {
		return f.insertMailboxFn(ctx, mailbox)
	}
	if f.insertMailboxErr != nil {
		return Mailbox{}, false, f.insertMailboxErr
	}
	if _, exists := f.mailboxes[mailbox.AgentID]; exists {
		return Mailbox{}, false, nil
	}
	if _, exists := f.byAddress[mailbox.Address]; exists {
		return Mailbox{}, false, nil
	}
	if mailbox.ID == uuid.Nil {
		mailbox.ID = uuid.New()
	}
	if mailbox.CreatedAt.IsZero() {
		mailbox.CreatedAt = f.now
	}
	f.mailboxes[mailbox.AgentID] = mailbox
	f.byID[mailbox.ID] = mailbox
	f.byAddress[mailbox.Address] = mailbox.AgentID
	return mailbox, true, nil
}

func (f *fakeStore) MailboxesByAddresses(_ context.Context, addresses []string) (map[string]Mailbox, error) {
	f.lookupCalls = append(f.lookupCalls, append([]string(nil), addresses...))
	if f.mailboxesByAddressesErr != nil {
		return nil, f.mailboxesByAddressesErr
	}
	result := make(map[string]Mailbox, len(addresses))
	for _, address := range addresses {
		if agentID, ok := f.byAddress[address]; ok {
			result[address] = f.mailboxes[agentID]
		}
	}
	return result, nil
}

func (f *fakeStore) InsertInboundMessages(_ context.Context, mailboxIDs []uuid.UUID, message InboundMessage) error {
	if f.insertMessagesErr != nil {
		return f.insertMessagesErr
	}
	f.deliveries = append(f.deliveries, fakeDelivery{
		mailboxIDs: append([]uuid.UUID(nil), mailboxIDs...),
		message:    cloneInboundMessage(message),
	})
	for _, mailboxID := range mailboxIDs {
		if _, ok := f.byID[mailboxID]; !ok {
			return errors.New("fake store: mailbox not found")
		}
		f.nextSeq++
		attachments := cloneAttachments(message.Attachments)
		stored := Message{
			ID:          uuid.New(),
			FromAddress: message.FromAddress,
			FromName:    message.FromName,
			To:          append([]string(nil), message.To...),
			Cc:          append([]string(nil), message.Cc...),
			Subject:     message.Subject,
			TextBody:    message.TextBody,
			HTMLBody:    message.HTMLBody,
			Attachments: attachments,
			ReceivedAt:  f.now,
		}
		f.messages[mailboxID] = append(f.messages[mailboxID], &fakeStoredMessage{
			message:        stored,
			seq:            f.nextSeq,
			hasAttachments: len(attachments) > 0,
		})
	}
	return nil
}

func (f *fakeStore) ListMessages(_ context.Context, mailboxID uuid.UUID, beforeSeq int64, limit int, unreadOnly bool) ([]InboxMessage, bool, error) {
	f.listCalls = append(f.listCalls, fakeListCall{
		mailboxID:  mailboxID,
		beforeSeq:  beforeSeq,
		limit:      limit,
		unreadOnly: unreadOnly,
	})
	if f.listErr != nil {
		return nil, false, f.listErr
	}
	stored := make([]*fakeStoredMessage, 0, len(f.messages[mailboxID]))
	for _, item := range f.messages[mailboxID] {
		if beforeSeq > 0 && item.seq >= beforeSeq {
			continue
		}
		if unreadOnly && item.message.ReadAt != nil {
			continue
		}
		stored = append(stored, item)
	}
	sort.Slice(stored, func(i, j int) bool { return stored[i].seq > stored[j].seq })
	more := len(stored) > limit
	if more {
		stored = stored[:limit]
	}
	items := make([]InboxMessage, 0, len(stored))
	for _, item := range stored {
		items = append(items, InboxMessage{
			ID:             item.message.ID,
			Seq:            item.seq,
			FromAddress:    item.message.FromAddress,
			FromName:       item.message.FromName,
			To:             append([]string(nil), item.message.To...),
			Subject:        item.message.Subject,
			Snippet:        snippetForTest(item.message.TextBody),
			ReceivedAt:     item.message.ReceivedAt,
			ReadAt:         cloneTime(item.message.ReadAt),
			HasAttachments: item.hasAttachments,
		})
	}
	return items, more, nil
}

func (f *fakeStore) MarkReadAndGet(_ context.Context, mailboxID, messageID uuid.UUID) (Message, bool, error) {
	f.markReadCalls = append(f.markReadCalls, messageID)
	if f.markReadErr != nil {
		return Message{}, false, f.markReadErr
	}
	for _, item := range f.messages[mailboxID] {
		if item.message.ID != messageID {
			continue
		}
		if item.message.ReadAt == nil {
			readAt := f.now
			item.message.ReadAt = &readAt
		}
		return cloneMessage(item.message), true, nil
	}
	return Message{}, false, nil
}

func (f *fakeStore) seedMailbox(agentID, prefix string) Mailbox {
	mailbox := Mailbox{
		ID:        uuid.New(),
		AgentID:   agentID,
		Address:   prefix + "@agtim.xyz",
		Prefix:    prefix,
		Domain:    "agtim.xyz",
		CreatedAt: f.now,
	}
	f.mailboxes[agentID] = mailbox
	f.byID[mailbox.ID] = mailbox
	f.byAddress[mailbox.Address] = agentID
	return mailbox
}

func (f *fakeStore) seedMessage(mailboxID uuid.UUID, message Message) Message {
	if message.ID == uuid.Nil {
		message.ID = uuid.New()
	}
	if message.ReceivedAt.IsZero() {
		message.ReceivedAt = f.now
	}
	f.nextSeq++
	f.messages[mailboxID] = append(f.messages[mailboxID], &fakeStoredMessage{
		message:        cloneMessage(message),
		seq:            f.nextSeq,
		hasAttachments: len(message.Attachments) > 0,
	})
	return message
}

func cloneInboundMessage(message InboundMessage) InboundMessage {
	clone := message
	clone.To = append([]string(nil), message.To...)
	clone.Cc = append([]string(nil), message.Cc...)
	clone.Attachments = cloneAttachments(message.Attachments)
	clone.Raw = append([]byte(nil), message.Raw...)
	clone.Headers = make(map[string][]string, len(message.Headers))
	for key, values := range message.Headers {
		clone.Headers[key] = append([]string(nil), values...)
	}
	return clone
}

func cloneMessage(message Message) Message {
	clone := message
	clone.To = append([]string(nil), message.To...)
	clone.Cc = append([]string(nil), message.Cc...)
	clone.Attachments = cloneAttachments(message.Attachments)
	clone.ReadAt = cloneTime(message.ReadAt)
	return clone
}

func cloneAttachments(attachments []Attachment) []Attachment {
	if attachments == nil {
		return []Attachment{}
	}
	return append([]Attachment(nil), attachments...)
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

// snippetForTest is intentionally simpler than the MIME parser's snippet; the
// list projection only needs a stable non-empty value for use-case assertions.
func snippetForTest(body string) string {
	if len(body) > 200 {
		return body[:200]
	}
	return body
}
