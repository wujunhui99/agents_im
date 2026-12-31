package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrOwnerPlanIdempotencyConflict is returned by the store when the unique
// idempotency_key belongs to a different owner row.
var ErrOwnerPlanIdempotencyConflict = errors.New("owner plan idempotency key conflict")

// validateOwnerPlanRequest normalizes and validates the raw owner-plan request.
// Prices, plan tiers and subscription state are owned by service/subscription;
// mailbox only enforces the shape, seat range and validity window.
func validateOwnerPlanRequest(req OwnerPlanRequest) (OwnerPlanEntitlement, error) {
	ownerAccountID := strings.TrimSpace(req.OwnerAccountID)
	if !ValidHumanAccountID(ownerAccountID) {
		return OwnerPlanEntitlement{}, invalidArgument("owner_account_id", "invalid owner_account_id")
	}
	subscriptionID := strings.TrimSpace(req.SubscriptionID)
	if subscriptionID == "" {
		return OwnerPlanEntitlement{}, invalidArgument("subscription_id", "subscription_id is required")
	}
	if req.MailboxSeats == nil {
		return OwnerPlanEntitlement{}, invalidArgument("mailbox_seats", "mailbox_seats is required")
	}
	seats := *req.MailboxSeats
	if seats < 0 || seats > OwnerPlanMaxSeats {
		return OwnerPlanEntitlement{}, invalidArgument("mailbox_seats", fmt.Sprintf("mailbox_seats must be between 0 and %d", OwnerPlanMaxSeats))
	}
	status := strings.TrimSpace(req.Status)
	if status != OwnerPlanStatusActive && status != OwnerPlanStatusRevoked {
		return OwnerPlanEntitlement{}, invalidArgument("status", "status must be active or revoked")
	}
	startsAt, err := parseGrantTime(req.StartsAt)
	if err != nil {
		return OwnerPlanEntitlement{}, invalidArgument("starts_at", "starts_at must be a valid RFC3339 timestamp")
	}
	expiresAt, err := parseGrantTime(req.ExpiresAt)
	if err != nil {
		return OwnerPlanEntitlement{}, invalidArgument("expires_at", "expires_at must be a valid RFC3339 timestamp")
	}
	if !expiresAt.After(startsAt) {
		return OwnerPlanEntitlement{}, invalidArgument("expires_at", "expires_at must be after starts_at")
	}
	idempotencyKey := strings.TrimSpace(req.IdempotencyKey)
	if idempotencyKey == "" {
		return OwnerPlanEntitlement{}, invalidArgument("idempotency_key", "idempotency_key is required")
	}
	return OwnerPlanEntitlement{
		OwnerAccountID: ownerAccountID,
		SubscriptionID: subscriptionID,
		MailboxSeats:   seats,
		Status:         status,
		StartsAt:       startsAt.UTC(),
		ExpiresAt:      expiresAt.UTC(),
		IdempotencyKey: idempotencyKey,
	}, nil
}

// sameOwnerPlanPayload reports whether an existing entitlement carries the same
// payload as the requested one. It distinguishes an idempotent retry from a
// conflicting reuse of an idempotency key.
func sameOwnerPlanPayload(existing, requested OwnerPlanEntitlement) bool {
	return existing.OwnerAccountID == requested.OwnerAccountID &&
		existing.SubscriptionID == requested.SubscriptionID &&
		existing.MailboxSeats == requested.MailboxSeats &&
		existing.Status == requested.Status &&
		existing.StartsAt.Equal(requested.StartsAt) &&
		existing.ExpiresAt.Equal(requested.ExpiresAt)
}

func ownerPlanView(entitlement OwnerPlanEntitlement, publicOwnerAccountID string) OwnerPlanEntitlementView {
	return OwnerPlanEntitlementView{
		OwnerAccountID: publicOwnerAccountID,
		SubscriptionID: entitlement.SubscriptionID,
		MailboxSeats:   entitlement.MailboxSeats,
		Status:         entitlement.Status,
		StartsAt:       entitlement.StartsAt,
		ExpiresAt:      entitlement.ExpiresAt,
		IdempotencyKey: entitlement.IdempotencyKey,
		UpdatedAt:      entitlement.UpdatedAt,
	}
}

// UpsertOwnerPlan validates and records the owner's mailbox-seat entitlement
// from service/subscription. It resolves the public hum_... owner id to the
// internal account id and upserts the single row for that owner. Retrying the
// same idempotency_key with the same payload returns the stored entitlement;
// reusing that key with a different owner or payload is a conflict and never
// adds seats twice.
func (s *Service) UpsertOwnerPlan(ctx context.Context, req OwnerPlanRequest) (OwnerPlanResult, error) {
	candidate, err := validateOwnerPlanRequest(req)
	if err != nil {
		return OwnerPlanResult{}, err
	}
	publicOwnerAccountID := candidate.OwnerAccountID
	internalOwnerAccountID, found, err := s.store.ResolveHumanAccountID(ctx, publicOwnerAccountID)
	if err != nil {
		return OwnerPlanResult{}, fmt.Errorf("mailbox: resolve owner account: %w", err)
	}
	if !found {
		return OwnerPlanResult{}, notFound("owner account not found")
	}
	candidate.OwnerAccountID = internalOwnerAccountID

	existing, found, err := s.store.GetOwnerPlanEntitlementByIdempotencyKey(ctx, candidate.IdempotencyKey)
	if err != nil {
		return OwnerPlanResult{}, fmt.Errorf("mailbox: load owner plan by idempotency key: %w", err)
	}
	if found {
		if !sameOwnerPlanPayload(existing, candidate) {
			return OwnerPlanResult{}, alreadyExists("idempotency_key", "owner plan conflicts with an existing entitlement for this idempotency key")
		}
		return OwnerPlanResult{Entitlement: ownerPlanView(existing, publicOwnerAccountID)}, nil
	}

	saved, err := s.store.UpsertOwnerPlanEntitlement(ctx, candidate)
	if err != nil {
		if errors.Is(err, ErrOwnerPlanIdempotencyConflict) {
			// A concurrent writer may have inserted the same key with the same
			// payload; resolve that as an idempotent success, otherwise conflict.
			existing, found, loadErr := s.store.GetOwnerPlanEntitlementByIdempotencyKey(ctx, candidate.IdempotencyKey)
			if loadErr != nil {
				return OwnerPlanResult{}, fmt.Errorf("mailbox: load owner plan by idempotency key: %w", loadErr)
			}
			if found && sameOwnerPlanPayload(existing, candidate) {
				return OwnerPlanResult{Entitlement: ownerPlanView(existing, publicOwnerAccountID)}, nil
			}
			return OwnerPlanResult{}, alreadyExists("idempotency_key", "owner plan conflicts with an existing entitlement for this idempotency key")
		}
		return OwnerPlanResult{}, fmt.Errorf("mailbox: upsert owner plan: %w", err)
	}
	return OwnerPlanResult{Entitlement: ownerPlanView(saved, publicOwnerAccountID)}, nil
}

// GetOwnerPlanQuota returns the owner's active plan seats and owner-wide
// mailbox usage. Base quantity is the sum of every owned Agent's base
// capacity (stored base_quantity or the service's default free quota for an
// Agent without a subject row); purchased quantity is active per-Agent grants
// plus the owner's effective plan seats; service capacity is their sum.
// Mailboxes beyond that capacity are read_only and counted in over_quota.
func (s *Service) GetOwnerPlanQuota(ctx context.Context, rawOwnerAccountID string) (OwnerPlanQuota, error) {
	publicOwnerAccountID := strings.TrimSpace(rawOwnerAccountID)
	if !ValidHumanAccountID(publicOwnerAccountID) {
		return OwnerPlanQuota{}, invalidArgument("owner_account_id", "invalid owner_account_id")
	}
	internalOwnerAccountID, found, err := s.store.ResolveHumanAccountID(ctx, publicOwnerAccountID)
	if err != nil {
		return OwnerPlanQuota{}, fmt.Errorf("mailbox: resolve owner account: %w", err)
	}
	if !found {
		return OwnerPlanQuota{}, notFound("owner account not found")
	}
	state, err := s.store.LoadOwnerQuotaState(ctx, internalOwnerAccountID)
	if err != nil {
		return OwnerPlanQuota{}, fmt.Errorf("mailbox: load owner quota state: %w", err)
	}
	now := s.now()
	planSeats := effectiveOwnerPlanSeats(state.Plan, state.HasPlan, now)
	planStatus := "none"
	var planExpiresAt time.Time
	if state.HasPlan {
		planExpiresAt = state.Plan.ExpiresAt
		switch {
		case state.Plan.Status != OwnerPlanStatusActive:
			planStatus = state.Plan.Status
		case now.Before(state.Plan.StartsAt):
			planStatus = "pending"
		case !now.Before(state.Plan.ExpiresAt):
			planStatus = "expired"
		default:
			planStatus = OwnerPlanStatusActive
		}
	}
	baseQuantity, grantPurchased, _ := ownerQuotaTotals(state, s.freeQuota, now)
	purchased := grantPurchased + planSeats
	serviceCapacity := baseQuantity + purchased
	used := len(state.Mailboxes)
	return OwnerPlanQuota{
		OwnerAccountID:    publicOwnerAccountID,
		PlanSeats:         planSeats,
		PlanStatus:        planStatus,
		PlanExpiresAt:     planExpiresAt,
		BaseQuantity:      baseQuantity,
		PurchasedQuantity: purchased,
		UsedQuantity:      used,
		ServiceCapacity:   serviceCapacity,
		AvailableQuantity: max(0, serviceCapacity-used),
		OverQuota:         max(0, used-serviceCapacity),
	}, nil
}

// effectiveOwnerPlanSeats returns the seats contributed by an owner plan row:
// only active rows inside [starts_at, expires_at) contribute capacity.
func effectiveOwnerPlanSeats(plan OwnerPlanEntitlement, hasPlan bool, now time.Time) int {
	if !hasPlan || plan.Status != OwnerPlanStatusActive {
		return 0
	}
	if now.Before(plan.StartsAt) || !now.Before(plan.ExpiresAt) {
		return 0
	}
	if plan.MailboxSeats < 0 {
		return 0
	}
	return plan.MailboxSeats
}

// ownerAgentSet returns the deterministic set of all owned Agent ids present
// in the owner state.
func ownerAgentSet(state OwnerQuotaState) []string {
	set := make(map[string]struct{}, len(state.AgentIDs)+len(state.Subjects)+len(state.Grants))
	add := func(agentID string) {
		if agentID != "" {
			set[agentID] = struct{}{}
		}
	}
	for _, agentID := range state.AgentIDs {
		add(agentID)
	}
	for agentID := range state.Subjects {
		add(agentID)
	}
	for agentID := range state.Grants {
		add(agentID)
	}
	for _, mailbox := range state.Mailboxes {
		add(mailbox.AgentID)
	}
	ids := make([]string, 0, len(set))
	for agentID := range set {
		ids = append(ids, agentID)
	}
	sort.Strings(ids)
	return ids
}

func ownerAgentBase(state OwnerQuotaState, agentID string, fallbackBase int) int {
	if subject, ok := state.Subjects[agentID]; ok && subject.BaseQuantity > 0 {
		return subject.BaseQuantity
	}
	return fallbackBase
}

// ownerAllocation is the owner-wide derived allocation for one point in time.
type ownerAllocation struct {
	planSeats            int
	dedicatedByAgent     map[string]int
	planAllocatedByAgent map[string]int
	statusByMailbox      map[uuid.UUID]string
}

// computeOwnerAllocation derives every mailbox status for one owner:
//   - per owned Agent, the first base_quantity + active Agent grants mailboxes
//     (primary first, then created_at, id) stay active;
//   - all overflow mailboxes across the owner's owned Agents are ordered
//     globally by (created_at, id) and the first N = effective plan seats are
//     active, the rest read_only.
//
// With no effective plan (N = 0) this is identical to the historical per-Agent
// derivation.
func computeOwnerAllocation(state OwnerQuotaState, fallbackBase int, now time.Time) ownerAllocation {
	agentIDs := ownerAgentSet(state)
	allocation := ownerAllocation{
		planSeats:            effectiveOwnerPlanSeats(state.Plan, state.HasPlan, now),
		dedicatedByAgent:     make(map[string]int, len(agentIDs)),
		planAllocatedByAgent: make(map[string]int, len(agentIDs)),
		statusByMailbox:      make(map[uuid.UUID]string, len(state.Mailboxes)),
	}
	byAgent := make(map[string][]Mailbox, len(agentIDs))
	for _, mailbox := range state.Mailboxes {
		byAgent[mailbox.AgentID] = append(byAgent[mailbox.AgentID], mailbox)
	}
	overflow := make([]Mailbox, 0)
	for _, agentID := range agentIDs {
		base := ownerAgentBase(state, agentID, fallbackBase)
		dedicated := base + activeGrantQuantity(state.Grants[agentID], now)
		if dedicated < 0 {
			dedicated = 0
		}
		allocation.dedicatedByAgent[agentID] = dedicated
		agentMailboxes := byAgent[agentID]
		sortMailboxes(agentMailboxes)
		for i := range agentMailboxes {
			if i < dedicated {
				allocation.statusByMailbox[agentMailboxes[i].ID] = MailboxStatusActive
				continue
			}
			allocation.statusByMailbox[agentMailboxes[i].ID] = MailboxStatusReadOnly
			overflow = append(overflow, agentMailboxes[i])
		}
	}
	sort.SliceStable(overflow, func(i, j int) bool {
		if !overflow[i].CreatedAt.Equal(overflow[j].CreatedAt) {
			return overflow[i].CreatedAt.Before(overflow[j].CreatedAt)
		}
		return overflow[i].ID.String() < overflow[j].ID.String()
	})
	for i := range overflow {
		if i < allocation.planSeats {
			allocation.statusByMailbox[overflow[i].ID] = MailboxStatusActive
			allocation.planAllocatedByAgent[overflow[i].AgentID]++
		} else {
			allocation.statusByMailbox[overflow[i].ID] = MailboxStatusReadOnly
		}
	}
	return allocation
}

// ownerQuotaTotals returns the owner-wide base quantity, active per-Agent grant
// quantity and effective plan seats.
func ownerQuotaTotals(state OwnerQuotaState, fallbackBase int, now time.Time) (baseQuantity, grantPurchased, planSeats int) {
	for _, agentID := range ownerAgentSet(state) {
		baseQuantity += ownerAgentBase(state, agentID, fallbackBase)
		grantPurchased += activeGrantQuantity(state.Grants[agentID], now)
	}
	planSeats = effectiveOwnerPlanSeats(state.Plan, state.HasPlan, now)
	return baseQuantity, grantPurchased, planSeats
}

// snapshotFromState derives one Agent's quota and ordered mailboxes with
// statuses from the owner-wide state. The Agent's own base/grants remain
// primary capacity; plan seats allocated to this Agent's overflow mailboxes
// are reported in purchased_quantity / owner_plan_allocated so statuses and
// quota numbers stay consistent.
func (s *Service) snapshotFromState(state OwnerQuotaState, agentID string, now time.Time) (Quota, []Mailbox) {
	allocation := computeOwnerAllocation(state, s.freeQuota, now)
	base := s.freeQuota
	if subject, ok := state.Subjects[agentID]; ok {
		base = subject.BaseQuantity
	}
	grants := state.Grants[agentID]
	mailboxes := make([]Mailbox, 0)
	for _, mailbox := range state.Mailboxes {
		if mailbox.AgentID == agentID {
			mailboxes = append(mailboxes, mailbox)
		}
	}
	sortMailboxes(mailboxes)
	planAllocated := allocation.planAllocatedByAgent[agentID]
	quota := buildQuota(base, grants, len(mailboxes), now, allocation.planSeats, planAllocated)
	for i := range mailboxes {
		if status, ok := allocation.statusByMailbox[mailboxes[i].ID]; ok {
			mailboxes[i].Status = status
			continue
		}
		if i < quota.ServiceCapacity {
			mailboxes[i].Status = MailboxStatusActive
		} else {
			mailboxes[i].Status = MailboxStatusReadOnly
		}
	}
	return quota, mailboxes
}
