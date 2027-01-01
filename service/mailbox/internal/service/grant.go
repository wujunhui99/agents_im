package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// validateGrantRequest normalizes and validates the raw grant request. Prices,
// payment status and minimum purchase quantity are owned by the payment
// service; mailbox only enforces the shape and positive quantity.
func validateGrantRequest(req GrantRequest) (QuotaGrant, error) {
	ownerAccountID := strings.TrimSpace(req.OwnerAccountID)
	agentID := strings.TrimSpace(req.AgentID)
	if ownerAccountID == "" && agentID == "" {
		return QuotaGrant{}, invalidArgument("owner_account_id", "owner_account_id or agent_id is required")
	}
	if ownerAccountID != "" && !ValidOwnerID(ownerAccountID) {
		return QuotaGrant{}, invalidArgument("owner_account_id", "invalid owner_account_id")
	}
	if agentID != "" && !ValidAgentID(agentID) {
		return QuotaGrant{}, invalidArgument("agent_id", "invalid agent id")
	}
	if req.Quantity <= 0 {
		return QuotaGrant{}, invalidArgument("quantity", "quantity must be a positive integer")
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		return QuotaGrant{}, invalidArgument("source", "source is required")
	}
	orderID := strings.TrimSpace(req.OrderID)
	if orderID == "" {
		return QuotaGrant{}, invalidArgument("order_id", "order_id is required")
	}
	orderLineID := strings.TrimSpace(req.OrderLineID)
	if orderLineID == "" {
		return QuotaGrant{}, invalidArgument("order_line_id", "order_line_id is required")
	}
	idempotencyKey := strings.TrimSpace(req.IdempotencyKey)
	if idempotencyKey == "" {
		return QuotaGrant{}, invalidArgument("idempotency_key", "idempotency_key is required")
	}
	buyerAccountID := strings.TrimSpace(req.BuyerAccountID)
	if buyerAccountID != "" && !ValidHumanAccountID(buyerAccountID) {
		return QuotaGrant{}, invalidArgument("buyer_account_id", "invalid buyer_account_id")
	}
	startsAt, err := parseGrantTime(req.StartsAt)
	if err != nil {
		return QuotaGrant{}, invalidArgument("starts_at", "starts_at must be a valid RFC3339 timestamp")
	}
	expiresAt, err := parseGrantTime(req.ExpiresAt)
	if err != nil {
		return QuotaGrant{}, invalidArgument("expires_at", "expires_at must be a valid RFC3339 timestamp")
	}
	if !expiresAt.After(startsAt) {
		return QuotaGrant{}, invalidArgument("expires_at", "expires_at must be after starts_at")
	}
	return QuotaGrant{
		GrantID:        uuid.New(),
		Quantity:       req.Quantity,
		Source:         source,
		OrderID:        orderID,
		OrderLineID:    orderLineID,
		BuyerAccountID: buyerAccountID,
		StartsAt:       startsAt.UTC(),
		ExpiresAt:      expiresAt.UTC(),
		IdempotencyKey: idempotencyKey,
	}, nil
}

func parseGrantTime(raw string) (time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	return time.Parse(time.RFC3339Nano, value)
}

// sameGrantPayload reports whether an existing grant carries the same payload
// as the requested one. It is used to distinguish an idempotent retry from a
// conflicting reuse of an idempotency key or order line.
func sameGrantPayload(existing, requested QuotaGrant) bool {
	return existing.OwnerAccountID == requested.OwnerAccountID &&
		existing.Quantity == requested.Quantity &&
		existing.Source == requested.Source &&
		existing.OrderID == requested.OrderID &&
		existing.OrderLineID == requested.OrderLineID &&
		existing.BuyerAccountID == requested.BuyerAccountID &&
		existing.StartsAt.Equal(requested.StartsAt) &&
		existing.ExpiresAt.Equal(requested.ExpiresAt)
}

// CreateGrant validates and records a paid mailbox-capacity grant. It is
// idempotent on idempotency_key; reusing that key or the same
// (source, order_id, order_line_id) with a different payload is a conflict and
// never adds capacity twice. A missing quota_subject row is created lazily with
// the current free quota.
func (s *Service) CreateGrant(ctx context.Context, req GrantRequest) (GrantResult, error) {
	candidate, err := validateGrantRequest(req)
	if err != nil {
		return GrantResult{}, err
	}
	subject := strings.TrimSpace(req.OwnerAccountID)
	if subject == "" {
		subject = strings.TrimSpace(req.AgentID)
	}
	owner, err := s.resolveOwner(ctx, subject)
	if err != nil {
		return GrantResult{}, err
	}
	if agentID := strings.TrimSpace(req.AgentID); agentID != "" && strings.TrimSpace(req.OwnerAccountID) != "" {
		agentOwner, err := s.resolveOwner(ctx, agentID)
		if err != nil {
			return GrantResult{}, err
		}
		if agentOwner.AccountID != owner.AccountID {
			return GrantResult{}, invalidArgument("owner_account_id", "owner_account_id does not match the agent's mailbox owner")
		}
	}
	candidate.OwnerAccountID = owner.AccountID
	if _, err := s.store.EnsureQuotaSubject(ctx, candidate.OwnerAccountID, s.defaultBaseQuantity(owner)); err != nil {
		return GrantResult{}, fmt.Errorf("mailbox: ensure quota subject: %w", err)
	}

	created, inserted, err := s.store.InsertQuotaGrant(ctx, candidate)
	if err != nil {
		return GrantResult{}, fmt.Errorf("mailbox: insert quota grant: %w", err)
	}
	if !inserted {
		existing, found, err := s.store.GetQuotaGrantByIdempotencyKey(ctx, candidate.IdempotencyKey)
		if err != nil {
			return GrantResult{}, fmt.Errorf("mailbox: load quota grant by idempotency key: %w", err)
		}
		if found {
			if !sameGrantPayload(existing, candidate) {
				return GrantResult{}, alreadyExists("idempotency_key", "grant conflicts with an existing grant for this idempotency key")
			}
			return s.grantResult(ctx, candidate.OwnerAccountID, existing)
		}
		// The other unique constraint is (source, order_id, order_line_id):
		// the same payment order line cannot be granted under a new key.
		if _, found, err := s.store.GetQuotaGrantByOrderLine(ctx, candidate.Source, candidate.OrderID, candidate.OrderLineID); err != nil {
			return GrantResult{}, fmt.Errorf("mailbox: load quota grant by order line: %w", err)
		} else if found {
			return GrantResult{}, alreadyExists("order_line_id", "a grant already exists for this order line")
		}
		return GrantResult{}, alreadyExists("", "grant conflicts with an existing grant")
	}
	return s.grantResult(ctx, candidate.OwnerAccountID, created)
}

// grantResult builds the response with the owner's current derived quota.
func (s *Service) grantResult(ctx context.Context, ownerAccountID string, grant QuotaGrant) (GrantResult, error) {
	quota, _, err := s.snapshot(ctx, ownerAccountID)
	if err != nil {
		return GrantResult{}, err
	}
	grant.Status = grantStatus(grant, s.now())
	return GrantResult{Grant: grant, Quota: quota}, nil
}
