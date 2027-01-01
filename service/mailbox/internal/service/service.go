// Package service contains mailbox use cases: prefix/Agent/domain validation,
// multi-mailbox claiming, quota derivation, grant intake, inbound delivery
// routing, inbox listing and read-message access. It depends only on the Store
// interface; PostgreSQL and HTTP live in adapters.
package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/mailmessage"
)

const (
	defaultInboxLimit = 20
	maxInboxLimit     = 50
	defaultDomain     = "agtim.xyz"
	defaultFreeQuota  = 3
)

// QuotaTx is the transactional view used by Claim while the Agent's
// quota_subjects row is locked (SELECT ... FOR UPDATE). The store implementation
// commits only when the callback returns nil.
type QuotaTx interface {
	ListMailboxesByOwner(ctx context.Context, ownerAccountID string) ([]Mailbox, error)
	GetMailboxByOwnerAndAddress(ctx context.Context, ownerAccountID, address string) (Mailbox, bool, error)
	GetMailboxByAddress(ctx context.Context, address string) (Mailbox, bool, error)
	ListQuotaGrants(ctx context.Context, ownerAccountID string) ([]QuotaGrant, error)
	InsertMailbox(ctx context.Context, mailbox Mailbox) (Mailbox, bool, error)
	// GetEffectivePlanSeats returns the owner plan seats that contribute
	// capacity at now (0 without an active in-window human plan row).
	GetEffectivePlanSeats(ctx context.Context, ownerAccountID string, now time.Time) (int, error)
}

// Store is the persistence port used by the use-case layer. Every message
// query is scoped by mailbox_id, and every mailbox lookup is scoped by the
// authenticated Agent except the global address lookup used for claims and
// inbound delivery.
type Store interface {
	Ping(ctx context.Context) error
	// ResolveMailOwner maps a public token/tool subject (hum_/agt_), an
	// internal account id, or a durable legacy alias to the canonical mailbox
	// owner account_id. Human tokens resolve directly to the human account.
	ResolveMailOwner(ctx context.Context, subjectID string) (MailOwner, error)
	GetMailboxByOwner(ctx context.Context, ownerAccountID string) (Mailbox, bool, error)
	ListMailboxesByOwner(ctx context.Context, ownerAccountID string) ([]Mailbox, error)
	GetMailboxByOwnerAndID(ctx context.Context, ownerAccountID string, mailboxID uuid.UUID) (Mailbox, bool, error)
	MailboxesByAddresses(ctx context.Context, addresses []string) (map[string]Mailbox, error)
	// Organization sharing (issue #716). ListMailboxesByOrganization and
	// GetMailboxByOrganizationAndID are called only by the BFF after it has
	// verified the caller's organization membership; SetMailboxOrganization is
	// scoped by the owning Agent.
	ListMailboxesByOrganization(ctx context.Context, orgID string) ([]Mailbox, error)
	GetMailboxByOrganizationAndID(ctx context.Context, orgID string, mailboxID uuid.UUID) (Mailbox, bool, error)
	SetMailboxOrganization(ctx context.Context, ownerAccountID string, mailboxID uuid.UUID, orgID string) (Mailbox, bool, error)
	ClaimMailbox(ctx context.Context, ownerAccountID string, defaultBaseQuantity int, fn func(ctx context.Context, tx QuotaTx, subject QuotaSubject) error) error
	GetQuotaSubject(ctx context.Context, ownerAccountID string) (QuotaSubject, bool, error)
	EnsureQuotaSubject(ctx context.Context, ownerAccountID string, defaultBaseQuantity int) (QuotaSubject, error)
	ListQuotaGrants(ctx context.Context, ownerAccountID string) ([]QuotaGrant, error)
	GetQuotaGrantByIdempotencyKey(ctx context.Context, key string) (QuotaGrant, bool, error)
	GetQuotaGrantByOrderLine(ctx context.Context, source, orderID, orderLineID string) (QuotaGrant, bool, error)
	InsertQuotaGrant(ctx context.Context, grant QuotaGrant) (QuotaGrant, bool, error)
	// Owner-plan entitlements are keyed by the internal human account id.
	ResolveHumanAccountID(ctx context.Context, publicID string) (string, bool, error)
	GetEffectivePlanSeats(ctx context.Context, ownerAccountID string, now time.Time) (int, error)
	GetOwnerPlanEntitlement(ctx context.Context, ownerAccountID string) (OwnerPlanEntitlement, bool, error)
	GetOwnerPlanEntitlementByIdempotencyKey(ctx context.Context, key string) (OwnerPlanEntitlement, bool, error)
	UpsertOwnerPlanEntitlement(ctx context.Context, entitlement OwnerPlanEntitlement) (OwnerPlanEntitlement, error)
	InsertInboundMessages(ctx context.Context, mailboxIDs []uuid.UUID, message InboundMessage) error
	ListMessages(ctx context.Context, mailboxID uuid.UUID, beforeSeq int64, limit int, unreadOnly bool) ([]InboxMessage, bool, error)
	MessageSeqExists(ctx context.Context, mailboxID uuid.UUID, seq int64) (bool, error)
	MarkReadAndGet(ctx context.Context, mailboxID, messageID uuid.UUID) (Message, bool, error)
	// GetMessage reads a message without changing its read state, for
	// read-only organization-member visibility.
	GetMessage(ctx context.Context, mailboxID, messageID uuid.UUID) (Message, bool, error)
}

// Options configures the domain service. Domain is the legacy/default mailbox
// domain; AllowedDomains restricts new claims (empty means just Domain);
// DefaultDomain is used when a claim omits a domain (empty means Domain).
type Options struct {
	Domain         string
	AllowedDomains []string
	DefaultDomain  string
	FreeQuota      int
	Now            func() time.Time
}

// MailboxDomains is the browser/agent-safe list of claimable mailbox domains.
type MailboxDomains struct {
	Domains       []string `json:"domains"`
	DefaultDomain string   `json:"default_domain"`
}

// Service implements the mailbox use cases.
type Service struct {
	store          Store
	domain         string
	allowedDomains map[string]struct{}
	domainList     []string
	defaultDomain  string
	freeQuota      int
	now            func() time.Time
}

// New constructs the service. Domains are normalized to lowercase with one
// trailing root dot removed. An empty allowed list means only Domain is
// allowed. FreeQuota defaults to 3 when non-positive and is the legacy base
// for ownerless/standalone Agents (one free mailbox on each free-eligible
// suffix up to base). Human-owned mailboxes use the user-level free pool fixed
// by option A: at most 3 free mailboxes total per human owner, at most one per
// free suffix, no per-owned-Agent free limit, agtim.io paid-only; see
// quota.go.
func New(store Store, opts Options) *Service {
	domain := NormalizeDomain(opts.Domain)
	if domain == "" {
		domain = defaultDomain
	}
	allowed := make(map[string]struct{})
	domainList := make([]string, 0, len(opts.AllowedDomains))
	for _, raw := range opts.AllowedDomains {
		candidate := NormalizeDomain(raw)
		if candidate == "" {
			continue
		}
		if _, duplicate := allowed[candidate]; duplicate {
			continue
		}
		allowed[candidate] = struct{}{}
		domainList = append(domainList, candidate)
	}
	if len(allowed) == 0 {
		allowed[domain] = struct{}{}
		domainList = []string{domain}
	}
	defaultClaimDomain := NormalizeDomain(opts.DefaultDomain)
	if defaultClaimDomain == "" {
		defaultClaimDomain = domain
	}
	if _, ok := allowed[defaultClaimDomain]; !ok {
		// Config.Load rejects this combination at startup. For direct
		// construction, fall back to a deterministic allowed domain.
		if _, ok := allowed[domain]; ok {
			defaultClaimDomain = domain
		} else {
			defaultClaimDomain = domainList[0]
		}
	}
	freeQuota := opts.FreeQuota
	if freeQuota <= 0 {
		freeQuota = defaultFreeQuota
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		store:          store,
		domain:         domain,
		allowedDomains: allowed,
		domainList:     domainList,
		defaultDomain:  defaultClaimDomain,
		freeQuota:      freeQuota,
		now:            now,
	}
}

// Domain returns the configured legacy mailbox domain.
func (s *Service) Domain() string {
	return s.domain
}

// Domains returns the claimable domains in configuration order and the
// default domain used when a claim omits domain. The returned slice is a copy.
func (s *Service) Domains() MailboxDomains {
	return MailboxDomains{
		Domains:       append([]string(nil), s.domainList...),
		DefaultDomain: s.defaultDomain,
	}
}

// resolveClaimDomain returns the normalized claim domain and validates its
// syntax. The allowed-list check is applied inside the claim transaction only
// when a new address is actually created, so re-claiming an existing address
// (same Agent, idempotent) keeps working after its domain is disabled.
func (s *Service) resolveClaimDomain(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return s.defaultDomain, nil
	}
	domain := NormalizeDomain(raw)
	if !ValidDomainShape(domain) {
		return "", invalidArgument("domain", "invalid domain")
	}
	return domain, nil
}

func (s *Service) domainAllowed(domain string) bool {
	_, ok := s.allowedDomains[domain]
	return ok
}

// resolveOwner resolves the token/tool subject to the canonical mailbox owner.
func (s *Service) resolveOwner(ctx context.Context, subjectID string) (MailOwner, error) {
	subjectID = strings.TrimSpace(subjectID)
	if !ValidOwnerID(subjectID) {
		return MailOwner{}, invalidArgument("owner_account_id", "invalid mailbox owner id")
	}
	owner, err := s.store.ResolveMailOwner(ctx, subjectID)
	if err != nil {
		return MailOwner{}, fmt.Errorf("mailbox: resolve mailbox owner: %w", err)
	}
	if strings.TrimSpace(owner.AccountID) == "" {
		return MailOwner{}, invalidArgument("owner_account_id", "invalid mailbox owner id")
	}
	return owner, nil
}

func (s *Service) defaultBaseQuantity(owner MailOwner) int {
	if owner.IsHuman {
		return ownerFreePoolLimit
	}
	return s.freeQuota
}

// quotaForOwner derives one owner's pooled quota. Plan seats are allocated to
// mailboxes beyond the owner's base + active grants, in retention order.
func quotaForOwner(baseQuantity int, grants []QuotaGrant, mailboxes []Mailbox, now time.Time, planSeats int) Quota {
	// The human owner's plan seats are pooled capacity: report them as part of
	// purchased/service capacity even before overflow mailboxes use them.
	return buildQuota(baseQuantity, grants, len(mailboxes), now, planSeats, planSeats)
}

// snapshotOwner loads one owner's derived quota and ordered mailboxes with
// statuses assigned. It never creates a quota_subject row.
func (s *Service) snapshotOwner(ctx context.Context, owner MailOwner) (Quota, []Mailbox, error) {
	now := s.now()
	subject, found, err := s.store.GetQuotaSubject(ctx, owner.AccountID)
	if err != nil {
		return Quota{}, nil, fmt.Errorf("mailbox: load quota subject: %w", err)
	}
	base := s.defaultBaseQuantity(owner)
	if found {
		base = subject.BaseQuantity
	}
	grants, err := s.store.ListQuotaGrants(ctx, owner.AccountID)
	if err != nil {
		return Quota{}, nil, fmt.Errorf("mailbox: list quota grants: %w", err)
	}
	mailboxes, err := s.store.ListMailboxesByOwner(ctx, owner.AccountID)
	if err != nil {
		return Quota{}, nil, fmt.Errorf("mailbox: list owner mailboxes: %w", err)
	}
	planSeats, err := s.store.GetEffectivePlanSeats(ctx, owner.AccountID, now)
	if err != nil {
		return Quota{}, nil, fmt.Errorf("mailbox: load effective plan seats: %w", err)
	}
	sortMailboxes(mailboxes)
	quota := quotaForOwner(base, grants, mailboxes, now, planSeats)
	assignMailboxStatuses(mailboxes, quota.ServiceCapacity)
	return quota, mailboxes, nil
}

// snapshot resolves a token/tool subject or internal owner account id.
func (s *Service) snapshot(ctx context.Context, subjectID string) (Quota, []Mailbox, error) {
	owner, err := s.resolveOwner(ctx, subjectID)
	if err != nil {
		return Quota{}, nil, err
	}
	return s.snapshotOwner(ctx, owner)
}

// Claim validates a prefix/domain and claims a mailbox for the owner behind
// subjectID. Claiming the same full address again is idempotent and does not
// consume capacity. An address owned by another account is ALREADY_EXISTS. A
// new address requires capacity (base + active grants + effective plan seats),
// otherwise QUOTA_EXCEEDED. The owner's quota_subject row is locked for the
// duration so concurrent claims cannot exceed capacity; the address unique
// constraint is the final arbiter.
func (s *Service) Claim(ctx context.Context, subjectID, rawPrefix, rawDomain string) (ClaimResult, error) {
	owner, err := s.resolveOwner(ctx, subjectID)
	if err != nil {
		return ClaimResult{}, err
	}
	prefix, err := NormalizePrefix(rawPrefix)
	if err != nil {
		return ClaimResult{}, err
	}
	domain, err := s.resolveClaimDomain(rawDomain)
	if err != nil {
		return ClaimResult{}, err
	}
	address := prefix + "@" + domain
	now := s.now()
	defaultBase := s.defaultBaseQuantity(owner)

	var result ClaimResult
	err = s.store.ClaimMailbox(ctx, owner.AccountID, defaultBase, func(ctx context.Context, tx QuotaTx, subject QuotaSubject) error {
		planSeats, err := tx.GetEffectivePlanSeats(ctx, owner.AccountID, now)
		if err != nil {
			return fmt.Errorf("mailbox: load effective plan seats: %w", err)
		}
		existing, found, err := tx.GetMailboxByOwnerAndAddress(ctx, owner.AccountID, address)
		if err != nil {
			return fmt.Errorf("mailbox: load mailbox by address: %w", err)
		}
		if found {
			mailboxes, err := tx.ListMailboxesByOwner(ctx, owner.AccountID)
			if err != nil {
				return fmt.Errorf("mailbox: list owner mailboxes: %w", err)
			}
			grants, err := tx.ListQuotaGrants(ctx, owner.AccountID)
			if err != nil {
				return fmt.Errorf("mailbox: list quota grants: %w", err)
			}
			sortMailboxes(mailboxes)
			quota := quotaForOwner(subject.BaseQuantity, grants, mailboxes, now, planSeats)
			assignMailboxStatuses(mailboxes, quota.ServiceCapacity)
			for i := range mailboxes {
				if mailboxes[i].ID == existing.ID {
					existing = mailboxes[i]
					break
				}
			}
			result = ClaimResult{Mailbox: existing, Quota: quota}
			return nil
		}

		// The full address belongs to another owner: report the address conflict
		// before checking this owner's capacity.
		if other, taken, err := tx.GetMailboxByAddress(ctx, address); err != nil {
			return fmt.Errorf("mailbox: resolve address owner: %w", err)
		} else if taken && other.OwnerAccountID != owner.AccountID {
			return alreadyExists("prefix", "mailbox address is already claimed; choose a different prefix")
		}
		if !s.domainAllowed(domain) {
			return invalidArgument("domain", "domain is not allowed for new mailboxes")
		}

		mailboxes, err := tx.ListMailboxesByOwner(ctx, owner.AccountID)
		if err != nil {
			return fmt.Errorf("mailbox: list owner mailboxes: %w", err)
		}
		grants, err := tx.ListQuotaGrants(ctx, owner.AccountID)
		if err != nil {
			return fmt.Errorf("mailbox: list quota grants: %w", err)
		}
		sortMailboxes(mailboxes)
		var decision claimQuotaDecision
		if owner.IsHuman {
			decision = checkHumanClaimQuota(subject.BaseQuantity, grants, mailboxes, domain, now, planSeats)
		} else {
			decision = checkLegacyClaimQuota(subject.BaseQuantity, grants, mailboxes, domain, now)
		}
		if !decision.allowed() {
			return claimQuotaError(decision, domain)
		}

		candidate := Mailbox{
			OwnerAccountID: owner.AccountID,
			Address:        address,
			Prefix:         prefix,
			Domain:         domain,
			IsPrimary:      len(mailboxes) == 0,
			IsFree:         decision == claimQuotaAllowedFree,
		}
		created, inserted, err := tx.InsertMailbox(ctx, candidate)
		if err != nil {
			return fmt.Errorf("mailbox: insert mailbox: %w", err)
		}
		if !inserted {
			return alreadyExists("prefix", "mailbox address is already claimed; choose a different prefix")
		}
		mailboxes = append(mailboxes, created)
		sortMailboxes(mailboxes)
		quota := quotaForOwner(subject.BaseQuantity, grants, mailboxes, now, planSeats)
		assignMailboxStatuses(mailboxes, quota.ServiceCapacity)
		for i := range mailboxes {
			if mailboxes[i].ID == created.ID {
				created = mailboxes[i]
				break
			}
		}
		result = ClaimResult{Mailbox: created, Quota: quota}
		return nil
	})
	if err != nil {
		return ClaimResult{}, err
	}
	return result, nil
}

// GetMailbox returns the calling owner's primary mailbox and quota.
func (s *Service) GetMailbox(ctx context.Context, subjectID string) (ClaimResult, error) {
	quota, mailboxes, err := s.snapshot(ctx, subjectID)
	if err != nil {
		return ClaimResult{}, err
	}
	for _, mailbox := range mailboxes {
		if mailbox.IsPrimary {
			return ClaimResult{Mailbox: mailbox, Quota: quota}, nil
		}
	}
	return ClaimResult{}, notFound("mailbox not claimed")
}

// ListMailboxes returns all of the owner's mailboxes ordered primary first
// then created_at, id, together with the derived quota.
func (s *Service) ListMailboxes(ctx context.Context, subjectID string) (MailboxList, error) {
	quota, mailboxes, err := s.snapshot(ctx, subjectID)
	if err != nil {
		return MailboxList{}, err
	}
	if mailboxes == nil {
		mailboxes = []Mailbox{}
	}
	return MailboxList{Mailboxes: mailboxes, Quota: quota}, nil
}

// decorateMailboxStatus returns mailbox with its current derived status from
// its owner's snapshot.
func (s *Service) decorateMailboxStatus(ctx context.Context, mailbox Mailbox) (Mailbox, error) {
	_, mailboxes, err := s.snapshot(ctx, mailbox.OwnerAccountID)
	if err != nil {
		return Mailbox{}, err
	}
	for _, candidate := range mailboxes {
		if candidate.ID == mailbox.ID {
			return candidate, nil
		}
	}
	return Mailbox{}, fmt.Errorf("mailbox: updated mailbox is not visible in the owner snapshot")
}

func parseRequiredMailboxID(raw string) (uuid.UUID, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return uuid.Nil, invalidArgument("mailbox_id", "mailbox_id is required")
	}
	mailboxID, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, invalidArgument("mailbox_id", "invalid mailbox_id")
	}
	return mailboxID, nil
}

// AssignMailboxOrganization sets the single owning organization for one of the
// owner's mailboxes. The BFF has already verified that the acting owner is an
// active member of orgID; this service enforces mailbox ownership by scoping the
// update to the resolved owner. Assigning the same organization again is
// idempotent.
func (s *Service) AssignMailboxOrganization(ctx context.Context, subjectID, rawMailboxID, rawOrgID string) (Mailbox, error) {
	owner, err := s.resolveOwner(ctx, subjectID)
	if err != nil {
		return Mailbox{}, err
	}
	mailboxID, err := parseRequiredMailboxID(rawMailboxID)
	if err != nil {
		return Mailbox{}, err
	}
	orgID := strings.TrimSpace(rawOrgID)
	if !ValidOrganizationID(orgID) {
		return Mailbox{}, invalidArgument("org_id", "invalid organization id")
	}
	updated, found, err := s.store.SetMailboxOrganization(ctx, owner.AccountID, mailboxID, orgID)
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: assign mailbox organization: %w", err)
	}
	if !found {
		return Mailbox{}, notFound("mailbox not found")
	}
	return s.decorateMailboxStatus(ctx, updated)
}

// RemoveMailboxOrganization clears the owning organization of one of the
// owner's mailboxes. Removal is owner-only and idempotent; the owner may unshare
// even after leaving the organization.
func (s *Service) RemoveMailboxOrganization(ctx context.Context, subjectID, rawMailboxID string) (Mailbox, error) {
	owner, err := s.resolveOwner(ctx, subjectID)
	if err != nil {
		return Mailbox{}, err
	}
	mailboxID, err := parseRequiredMailboxID(rawMailboxID)
	if err != nil {
		return Mailbox{}, err
	}
	updated, found, err := s.store.SetMailboxOrganization(ctx, owner.AccountID, mailboxID, "")
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: remove mailbox organization: %w", err)
	}
	if !found {
		return Mailbox{}, notFound("mailbox not found")
	}
	return s.decorateMailboxStatus(ctx, updated)
}

// ListOrganizationMailboxes returns every mailbox assigned to orgID together
// with each mailbox's derived status. The caller/BFF is responsible for having
// verified that the requester is an active member of the organization.
func (s *Service) ListOrganizationMailboxes(ctx context.Context, rawOrgID string) ([]Mailbox, error) {
	orgID := strings.TrimSpace(rawOrgID)
	if !ValidOrganizationID(orgID) {
		return nil, invalidArgument("org_id", "invalid organization id")
	}
	mailboxes, err := s.store.ListMailboxesByOrganization(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("mailbox: list organization mailboxes: %w", err)
	}
	if mailboxes == nil {
		mailboxes = []Mailbox{}
	}
	// Status is derived per owner from that owner's quota and retention order;
	// load each owner's snapshot once.
	statuses := make(map[string]map[uuid.UUID]string)
	for i := range mailboxes {
		ownerID := mailboxes[i].OwnerAccountID
		byMailbox, loaded := statuses[ownerID]
		if !loaded {
			_, owned, err := s.snapshot(ctx, ownerID)
			if err != nil {
				return nil, err
			}
			byMailbox = make(map[uuid.UUID]string, len(owned))
			for _, candidate := range owned {
				byMailbox[candidate.ID] = candidate.Status
			}
			statuses[ownerID] = byMailbox
		}
		if status, ok := byMailbox[mailboxes[i].ID]; ok {
			mailboxes[i].Status = status
		}
	}
	sortMailboxes(mailboxes)
	return mailboxes, nil
}

func (s *Service) resolveOrganizationMailbox(ctx context.Context, orgID, rawMailboxID string) (Mailbox, error) {
	rawMailboxID = strings.TrimSpace(rawMailboxID)
	if rawMailboxID == "" {
		return Mailbox{}, invalidArgument("mailbox_id", "mailbox_id is required")
	}
	mailboxID, err := uuid.Parse(rawMailboxID)
	if err != nil {
		return Mailbox{}, notFound("mailbox not found")
	}
	mailbox, found, err := s.store.GetMailboxByOrganizationAndID(ctx, orgID, mailboxID)
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: load organization mailbox: %w", err)
	}
	if !found {
		return Mailbox{}, notFound("mailbox not found")
	}
	return mailbox, nil
}

func parseInboxPaging(query InboxQuery) (int, int64, bool, error) {
	limit := defaultInboxLimit
	if query.Limit != "" {
		n, err := strconv.Atoi(query.Limit)
		if err != nil || n < 1 || n > maxInboxLimit {
			return 0, 0, false, invalidArgument("limit", "limit must be an integer between 1 and 50")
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
			return 0, 0, false, invalidArgument("unread_only", "unread_only must be true or false")
		}
	}
	var beforeSeq int64
	if query.Cursor != "" {
		seq, err := decodeCursor(query.Cursor)
		if err != nil {
			return 0, 0, false, invalidArgument("cursor", "invalid cursor")
		}
		beforeSeq = seq
	}
	return limit, beforeSeq, unreadOnly, nil
}

// ListOrganizationInbox returns a read-only inbox page for a mailbox assigned
// to orgID. The mailbox must belong to that organization; anything else is
// indistinguishable from missing.
func (s *Service) ListOrganizationInbox(ctx context.Context, rawOrgID, rawMailboxID string, query InboxQuery) (InboxPage, error) {
	orgID := strings.TrimSpace(rawOrgID)
	if !ValidOrganizationID(orgID) {
		return InboxPage{}, invalidArgument("org_id", "invalid organization id")
	}
	limit, beforeSeq, unreadOnly, err := parseInboxPaging(query)
	if err != nil {
		return InboxPage{}, err
	}
	mailbox, err := s.resolveOrganizationMailbox(ctx, orgID, rawMailboxID)
	if err != nil {
		return InboxPage{}, err
	}
	if beforeSeq > 0 {
		exists, err := s.store.MessageSeqExists(ctx, mailbox.ID, beforeSeq)
		if err != nil {
			return InboxPage{}, fmt.Errorf("mailbox: validate cursor: %w", err)
		}
		if !exists {
			return InboxPage{}, invalidArgument("cursor", "invalid cursor")
		}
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

// GetOrganizationMessage reads one message from a mailbox assigned to orgID
// without changing its read state, for read-only organization-member
// visibility. Unknown, foreign-org, other-mailbox and malformed ids all return
// the same NOT_FOUND message-not-found error.
func (s *Service) GetOrganizationMessage(ctx context.Context, rawOrgID, rawMailboxID, rawMessageID string) (Message, error) {
	orgID := strings.TrimSpace(rawOrgID)
	if !ValidOrganizationID(orgID) {
		return Message{}, invalidArgument("org_id", "invalid organization id")
	}
	mailbox, err := s.resolveOrganizationMailbox(ctx, orgID, rawMailboxID)
	if err != nil {
		var domainErr *Error
		if errors.As(err, &domainErr) && domainErr.Code == CodeNotFound {
			return Message{}, notFound("message not found")
		}
		return Message{}, err
	}
	messageID, ok := ParseMessageID(rawMessageID)
	if !ok {
		return Message{}, notFound("message not found")
	}
	message, found, err := s.store.GetMessage(ctx, mailbox.ID, messageID)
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

// GetQuota returns the derived quota for the subject's mailbox owner.
func (s *Service) GetQuota(ctx context.Context, subjectID string) (Quota, error) {
	quota, _, err := s.snapshot(ctx, subjectID)
	if err != nil {
		return Quota{}, err
	}
	return quota, nil
}

// resolveOwnerMailbox resolves an optional mailbox id to a mailbox owned by the
// resolved owner. When rawMailboxID is empty it returns the primary mailbox.
// The notFoundMessage is used for every failure so foreign mailbox ids cannot
// be probed. When byID is true (message reads) malformed ids are also 404;
// otherwise (inbox listing) they are INVALID_ARGUMENT.
func (s *Service) resolveOwnerMailbox(ctx context.Context, ownerAccountID, rawMailboxID string, byID bool, notFoundMessage string) (Mailbox, error) {
	rawMailboxID = strings.TrimSpace(rawMailboxID)
	if rawMailboxID == "" {
		mailbox, found, err := s.store.GetMailboxByOwner(ctx, ownerAccountID)
		if err != nil {
			return Mailbox{}, fmt.Errorf("mailbox: load primary mailbox: %w", err)
		}
		if !found {
			return Mailbox{}, notFound(notFoundMessage)
		}
		return mailbox, nil
	}
	mailboxID, err := uuid.Parse(rawMailboxID)
	if err != nil {
		if byID {
			return Mailbox{}, notFound(notFoundMessage)
		}
		return Mailbox{}, invalidArgument("mailbox_id", "invalid mailbox_id")
	}
	mailbox, found, err := s.store.GetMailboxByOwnerAndID(ctx, ownerAccountID, mailboxID)
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: load mailbox: %w", err)
	}
	if !found {
		return Mailbox{}, notFound(notFoundMessage)
	}
	return mailbox, nil
}

// ListInbox validates list options and returns the newest-first page for the
// selected mailbox (default: primary). Cursors encode seq:<mail_seq> and are
// bound to the selected mailbox: a cursor whose sequence does not belong to
// that mailbox is INVALID_ARGUMENT.
func (s *Service) ListInbox(ctx context.Context, subjectID string, query InboxQuery) (InboxPage, error) {
	owner, err := s.resolveOwner(ctx, subjectID)
	if err != nil {
		return InboxPage{}, err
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

	notFoundMessage := "mailbox not claimed"
	if strings.TrimSpace(query.MailboxID) != "" {
		notFoundMessage = "mailbox not found"
	}
	mailbox, err := s.resolveOwnerMailbox(ctx, owner.AccountID, query.MailboxID, false, notFoundMessage)
	if err != nil {
		return InboxPage{}, err
	}

	if beforeSeq > 0 {
		exists, err := s.store.MessageSeqExists(ctx, mailbox.ID, beforeSeq)
		if err != nil {
			return InboxPage{}, fmt.Errorf("mailbox: validate cursor: %w", err)
		}
		if !exists {
			return InboxPage{}, invalidArgument("cursor", "invalid cursor")
		}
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

// GetMessage reads one message belonging to the selected mailbox (default:
// primary) and marks it read atomically. Unknown, malformed, foreign mailbox
// and other-mailbox message ids all return the same NOT_FOUND error.
func (s *Service) GetMessage(ctx context.Context, subjectID, rawID, rawMailboxID string) (Message, error) {
	owner, err := s.resolveOwner(ctx, subjectID)
	if err != nil {
		return Message{}, err
	}
	messageID, ok := ParseMessageID(rawID)
	if !ok {
		return Message{}, notFound("message not found")
	}
	mailbox, err := s.resolveOwnerMailbox(ctx, owner.AccountID, rawMailboxID, true, "message not found")
	if err != nil {
		return Message{}, err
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

// Inbound parses raw RFC 822 bytes and delivers them to every mailbox whose
// full address appears in To/Cc, including read_only mailboxes so their history
// is preserved (over-quota addresses keep receiving and retaining mail while
// staying read-only for access). Addresses are resolved from the database
// regardless of the current allowed-domain list so disabling a claim domain
// never drops mail for existing addresses. Unknown and external addresses are
// counted as ignored and never echoed.
func (s *Service) Inbound(ctx context.Context, raw []byte) (InboundResult, error) {
	parsed, err := mailmessage.Parse(raw)
	if err != nil {
		return InboundResult{}, invalidArgument("", "unable to parse message headers")
	}

	seen := make(map[string]struct{}, len(parsed.To)+len(parsed.Cc))
	var addresses []string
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
			addresses = append(addresses, normalized)
		}
	}

	result := InboundResult{Ignored: ignored}
	if len(addresses) == 0 {
		return result, nil
	}
	found, err := s.store.MailboxesByAddresses(ctx, addresses)
	if err != nil {
		return InboundResult{}, fmt.Errorf("mailbox: resolve recipient mailboxes: %w", err)
	}

	mailboxIDs := make([]uuid.UUID, 0, len(addresses))
	delivered := make(map[uuid.UUID]struct{}, len(addresses))
	for _, address := range addresses {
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

// sortMailboxes orders mailboxes by retention/listing order: primary first,
// then created_at ascending, then id ascending.
func sortMailboxes(mailboxes []Mailbox) {
	sort.SliceStable(mailboxes, func(i, j int) bool {
		if mailboxes[i].IsPrimary != mailboxes[j].IsPrimary {
			return mailboxes[i].IsPrimary
		}
		if !mailboxes[i].CreatedAt.Equal(mailboxes[j].CreatedAt) {
			return mailboxes[i].CreatedAt.Before(mailboxes[j].CreatedAt)
		}
		return mailboxes[i].ID.String() < mailboxes[j].ID.String()
	})
}
