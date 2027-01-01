package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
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

// GetOwnerPlanQuota returns the human owner's active plan seats and owner-wide
// mailbox usage. Base quantity is the owner's stored base quantity (or the free
// pool default); purchased quantity is active owner grants plus the owner's
// effective plan seats; service capacity is their sum. Mailboxes beyond that
// capacity are read_only and counted in over_quota.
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
	now := s.now()
	subject, found, err := s.store.GetQuotaSubject(ctx, internalOwnerAccountID)
	if err != nil {
		return OwnerPlanQuota{}, fmt.Errorf("mailbox: load owner quota subject: %w", err)
	}
	baseQuantity := ownerFreePoolLimit
	if found {
		baseQuantity = subject.BaseQuantity
	}
	grants, err := s.store.ListQuotaGrants(ctx, internalOwnerAccountID)
	if err != nil {
		return OwnerPlanQuota{}, fmt.Errorf("mailbox: list owner quota grants: %w", err)
	}
	mailboxes, err := s.store.ListMailboxesByOwner(ctx, internalOwnerAccountID)
	if err != nil {
		return OwnerPlanQuota{}, fmt.Errorf("mailbox: list owner mailboxes: %w", err)
	}
	plan, hasPlan, err := s.store.GetOwnerPlanEntitlement(ctx, internalOwnerAccountID)
	if err != nil {
		return OwnerPlanQuota{}, fmt.Errorf("mailbox: load owner plan: %w", err)
	}
	planSeats := effectiveOwnerPlanSeats(plan, hasPlan, now)
	planStatus := "none"
	var planExpiresAt time.Time
	if hasPlan {
		planExpiresAt = plan.ExpiresAt
		switch {
		case plan.Status != OwnerPlanStatusActive:
			planStatus = plan.Status
		case now.Before(plan.StartsAt):
			planStatus = "pending"
		case !now.Before(plan.ExpiresAt):
			planStatus = "expired"
		default:
			planStatus = OwnerPlanStatusActive
		}
	}
	purchased := activeGrantQuantity(grants, now) + planSeats
	serviceCapacity := baseQuantity + purchased
	used := len(mailboxes)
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
