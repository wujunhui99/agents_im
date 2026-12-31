package subscription

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/plans"
	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
)

// syncKey builds a deterministic idempotency key per subscription+target+state.
func syncKey(target string, desired SyncDesired) string {
	parts := []string{
		"subscription-entitlement-v1",
		target,
		desired.SubscriptionID,
		desired.OwnerAccountID,
		desired.Plan,
		strconv.Itoa(desired.Seats),
		desired.Status,
		desired.StartsAt.UTC().Truncate(time.Second).Format(time.RFC3339),
		desired.ExpiresAt.UTC().Truncate(time.Second).Format(time.RFC3339),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return "subsync_" + hex.EncodeToString(sum[:])
}

func desiredForTarget(target string, base SyncDesired) SyncDesired {
	desired := base
	desired.Target = target
	desired.IdempotencyKey = syncKey(target, desired)
	return desired
}

// desiredSyncs derives the two entitlement pushes (identity, mailbox) for the
// current subscription state. Pending checkouts have no entitlement.
func desiredSyncs(sub Subscription) []SyncDesired {
	switch sub.Status {
	case StatusActive, StatusScheduledCancel, StatusPastDue, StatusUnpaid, StatusPaused:
		plan, ok := plans.Get(sub.Plan)
		if !ok || sub.CurrentPeriodEnd == nil {
			return nil
		}
		startsAt := sub.CreatedAt
		if sub.CurrentPeriodStart != nil {
			startsAt = *sub.CurrentPeriodStart
		}
		base := SyncDesired{
			SubscriptionID: sub.ID,
			OwnerAccountID: sub.OwnerAccountID,
			Plan:           sub.Plan,
			Seats:          plan.AgentSeats,
			Status:         EntitlementActive,
			StartsAt:       startsAt.UTC().Truncate(time.Second),
			ExpiresAt:      sub.CurrentPeriodEnd.UTC().Truncate(time.Second),
		}
		return []SyncDesired{desiredForTarget(TargetIdentity, base), desiredForTarget(TargetMailbox, base)}
	case StatusCanceled, StatusExpired:
		if sub.RevokedAt == nil {
			return nil
		}
		plan, ok := plans.Get(sub.Plan)
		if !ok {
			return nil
		}
		_ = plan
		startsAt := sub.CreatedAt
		if sub.CurrentPeriodStart != nil {
			startsAt = *sub.CurrentPeriodStart
		}
		base := SyncDesired{
			SubscriptionID: sub.ID,
			OwnerAccountID: sub.OwnerAccountID,
			Plan:           sub.Plan,
			Seats:          0,
			Status:         EntitlementRevoked,
			StartsAt:       startsAt.UTC().Truncate(time.Second),
			ExpiresAt:      sub.RevokedAt.UTC().Truncate(time.Second),
		}
		return []SyncDesired{desiredForTarget(TargetIdentity, base), desiredForTarget(TargetMailbox, base)}
	default:
		return nil
	}
}

func setPeriodEndIfLater(sub *Subscription, end *time.Time) bool {
	if end == nil {
		return false
	}
	if sub.CurrentPeriodEnd == nil || end.After(*sub.CurrentPeriodEnd) {
		sub.CurrentPeriodEnd = copyTime(end)
		return true
	}
	return false
}

// applyEvent is the pure subscription state transition for a verified webhook
// event. It returns the updated subscription or ignored=true when the event is
// valid but does not change this subscription.
func applyEvent(sub Subscription, ev provider.WebhookEvent, now time.Time) (Subscription, bool, error) {
	if ev.OwnerAccountID == "" || ev.OwnerAccountID != sub.OwnerAccountID {
		return Subscription{}, false, badRequest("owner_mismatch", "", "webhook owner does not match the subscription")
	}
	if ev.ProviderSubscriptionID != "" {
		if sub.ProviderSubscriptionID == "" {
			sub.ProviderSubscriptionID = ev.ProviderSubscriptionID
		} else if sub.ProviderSubscriptionID != ev.ProviderSubscriptionID {
			return Subscription{}, false, conflict("provider_subscription_mismatch", "webhook provider subscription does not match")
		}
	}
	if ev.ProviderCustomerID != "" {
		sub.ProviderCustomerID = ev.ProviderCustomerID
	}
	if ev.ProductID != "" {
		sub.ProviderProductID = ev.ProductID
	}
	if sub.LastEventAt == nil || ev.CreatedAt.After(*sub.LastEventAt) {
		t := ev.CreatedAt.UTC()
		sub.LastEventAt = &t
	}
	sub.LastEventID = ev.EventID
	sub.UpdatedAt = now

	terminal := sub.Status == StatusCanceled || sub.Status == StatusExpired
	if terminal && ev.EventType != "subscription.active" && ev.EventType != "subscription.paid" {
		return sub, true, nil
	}
	if sub.Status == StatusPending && ev.EventType != "checkout.completed" &&
		ev.EventType != "subscription.active" && ev.EventType != "subscription.paid" {
		return sub, true, nil
	}

	switch ev.EventType {
	case "checkout.completed":
		// Correlation only: attach provider ids, never grant before paid/active.
		if ev.Plan != "" && ev.Plan != sub.Plan {
			return Subscription{}, false, badRequest("plan_mismatch", "", "checkout product does not match the subscription plan")
		}
		return sub, false, nil

	case "subscription.active", "subscription.paid":
		if ev.Plan == "" {
			return Subscription{}, false, badRequest("invalid_event", "", "event is missing a mapped plan")
		}
		if ev.CurrentPeriodEnd == nil {
			return Subscription{}, false, badRequest("invalid_event", "", "event is missing current_period_end_date")
		}
		sub.Plan = ev.Plan
		sub.Status = StatusActive
		sub.CancelAtPeriodEnd = false
		sub.PendingPlan = ""
		sub.PendingDowngradeApplied = false
		sub.RevokedAt = nil
		if ev.CurrentPeriodStart != nil {
			sub.CurrentPeriodStart = copyTime(ev.CurrentPeriodStart)
		} else if sub.CurrentPeriodStart == nil {
			started := now
			sub.CurrentPeriodStart = &started
		}
		sub.CurrentPeriodEnd = copyTime(ev.CurrentPeriodEnd)
		return sub, false, nil

	case "subscription.update":
		if ev.Plan == "" {
			return Subscription{}, false, badRequest("invalid_event", "", "event is missing a mapped plan")
		}
		periodAdvanced := false
		if ev.CurrentPeriodStart != nil {
			sub.CurrentPeriodStart = copyTime(ev.CurrentPeriodStart)
		}
		if ev.CurrentPeriodEnd != nil {
			if sub.CurrentPeriodEnd == nil {
				sub.CurrentPeriodEnd = copyTime(ev.CurrentPeriodEnd)
				periodAdvanced = true
			} else if ev.CurrentPeriodEnd.After(*sub.CurrentPeriodEnd) {
				sub.CurrentPeriodEnd = copyTime(ev.CurrentPeriodEnd)
				periodAdvanced = true
			}
		}
		if sub.Status == StatusPending {
			return sub, false, nil
		}
		eventRank := plans.Rank(ev.Plan)
		servedRank := plans.Rank(sub.Plan)
		switch {
		case eventRank > servedRank:
			// Immediate upgrade reflected by the provider.
			sub.Plan = ev.Plan
			sub.PendingPlan = ""
			sub.PendingDowngradeApplied = false
		case eventRank == servedRank:
			if sub.PendingDowngradeApplied {
				// Provider product is back on the served plan; the scheduled
				// downgrade is no longer applied downstream.
				sub.PendingDowngradeApplied = false
			}
		default:
			if periodAdvanced {
				// New period applies the new (lower) product even after a
				// scheduled downgrade.
				sub.Plan = ev.Plan
				sub.PendingPlan = ""
				sub.PendingDowngradeApplied = false
			} else if sub.PendingPlan == ev.Plan {
				// The pending downgrade has been applied to Creem for the
				// upcoming cycle; keep the served entitlement until renewal.
				sub.PendingDowngradeApplied = true
			}
		}
		return sub, false, nil

	case "subscription.scheduled_cancel":
		if sub.CurrentPeriodEnd == nil && ev.CurrentPeriodEnd == nil {
			return Subscription{}, false, badRequest("invalid_event", "", "event is missing current_period_end_date")
		}
		setPeriodEndIfLater(&sub, ev.CurrentPeriodEnd)
		if sub.CurrentPeriodStart == nil && ev.CurrentPeriodStart != nil {
			sub.CurrentPeriodStart = copyTime(ev.CurrentPeriodStart)
		}
		sub.Status = StatusScheduledCancel
		sub.CancelAtPeriodEnd = true
		return sub, false, nil

	case "subscription.canceled", "subscription.expired":
		if ev.EventType == "subscription.canceled" {
			sub.Status = StatusCanceled
		} else {
			sub.Status = StatusExpired
		}
		sub.CancelAtPeriodEnd = false
		sub.PendingPlan = ""
		sub.PendingDowngradeApplied = false
		revokedAt := ev.CreatedAt.UTC()
		if revokedAt.IsZero() {
			revokedAt = now
		}
		sub.RevokedAt = &revokedAt
		if ev.CurrentPeriodStart != nil {
			sub.CurrentPeriodStart = copyTime(ev.CurrentPeriodStart)
		}
		if ev.CurrentPeriodEnd != nil {
			sub.CurrentPeriodEnd = copyTime(ev.CurrentPeriodEnd)
		}
		return sub, false, nil

	case "subscription.past_due", "subscription.unpaid", "subscription.paused":
		switch ev.EventType {
		case "subscription.past_due":
			sub.Status = StatusPastDue
		case "subscription.unpaid":
			sub.Status = StatusUnpaid
		case "subscription.paused":
			sub.Status = StatusPaused
		}
		// Keep the paid-through period, never extend it.
		if sub.CurrentPeriodStart == nil && ev.CurrentPeriodStart != nil {
			sub.CurrentPeriodStart = copyTime(ev.CurrentPeriodStart)
		}
		if sub.CurrentPeriodEnd == nil && ev.CurrentPeriodEnd != nil {
			sub.CurrentPeriodEnd = copyTime(ev.CurrentPeriodEnd)
		}
		return sub, false, nil

	default:
		return sub, true, nil
	}
}
