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
	now       time.Time
	mailboxes []Mailbox
	subjects  map[string]QuotaSubject
	grants    []QuotaGrant
	// owners maps Agent id -> internal human owner account id. Agents absent
	// from the map are ownerless/standalone and use the legacy quota rule.
	owners map[string]string
	// ownerPlans maps internal owner account id -> owner plan entitlement.
	ownerPlans map[string]OwnerPlanEntitlement
	// humans maps public hum_... id -> internal owner account id.
	humans     map[string]string
	messages   map[uuid.UUID][]*fakeStoredMessage
	nextSeq    int64
	deliveries []fakeDelivery

	pingErr                 error
	getMailboxErr           error
	listMailboxesErr        error
	mailboxesByAddressesErr error
	insertMessagesErr       error
	listErr                 error
	markReadErr             error
	getSubjectErr           error
	listGrantsErr           error
	insertGrantErr          error
	getGrantErr             error
	ensureSubjectErr        error
	claimErr                error
	seqExistsErr            error

	getMailboxFn       func(ctx context.Context, agentID string) (Mailbox, bool, error)
	insertMailboxFn    func(ctx context.Context, mailbox Mailbox) (Mailbox, bool, error)
	claimHook          func(ctx context.Context, agentID string, subject QuotaSubject) error
	listCalls          []fakeListCall
	lookupCalls        [][]string
	markReadCalls      []uuid.UUID
	getMessageCalls    []uuid.UUID
	seqExistsCalls     []int64
	claimCalls         int
	ensureSubjectCalls int
	insertGrantCalls   int
	getSubjectCalls    int
	listMailboxesCalls int
}

func newFakeStore(now time.Time) *fakeStore {
	return &fakeStore{
		now:        now,
		subjects:   map[string]QuotaSubject{},
		owners:     map[string]string{},
		messages:   map[uuid.UUID][]*fakeStoredMessage{},
		ownerPlans: map[string]OwnerPlanEntitlement{},
		humans:     map[string]string{},
	}
}

func (f *fakeStore) Ping(context.Context) error {
	return f.pingErr
}

func (f *fakeStore) sortedMailboxes(agentID string) []Mailbox {
	result := make([]Mailbox, 0)
	for _, mailbox := range f.mailboxes {
		if mailbox.AgentID == agentID {
			result = append(result, mailbox)
		}
	}
	sortMailboxes(result)
	return result
}

func (f *fakeStore) GetMailboxByAgent(ctx context.Context, agentID string) (Mailbox, bool, error) {
	if f.getMailboxFn != nil {
		return f.getMailboxFn(ctx, agentID)
	}
	if f.getMailboxErr != nil {
		return Mailbox{}, false, f.getMailboxErr
	}
	for _, mailbox := range f.mailboxes {
		if mailbox.AgentID == agentID && mailbox.IsPrimary {
			return mailbox, true, nil
		}
	}
	return Mailbox{}, false, nil
}

func (f *fakeStore) ListMailboxesByAgent(_ context.Context, agentID string) ([]Mailbox, error) {
	f.listMailboxesCalls++
	if f.listMailboxesErr != nil {
		return nil, f.listMailboxesErr
	}
	return f.sortedMailboxes(agentID), nil
}

func (f *fakeStore) GetMailboxByID(_ context.Context, agentID string, mailboxID uuid.UUID) (Mailbox, bool, error) {
	for _, mailbox := range f.mailboxes {
		if mailbox.AgentID == agentID && mailbox.ID == mailboxID {
			return mailbox, true, nil
		}
	}
	return Mailbox{}, false, nil
}

func (f *fakeStore) ListMailboxesByOrganization(_ context.Context, orgID string) ([]Mailbox, error) {
	if f.listMailboxesErr != nil {
		return nil, f.listMailboxesErr
	}
	result := make([]Mailbox, 0)
	for _, mailbox := range f.mailboxes {
		if mailbox.OrgID == orgID && orgID != "" {
			result = append(result, mailbox)
		}
	}
	sortMailboxes(result)
	return result, nil
}

func (f *fakeStore) GetMailboxByOrganizationAndID(_ context.Context, orgID string, mailboxID uuid.UUID) (Mailbox, bool, error) {
	for _, mailbox := range f.mailboxes {
		if mailbox.OrgID == orgID && orgID != "" && mailbox.ID == mailboxID {
			return mailbox, true, nil
		}
	}
	return Mailbox{}, false, nil
}

func (f *fakeStore) SetMailboxOrganization(_ context.Context, agentID string, mailboxID uuid.UUID, orgID string) (Mailbox, bool, error) {
	for i := range f.mailboxes {
		if f.mailboxes[i].AgentID == agentID && f.mailboxes[i].ID == mailboxID {
			f.mailboxes[i].OrgID = orgID
			return f.mailboxes[i], true, nil
		}
	}
	return Mailbox{}, false, nil
}

func (f *fakeStore) getMailboxByAgentAndAddress(agentID, address string) (Mailbox, bool) {
	for _, mailbox := range f.mailboxes {
		if mailbox.AgentID == agentID && mailbox.Address == address {
			return mailbox, true
		}
	}
	return Mailbox{}, false
}

func (f *fakeStore) getMailboxByAddress(address string) (Mailbox, bool) {
	for _, mailbox := range f.mailboxes {
		if mailbox.Address == address {
			return mailbox, true
		}
	}
	return Mailbox{}, false
}

func (f *fakeStore) ClaimMailbox(_ context.Context, agentID string, legacyBaseQuantity, ownedBaseQuantity int, fn func(ctx context.Context, tx QuotaTx, subject QuotaSubject, ownerAccountID string) error) error {
	f.claimCalls++
	if f.claimErr != nil {
		return f.claimErr
	}
	// Snapshot state so an error from fn rolls back the fake transaction.
	savedMailboxes := append([]Mailbox(nil), f.mailboxes...)
	savedSubjects := make(map[string]QuotaSubject, len(f.subjects))
	for key, value := range f.subjects {
		savedSubjects[key] = value
	}
	subject, ok := f.subjects[agentID]
	if !ok {
		baseQuantity := legacyBaseQuantity
		ownerAccountID := f.owners[agentID]
		if ownerAccountID != "" {
			baseQuantity = ownedBaseQuantity
		}
		subject = QuotaSubject{AgentID: agentID, BaseQuantity: baseQuantity, CreatedAt: f.now, UpdatedAt: f.now}
		f.subjects[agentID] = subject
	}
	if f.claimHook != nil {
		if err := f.claimHook(context.Background(), agentID, subject); err != nil {
			f.mailboxes = savedMailboxes
			f.subjects = savedSubjects
			return err
		}
	}
	tx := &fakeQuotaTx{store: f}
	err := fn(context.Background(), tx, subject, f.owners[agentID])
	if err != nil {
		f.mailboxes = savedMailboxes
		f.subjects = savedSubjects
		return err
	}
	return nil
}

// fakeQuotaTx mutates the fake store directly; rollback is handled by
// ClaimMailbox snapshotting state around fn.
type fakeQuotaTx struct {
	store *fakeStore
}

func (tx *fakeQuotaTx) ListMailboxesByAgent(_ context.Context, agentID string) ([]Mailbox, error) {
	if tx.store.listMailboxesErr != nil {
		return nil, tx.store.listMailboxesErr
	}
	return tx.store.sortedMailboxes(agentID), nil
}

func (tx *fakeQuotaTx) ListMailboxesByOwner(_ context.Context, ownerAccountID string) ([]Mailbox, error) {
	result := make([]Mailbox, 0)
	for _, mailbox := range tx.store.mailboxes {
		if tx.store.owners[mailbox.AgentID] == ownerAccountID && ownerAccountID != "" {
			result = append(result, mailbox)
		}
	}
	sortMailboxes(result)
	return result, nil
}

func (tx *fakeQuotaTx) GetMailboxByAgentAndAddress(_ context.Context, agentID, address string) (Mailbox, bool, error) {
	mailbox, ok := tx.store.getMailboxByAgentAndAddress(agentID, address)
	return mailbox, ok, nil
}

func (tx *fakeQuotaTx) GetMailboxByAddress(_ context.Context, address string) (Mailbox, bool, error) {
	mailbox, ok := tx.store.getMailboxByAddress(address)
	return mailbox, ok, nil
}

func (tx *fakeQuotaTx) ListQuotaGrants(_ context.Context, agentID string) ([]QuotaGrant, error) {
	if tx.store.listGrantsErr != nil {
		return nil, tx.store.listGrantsErr
	}
	return tx.store.listGrants(agentID), nil
}

func (tx *fakeQuotaTx) InsertMailbox(ctx context.Context, mailbox Mailbox) (Mailbox, bool, error) {
	return tx.store.insertMailbox(ctx, mailbox)
}

func (tx *fakeQuotaTx) LoadOwnerQuotaState(ctx context.Context, ownerAccountID string) (OwnerQuotaState, error) {
	return tx.store.LoadOwnerQuotaState(ctx, ownerAccountID)
}

func (f *fakeStore) insertMailbox(_ context.Context, mailbox Mailbox) (Mailbox, bool, error) {
	if f.insertMailboxFn != nil {
		return f.insertMailboxFn(context.Background(), mailbox)
	}
	if _, exists := f.getMailboxByAddress(mailbox.Address); exists {
		return Mailbox{}, false, nil
	}
	if mailbox.IsPrimary {
		for _, existing := range f.mailboxes {
			if existing.AgentID == mailbox.AgentID && existing.IsPrimary {
				return Mailbox{}, false, nil
			}
		}
	}
	if mailbox.ID == uuid.Nil {
		mailbox.ID = uuid.New()
	}
	if mailbox.CreatedAt.IsZero() {
		mailbox.CreatedAt = f.now
	}
	f.mailboxes = append(f.mailboxes, mailbox)
	return mailbox, true, nil
}

func (f *fakeStore) GetQuotaSubject(_ context.Context, agentID string) (QuotaSubject, bool, error) {
	f.getSubjectCalls++
	if f.getSubjectErr != nil {
		return QuotaSubject{}, false, f.getSubjectErr
	}
	subject, ok := f.subjects[agentID]
	return subject, ok, nil
}

func (f *fakeStore) EnsureQuotaSubject(_ context.Context, agentID string, legacyBaseQuantity, ownedBaseQuantity int) (QuotaSubject, error) {
	f.ensureSubjectCalls++
	if f.ensureSubjectErr != nil {
		return QuotaSubject{}, f.ensureSubjectErr
	}
	if subject, ok := f.subjects[agentID]; ok {
		return subject, nil
	}
	baseQuantity := legacyBaseQuantity
	if f.owners[agentID] != "" {
		baseQuantity = ownedBaseQuantity
	}
	subject := QuotaSubject{AgentID: agentID, BaseQuantity: baseQuantity, CreatedAt: f.now, UpdatedAt: f.now}
	f.subjects[agentID] = subject
	return subject, nil
}

func (f *fakeStore) listGrants(agentID string) []QuotaGrant {
	result := make([]QuotaGrant, 0)
	for _, grant := range f.grants {
		if grant.AgentID == agentID {
			result = append(result, grant)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if !result[i].CreatedAt.Equal(result[j].CreatedAt) {
			return result[i].CreatedAt.Before(result[j].CreatedAt)
		}
		return result[i].GrantID.String() < result[j].GrantID.String()
	})
	return result
}

func (f *fakeStore) ListQuotaGrants(_ context.Context, agentID string) ([]QuotaGrant, error) {
	if f.listGrantsErr != nil {
		return nil, f.listGrantsErr
	}
	return f.listGrants(agentID), nil
}

func (f *fakeStore) GetQuotaGrantByIdempotencyKey(_ context.Context, key string) (QuotaGrant, bool, error) {
	if f.getGrantErr != nil {
		return QuotaGrant{}, false, f.getGrantErr
	}
	for _, grant := range f.grants {
		if grant.IdempotencyKey == key {
			return grant, true, nil
		}
	}
	return QuotaGrant{}, false, nil
}

func (f *fakeStore) GetQuotaGrantByOrderLine(_ context.Context, source, orderID, orderLineID string) (QuotaGrant, bool, error) {
	if f.getGrantErr != nil {
		return QuotaGrant{}, false, f.getGrantErr
	}
	for _, grant := range f.grants {
		if grant.Source == source && grant.OrderID == orderID && grant.OrderLineID == orderLineID {
			return grant, true, nil
		}
	}
	return QuotaGrant{}, false, nil
}

func (f *fakeStore) InsertQuotaGrant(_ context.Context, grant QuotaGrant) (QuotaGrant, bool, error) {
	f.insertGrantCalls++
	if f.insertGrantErr != nil {
		return QuotaGrant{}, false, f.insertGrantErr
	}
	for _, existing := range f.grants {
		if existing.IdempotencyKey == grant.IdempotencyKey {
			return QuotaGrant{}, false, nil
		}
		if existing.Source == grant.Source && existing.OrderID == grant.OrderID && existing.OrderLineID == grant.OrderLineID {
			return QuotaGrant{}, false, nil
		}
	}
	if grant.GrantID == uuid.Nil {
		grant.GrantID = uuid.New()
	}
	if grant.CreatedAt.IsZero() {
		grant.CreatedAt = f.now
	}
	f.grants = append(f.grants, grant)
	return grant, true, nil
}

func (f *fakeStore) GetAgentOwner(_ context.Context, agentID string) (string, error) {
	return f.owners[agentID], nil
}

func (f *fakeStore) ResolveHumanAccountID(_ context.Context, publicID string) (string, bool, error) {
	internal, ok := f.humans[publicID]
	return internal, ok, nil
}

func (f *fakeStore) GetOwnerPlanEntitlement(_ context.Context, ownerAccountID string) (OwnerPlanEntitlement, bool, error) {
	plan, ok := f.ownerPlans[ownerAccountID]
	return plan, ok, nil
}

func (f *fakeStore) GetOwnerPlanEntitlementByIdempotencyKey(_ context.Context, key string) (OwnerPlanEntitlement, bool, error) {
	for _, plan := range f.ownerPlans {
		if plan.IdempotencyKey == key {
			return plan, true, nil
		}
	}
	return OwnerPlanEntitlement{}, false, nil
}

func (f *fakeStore) UpsertOwnerPlanEntitlement(_ context.Context, entitlement OwnerPlanEntitlement) (OwnerPlanEntitlement, error) {
	for ownerID, existing := range f.ownerPlans {
		if existing.IdempotencyKey == entitlement.IdempotencyKey && ownerID != entitlement.OwnerAccountID {
			return OwnerPlanEntitlement{}, ErrOwnerPlanIdempotencyConflict
		}
	}
	entitlement.UpdatedAt = f.now
	f.ownerPlans[entitlement.OwnerAccountID] = entitlement
	return entitlement, nil
}

func (f *fakeStore) LoadOwnerQuotaState(_ context.Context, ownerAccountID string) (OwnerQuotaState, error) {
	state := OwnerQuotaState{
		OwnerAccountID: ownerAccountID,
		AgentIDs:       make([]string, 0),
		Mailboxes:      make([]Mailbox, 0),
		Subjects:       make(map[string]QuotaSubject),
		Grants:         make(map[string][]QuotaGrant),
	}
	for agentID, ownerID := range f.owners {
		if ownerID == ownerAccountID && ownerAccountID != "" {
			state.AgentIDs = append(state.AgentIDs, agentID)
		}
	}
	sort.Strings(state.AgentIDs)
	for _, agentID := range state.AgentIDs {
		if subject, ok := f.subjects[agentID]; ok {
			state.Subjects[agentID] = subject
		}
		if grants := f.listGrants(agentID); len(grants) > 0 {
			state.Grants[agentID] = grants
		}
	}
	for _, mailbox := range f.mailboxes {
		if f.owners[mailbox.AgentID] == ownerAccountID && ownerAccountID != "" {
			state.Mailboxes = append(state.Mailboxes, mailbox)
		}
	}
	if plan, ok := f.ownerPlans[ownerAccountID]; ok {
		state.Plan = plan
		state.HasPlan = true
	}
	return state, nil
}

func (f *fakeStore) MailboxesByAddresses(_ context.Context, addresses []string) (map[string]Mailbox, error) {
	f.lookupCalls = append(f.lookupCalls, append([]string(nil), addresses...))
	if f.mailboxesByAddressesErr != nil {
		return nil, f.mailboxesByAddressesErr
	}
	result := make(map[string]Mailbox, len(addresses))
	for _, address := range addresses {
		if mailbox, ok := f.getMailboxByAddress(address); ok {
			result[address] = mailbox
		}
	}
	return result, nil
}

func (f *fakeStore) mailboxByID(id uuid.UUID) (Mailbox, bool) {
	for _, mailbox := range f.mailboxes {
		if mailbox.ID == id {
			return mailbox, true
		}
	}
	return Mailbox{}, false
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
		if _, ok := f.mailboxByID(mailboxID); !ok {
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

func (f *fakeStore) MessageSeqExists(_ context.Context, mailboxID uuid.UUID, seq int64) (bool, error) {
	f.seqExistsCalls = append(f.seqExistsCalls, seq)
	if f.seqExistsErr != nil {
		return false, f.seqExistsErr
	}
	for _, item := range f.messages[mailboxID] {
		if item.seq == seq {
			return true, nil
		}
	}
	return false, nil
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

func (f *fakeStore) GetMessage(_ context.Context, mailboxID, messageID uuid.UUID) (Message, bool, error) {
	f.getMessageCalls = append(f.getMessageCalls, messageID)
	if f.markReadErr != nil {
		return Message{}, false, f.markReadErr
	}
	for _, item := range f.messages[mailboxID] {
		if item.message.ID == messageID {
			return cloneMessage(item.message), true, nil
		}
	}
	return Message{}, false, nil
}

// seedMailbox creates a primary mailbox in the legacy domain, matching the
// pre-multi-mailbox tests. Use addMailbox for additional mailboxes.
func (f *fakeStore) seedMailbox(agentID, prefix string) Mailbox {
	return f.addMailbox(agentID, prefix, "agtim.xyz", true, f.now)
}

func (f *fakeStore) addMailbox(agentID, prefix, domain string, isPrimary bool, createdAt time.Time) Mailbox {
	mailbox := Mailbox{
		ID:        uuid.New(),
		AgentID:   agentID,
		Address:   prefix + "@" + domain,
		Prefix:    prefix,
		Domain:    domain,
		IsPrimary: isPrimary,
		CreatedAt: createdAt,
	}
	f.mailboxes = append(f.mailboxes, mailbox)
	return mailbox
}

func (f *fakeStore) seedQuotaSubject(agentID string, baseQuantity int) {
	f.subjects[agentID] = QuotaSubject{
		AgentID:      agentID,
		BaseQuantity: baseQuantity,
		CreatedAt:    f.now,
		UpdatedAt:    f.now,
	}
}

// seedOwner explicitly records that agentID is owned by ownerAccountID.
func (f *fakeStore) seedOwner(agentID, ownerAccountID string) {
	f.owners[agentID] = ownerAccountID
}

// seedHuman records the public hum_... -> internal account id mapping used by
// the owner-plan endpoints.
func (f *fakeStore) seedHuman(publicID, internalID string) {
	f.humans[publicID] = internalID
}

// seedOwnerPlan stores an owner plan entitlement keyed by internal owner id.
func (f *fakeStore) seedOwnerPlan(plan OwnerPlanEntitlement) {
	if plan.UpdatedAt.IsZero() {
		plan.UpdatedAt = f.now
	}
	f.ownerPlans[plan.OwnerAccountID] = plan
}

func (f *fakeStore) seedGrant(grant QuotaGrant) QuotaGrant {
	if grant.GrantID == uuid.Nil {
		grant.GrantID = uuid.New()
	}
	if grant.CreatedAt.IsZero() {
		grant.CreatedAt = f.now
	}
	f.grants = append(f.grants, grant)
	return grant
}

func (f *fakeStore) countMailboxes(agentID string) int {
	count := 0
	for _, mailbox := range f.mailboxes {
		if mailbox.AgentID == agentID {
			count++
		}
	}
	return count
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
