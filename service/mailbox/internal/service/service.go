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
	ListMailboxesByAgent(ctx context.Context, agentID string) ([]Mailbox, error)
	// ListMailboxesByOwner returns every mailbox of every Agent owned by the
	// human owner (read-only join to public.accounts/agent_owners). It is used
	// to enforce the owner-level free pool inside the locked claim transaction.
	ListMailboxesByOwner(ctx context.Context, ownerAccountID string) ([]Mailbox, error)
	GetMailboxByAgentAndAddress(ctx context.Context, agentID, address string) (Mailbox, bool, error)
	GetMailboxByAddress(ctx context.Context, address string) (Mailbox, bool, error)
	ListQuotaGrants(ctx context.Context, agentID string) ([]QuotaGrant, error)
	InsertMailbox(ctx context.Context, mailbox Mailbox) (Mailbox, bool, error)
	// LoadOwnerQuotaState loads the owner plan entitlement and every owned
	// Agent's base/grants/mailboxes inside the claim transaction so quota and
	// status derivation use the same owner-wide allocation as read paths.
	LoadOwnerQuotaState(ctx context.Context, ownerAccountID string) (OwnerQuotaState, error)
}

// Store is the persistence port used by the use-case layer. Every message
// query is scoped by mailbox_id, and every mailbox lookup is scoped by the
// authenticated Agent except the global address lookup used for claims and
// inbound delivery.
type Store interface {
	Ping(ctx context.Context) error
	GetMailboxByAgent(ctx context.Context, agentID string) (Mailbox, bool, error)
	ListMailboxesByAgent(ctx context.Context, agentID string) ([]Mailbox, error)
	GetMailboxByID(ctx context.Context, agentID string, mailboxID uuid.UUID) (Mailbox, bool, error)
	MailboxesByAddresses(ctx context.Context, addresses []string) (map[string]Mailbox, error)
	// Organization sharing (issue #716). ListMailboxesByOrganization and
	// GetMailboxByOrganizationAndID are called only by the BFF after it has
	// verified the caller's organization membership; SetMailboxOrganization is
	// scoped by the owning Agent.
	ListMailboxesByOrganization(ctx context.Context, orgID string) ([]Mailbox, error)
	GetMailboxByOrganizationAndID(ctx context.Context, orgID string, mailboxID uuid.UUID) (Mailbox, bool, error)
	SetMailboxOrganization(ctx context.Context, agentID string, mailboxID uuid.UUID, orgID string) (Mailbox, bool, error)
	ClaimMailbox(ctx context.Context, agentID string, legacyBaseQuantity, ownedBaseQuantity int, fn func(ctx context.Context, tx QuotaTx, subject QuotaSubject, ownerAccountID string) error) error
	GetQuotaSubject(ctx context.Context, agentID string) (QuotaSubject, bool, error)
	EnsureQuotaSubject(ctx context.Context, agentID string, legacyBaseQuantity, ownedBaseQuantity int) (QuotaSubject, error)
	ListQuotaGrants(ctx context.Context, agentID string) ([]QuotaGrant, error)
	GetQuotaGrantByIdempotencyKey(ctx context.Context, key string) (QuotaGrant, bool, error)
	GetQuotaGrantByOrderLine(ctx context.Context, source, orderID, orderLineID string) (QuotaGrant, bool, error)
	InsertQuotaGrant(ctx context.Context, grant QuotaGrant) (QuotaGrant, bool, error)
	// Owner resolution and owner-plan entitlements (issue #767).
	GetAgentOwner(ctx context.Context, agentID string) (string, error)
	ResolveHumanAccountID(ctx context.Context, publicID string) (string, bool, error)
	GetOwnerPlanEntitlement(ctx context.Context, ownerAccountID string) (OwnerPlanEntitlement, bool, error)
	GetOwnerPlanEntitlementByIdempotencyKey(ctx context.Context, key string) (OwnerPlanEntitlement, bool, error)
	UpsertOwnerPlanEntitlement(ctx context.Context, entitlement OwnerPlanEntitlement) (OwnerPlanEntitlement, error)
	LoadOwnerQuotaState(ctx context.Context, ownerAccountID string) (OwnerQuotaState, error)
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
// suffix up to base). Owned Agents use the user-level free pool fixed by
// option A: 1 free mailbox per owned Agent, at most 3 free total per owner,
// one per free suffix, agtim.io paid-only; see quota.go.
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

// Claim validates a prefix/domain and claims an additional mailbox for agentID.
// Claiming the same full address again is idempotent and does not consume
// capacity. An address owned by another Agent is ALREADY_EXISTS. A new address
// requires current claim capacity (base + active grants), otherwise
// QUOTA_EXCEEDED. The quota_subject row is locked for the duration so
// concurrent claims cannot exceed capacity; the address unique constraint is
// the final arbiter.
func (s *Service) Claim(ctx context.Context, agentID, rawPrefix, rawDomain string) (ClaimResult, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return ClaimResult{}, invalidArgument("agent_id", "invalid agent id")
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

	var result ClaimResult
	err = s.store.ClaimMailbox(ctx, agentID, s.freeQuota, ownedAgentFreeQuota, func(ctx context.Context, tx QuotaTx, subject QuotaSubject, ownerAccountID string) error {
		loadOwnerState := func() (OwnerQuotaState, error) {
			state, err := tx.LoadOwnerQuotaState(ctx, ownerAccountID)
			if err != nil {
				return OwnerQuotaState{}, fmt.Errorf("mailbox: load owner quota state: %w", err)
			}
			return state, nil
		}
		existing, found, err := tx.GetMailboxByAgentAndAddress(ctx, agentID, address)
		if err != nil {
			return fmt.Errorf("mailbox: load mailbox by address: %w", err)
		}
		if found {
			if ownerAccountID != "" {
				state, err := loadOwnerState()
				if err != nil {
					return err
				}
				quota, mailboxes := s.snapshotFromState(state, agentID, now)
				for i := range mailboxes {
					if mailboxes[i].ID == existing.ID {
						existing = mailboxes[i]
						break
					}
				}
				result = ClaimResult{Mailbox: existing, Quota: quota}
				return nil
			}
			mailboxes, err := tx.ListMailboxesByAgent(ctx, agentID)
			if err != nil {
				return fmt.Errorf("mailbox: list agent mailboxes: %w", err)
			}
			grants, err := tx.ListQuotaGrants(ctx, agentID)
			if err != nil {
				return fmt.Errorf("mailbox: list quota grants: %w", err)
			}
			sortMailboxes(mailboxes)
			quota := buildQuota(subject.BaseQuantity, grants, len(mailboxes), now, 0, 0)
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

		// The full address belongs to another Agent: report the address
		// conflict before checking this Agent's capacity.
		if other, taken, err := tx.GetMailboxByAddress(ctx, address); err != nil {
			return fmt.Errorf("mailbox: resolve address owner: %w", err)
		} else if taken && other.AgentID != agentID {
			return alreadyExists("prefix", "mailbox address is already claimed; choose a different prefix")
		}
		if !s.domainAllowed(domain) {
			return invalidArgument("domain", "domain is not allowed for new mailboxes")
		}

		mailboxes, err := tx.ListMailboxesByAgent(ctx, agentID)
		if err != nil {
			return fmt.Errorf("mailbox: list agent mailboxes: %w", err)
		}
		grants, err := tx.ListQuotaGrants(ctx, agentID)
		if err != nil {
			return fmt.Errorf("mailbox: list quota grants: %w", err)
		}
		sortMailboxes(mailboxes)
		var decision claimQuotaDecision
		if ownerAccountID != "" {
			state, err := loadOwnerState()
			if err != nil {
				return err
			}
			allocation := computeOwnerAllocation(state, s.freeQuota, now)
			ownerDedicatedCapacity := 0
			for _, capacity := range allocation.dedicatedByAgent {
				ownerDedicatedCapacity += capacity
			}
			decision = checkOwnedClaimQuota(subject.BaseQuantity, grants, mailboxes, state.Mailboxes, domain, now, allocation.planSeats, ownerDedicatedCapacity)
		} else {
			decision = checkLegacyClaimQuota(subject.BaseQuantity, grants, mailboxes, domain, now)
		}
		if !decision.allowed() {
			return claimQuotaError(decision, domain)
		}

		candidate := Mailbox{
			AgentID:   agentID,
			Address:   address,
			Prefix:    prefix,
			Domain:    domain,
			IsPrimary: len(mailboxes) == 0,
			IsFree:    decision == claimQuotaAllowedFree,
		}
		created, inserted, err := tx.InsertMailbox(ctx, candidate)
		if err != nil {
			return fmt.Errorf("mailbox: insert mailbox: %w", err)
		}
		if !inserted {
			// The address unique constraint rejected the insert: another Agent
			// won the race for this full address. Nothing is written.
			return alreadyExists("prefix", "mailbox address is already claimed; choose a different prefix")
		}
		if ownerAccountID != "" {
			state, err := loadOwnerState()
			if err != nil {
				return err
			}
			quota, updatedMailboxes := s.snapshotFromState(state, agentID, now)
			for i := range updatedMailboxes {
				if updatedMailboxes[i].ID == created.ID {
					created = updatedMailboxes[i]
					break
				}
			}
			result = ClaimResult{Mailbox: created, Quota: quota}
			return nil
		}
		mailboxes = append(mailboxes, created)
		sortMailboxes(mailboxes)
		quota := buildQuota(subject.BaseQuantity, grants, len(mailboxes), now, 0, 0)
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

// snapshot loads the derived quota and the Agent's ordered mailboxes with
// statuses assigned. It never creates a quota_subject row.
func (s *Service) snapshot(ctx context.Context, agentID string) (Quota, []Mailbox, error) {
	ownerAccountID, err := s.store.GetAgentOwner(ctx, agentID)
	if err != nil {
		return Quota{}, nil, fmt.Errorf("mailbox: resolve agent owner: %w", err)
	}
	if ownerAccountID != "" {
		state, err := s.store.LoadOwnerQuotaState(ctx, ownerAccountID)
		if err != nil {
			return Quota{}, nil, fmt.Errorf("mailbox: load owner quota state: %w", err)
		}
		quota, mailboxes := s.snapshotFromState(state, agentID, s.now())
		return quota, mailboxes, nil
	}
	subject, found, err := s.store.GetQuotaSubject(ctx, agentID)
	if err != nil {
		return Quota{}, nil, fmt.Errorf("mailbox: load quota subject: %w", err)
	}
	base := s.freeQuota
	if found {
		base = subject.BaseQuantity
	}
	grants, err := s.store.ListQuotaGrants(ctx, agentID)
	if err != nil {
		return Quota{}, nil, fmt.Errorf("mailbox: list quota grants: %w", err)
	}
	mailboxes, err := s.store.ListMailboxesByAgent(ctx, agentID)
	if err != nil {
		return Quota{}, nil, fmt.Errorf("mailbox: list agent mailboxes: %w", err)
	}
	sortMailboxes(mailboxes)
	quota := buildQuota(base, grants, len(mailboxes), s.now(), 0, 0)
	assignMailboxStatuses(mailboxes, quota.ServiceCapacity)
	return quota, mailboxes, nil
}

// GetMailbox returns the calling Agent's primary mailbox and quota.
func (s *Service) GetMailbox(ctx context.Context, agentID string) (ClaimResult, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return ClaimResult{}, invalidArgument("agent_id", "invalid agent id")
	}
	quota, mailboxes, err := s.snapshot(ctx, agentID)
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

// ListMailboxes returns all of the Agent's mailboxes ordered primary first
// then created_at, id, together with the derived quota.
func (s *Service) ListMailboxes(ctx context.Context, agentID string) (MailboxList, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return MailboxList{}, invalidArgument("agent_id", "invalid agent id")
	}
	quota, mailboxes, err := s.snapshot(ctx, agentID)
	if err != nil {
		return MailboxList{}, err
	}
	if mailboxes == nil {
		mailboxes = []Mailbox{}
	}
	return MailboxList{Mailboxes: mailboxes, Quota: quota}, nil
}

// decorateMailboxStatus returns mailbox with its current derived status (and
// org association) from the owner Agent's snapshot.
func (s *Service) decorateMailboxStatus(ctx context.Context, mailbox Mailbox) (Mailbox, error) {
	_, mailboxes, err := s.snapshot(ctx, mailbox.AgentID)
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

// AssignMailboxOrganization sets the single owning organization for one of
// agentID's mailboxes. The BFF has already verified that the acting owner is an
// active member of orgID; this service enforces mailbox ownership by scoping the
// update to agentID. Assigning the same organization again is idempotent.
func (s *Service) AssignMailboxOrganization(ctx context.Context, agentID, rawMailboxID, rawOrgID string) (Mailbox, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return Mailbox{}, invalidArgument("agent_id", "invalid agent id")
	}
	mailboxID, err := parseRequiredMailboxID(rawMailboxID)
	if err != nil {
		return Mailbox{}, err
	}
	orgID := strings.TrimSpace(rawOrgID)
	if !ValidOrganizationID(orgID) {
		return Mailbox{}, invalidArgument("org_id", "invalid organization id")
	}
	updated, found, err := s.store.SetMailboxOrganization(ctx, agentID, mailboxID, orgID)
	if err != nil {
		return Mailbox{}, fmt.Errorf("mailbox: assign mailbox organization: %w", err)
	}
	if !found {
		return Mailbox{}, notFound("mailbox not found")
	}
	return s.decorateMailboxStatus(ctx, updated)
}

// RemoveMailboxOrganization clears the owning organization of one of agentID's
// mailboxes. Removal is owner-only and idempotent; the owner may unshare even
// after leaving the organization.
func (s *Service) RemoveMailboxOrganization(ctx context.Context, agentID, rawMailboxID string) (Mailbox, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return Mailbox{}, invalidArgument("agent_id", "invalid agent id")
	}
	mailboxID, err := parseRequiredMailboxID(rawMailboxID)
	if err != nil {
		return Mailbox{}, err
	}
	updated, found, err := s.store.SetMailboxOrganization(ctx, agentID, mailboxID, "")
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
	// Status is derived per owning Agent from that Agent's quota and retention
	// order; load each Agent's snapshot once.
	statuses := make(map[string]map[uuid.UUID]string)
	for i := range mailboxes {
		agentID := mailboxes[i].AgentID
		byMailbox, loaded := statuses[agentID]
		if !loaded {
			_, owned, err := s.snapshot(ctx, agentID)
			if err != nil {
				return nil, err
			}
			byMailbox = make(map[uuid.UUID]string, len(owned))
			for _, candidate := range owned {
				byMailbox[candidate.ID] = candidate.Status
			}
			statuses[agentID] = byMailbox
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

// GetQuota returns the derived quota for the Agent.
func (s *Service) GetQuota(ctx context.Context, agentID string) (Quota, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return Quota{}, invalidArgument("agent_id", "invalid agent id")
	}
	quota, _, err := s.snapshot(ctx, agentID)
	if err != nil {
		return Quota{}, err
	}
	return quota, nil
}

// resolveAgentMailbox resolves an optional mailbox id to a mailbox owned by
// agentID. When rawMailboxID is empty it returns the primary mailbox. The
// notFoundMessage is used for every failure so foreign mailbox ids cannot be
// probed. When byID is true (message reads) malformed ids are also 404;
// otherwise (inbox listing) they are INVALID_ARGUMENT.
func (s *Service) resolveAgentMailbox(ctx context.Context, agentID, rawMailboxID string, byID bool, notFoundMessage string) (Mailbox, error) {
	rawMailboxID = strings.TrimSpace(rawMailboxID)
	if rawMailboxID == "" {
		mailbox, found, err := s.store.GetMailboxByAgent(ctx, agentID)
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
	mailbox, found, err := s.store.GetMailboxByID(ctx, agentID, mailboxID)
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

	notFoundMessage := "mailbox not claimed"
	if strings.TrimSpace(query.MailboxID) != "" {
		notFoundMessage = "mailbox not found"
	}
	mailbox, err := s.resolveAgentMailbox(ctx, agentID, query.MailboxID, false, notFoundMessage)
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
func (s *Service) GetMessage(ctx context.Context, agentID, rawID, rawMailboxID string) (Message, error) {
	agentID = strings.TrimSpace(agentID)
	if !ValidAgentID(agentID) {
		return Message{}, invalidArgument("agent_id", "invalid agent id")
	}
	messageID, ok := ParseMessageID(rawID)
	if !ok {
		return Message{}, notFound("message not found")
	}
	mailbox, err := s.resolveAgentMailbox(ctx, agentID, rawMailboxID, true, "message not found")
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
