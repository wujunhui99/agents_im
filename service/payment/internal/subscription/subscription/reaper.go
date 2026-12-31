package subscription

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
)

// ReapOnce runs one reconciliation pass: apply pending downgrades one hour
// before period end, expire subscriptions at period end (revoking
// entitlements), expire stale pending checkouts, and retry pending entitlement
// pushes. Individual failures are logged and retried on the next tick.
func (s *Service) ReapOnce(ctx context.Context) error {
	now := s.now().UTC()

	// 1. Apply pending downgrades inside the final hour with proration-none.
	downgrades, err := s.store.ListDowngradeCandidates(ctx, now)
	if err != nil {
		return err
	}
	for _, sub := range downgrades {
		if sub.PendingPlan == "" || sub.ProviderSubscriptionID == "" {
			continue
		}
		productID := s.products[sub.PendingPlan]
		if productID == "" {
			s.logger.Printf("subscription: pending downgrade product is not configured for plan %s", sub.PendingPlan)
			continue
		}
		snap, upgradeErr := s.provider.Upgrade(ctx, sub.ProviderSubscriptionID, productID, provider.UpdateBehaviorProrationNone)
		if upgradeErr != nil {
			s.logger.Printf("subscription: applying pending downgrade failed: %s", boundedReason(upgradeErr))
			continue
		}
		if snap.Plan != "" && snap.Plan != sub.PendingPlan {
			s.logger.Printf("subscription: applying pending downgrade returned an unexpected plan")
			continue
		}
		nextSub, pending, stateErr := s.applyStateWithRetry(ctx, sub, func(cur Subscription) (Subscription, error) {
			cur.PendingDowngradeApplied = true
			cur.ProviderProductID = firstNonEmpty(snap.ProductID, productID)
			applySnapshotPeriod(&cur, snap)
			return cur, nil
		}, now)
		if stateErr != nil {
			s.logger.Printf("subscription: persisting pending downgrade failed: %s", boundedReason(stateErr))
			continue
		}
		if len(pending) > 0 {
			if syncErr := s.pushPending(ctx, pending); syncErr != nil {
				s.logger.Printf("subscription: entitlement sync after pending downgrade failed: %s", boundedReason(syncErr))
			}
		}
		_ = nextSub
	}

	// 2. Expire subscriptions at period end and revoke entitlements.
	due, err := s.store.ListExpiryCandidates(ctx, now)
	if err != nil {
		return err
	}
	for _, sub := range due {
		if sub.CurrentPeriodEnd == nil || sub.CurrentPeriodEnd.After(now) {
			continue
		}
		revokedAt := sub.CurrentPeriodEnd.UTC()
		_, pending, stateErr := s.applyStateWithRetry(ctx, sub, func(cur Subscription) (Subscription, error) {
			cur.Status = StatusExpired
			cur.CancelAtPeriodEnd = false
			cur.PendingPlan = ""
			cur.PendingDowngradeApplied = false
			cur.RevokedAt = &revokedAt
			// Clear served plan? Keep the last plan for history; seats are 0.
			return cur, nil
		}, now)
		if stateErr != nil {
			s.logger.Printf("subscription: expiring subscription failed: %s", boundedReason(stateErr))
			continue
		}
		if len(pending) > 0 {
			if syncErr := s.pushPending(ctx, pending); syncErr != nil {
				s.logger.Printf("subscription: revocation sync remains pending for retry")
			}
		}
	}

	// 3. Expire stale pending checkouts (24h) so abandoned rows do not linger.
	cutoff := now.Add(-24 * time.Hour)
	stale, err := s.store.ListStalePending(ctx, cutoff)
	if err != nil {
		return err
	}
	for _, sub := range stale {
		_, _, stateErr := s.applyStateWithRetry(ctx, sub, func(cur Subscription) (Subscription, error) {
			cur.Status = StatusExpired
			cur.CancelAtPeriodEnd = false
			return cur, nil
		}, now)
		if stateErr != nil {
			s.logger.Printf("subscription: expiring stale pending checkout failed: %s", boundedReason(stateErr))
		}
	}

	// 4. Retry failed/pending entitlement pushes.
	pending, err := s.store.ListPendingSync(ctx, 100)
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		_ = s.pushPending(ctx, pending)
	}
	return nil
}
