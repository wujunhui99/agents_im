package subscription

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/plans"
	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
)

// Options configures the subscription service.
type Options struct {
	Store      Store
	Provider   provider.Provider
	Sync       Syncer
	Products   map[string]string // plan code -> Creem product id
	SuccessURL string
	Now        func() time.Time
	GenerateID func() (string, error)
	Logger     *log.Logger
}

// Service implements subscription checkout, management, webhooks and the
// periodic reaper.
type Service struct {
	store      Store
	provider   provider.Provider
	sync       Syncer
	products   map[string]string
	successURL string
	now        func() time.Time
	generateID func() (string, error)
	logger     *log.Logger
}

// New validates wiring and builds the service.
func New(opts Options) (*Service, error) {
	if opts.Store == nil {
		return nil, errors.New("subscription: store is required")
	}
	if opts.Provider == nil {
		return nil, errors.New("subscription: provider is required")
	}
	if opts.Sync == nil {
		return nil, errors.New("subscription: entitlement syncer is required")
	}
	products := make(map[string]string, len(plans.Catalog))
	for _, plan := range plans.Catalog {
		productID := strings.TrimSpace(opts.Products[plan.Code])
		if productID == "" {
			return nil, fmt.Errorf("subscription: product for plan %s is required", plan.Code)
		}
		products[plan.Code] = productID
	}
	if err := validateSuccessURL(opts.SuccessURL); err != nil {
		return nil, errors.New("subscription: success URL is invalid")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	generateID := opts.GenerateID
	if generateID == nil {
		generateID = randomSubscriptionID
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	return &Service{
		store:      opts.Store,
		provider:   opts.Provider,
		sync:       opts.Sync,
		products:   products,
		successURL: opts.SuccessURL,
		now:        now,
		generateID: generateID,
		logger:     logger,
	}, nil
}

func validateSuccessURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return errors.New("must be an absolute URL")
	}
	if parsed.User != nil {
		return errors.New("must not contain credentials")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname()) {
		return nil
	}
	return errors.New("must use https")
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func randomSubscriptionID() (string, error) {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return "", err
	}
	return "ssub_" + hex.EncodeToString(buffer[:]), nil
}

// Catalog reports the fixed plans and availability from configuration.
func (s *Service) Catalog() Catalog {
	catalog := Catalog{Currency: plans.CurrencyUSD, Plans: make([]CatalogPlan, 0, len(plans.Catalog))}
	for _, plan := range plans.Catalog {
		available := s.products[plan.Code] != "" && s.provider != nil
		catalog.Plans = append(catalog.Plans, CatalogPlan{
			Code:       plan.Code,
			Name:       plan.Name,
			PriceUSD:   plans.FormatUSD(plan.PriceCents),
			PriceCents: plan.PriceCents,
			Agents:     plan.AgentSeats,
			Mailboxes:  plan.MailboxSeats,
			Available:  available,
		})
	}
	return catalog
}

func validPrefixedID(prefix, value string) bool {
	if !strings.HasPrefix(value, prefix) || len(value) <= len(prefix) || len(value) > 128 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func validOwnerID(owner string) bool { return validPrefixedID("hum_", owner) }

func validEmail(raw string) bool {
	if raw == "" || len(raw) > 254 {
		return false
	}
	parsed, err := mail.ParseAddress(raw)
	if err != nil || parsed.Address != raw {
		return false
	}
	return strings.Contains(raw, "@")
}

func requireOwner(raw string) (string, error) {
	owner := strings.TrimSpace(raw)
	if !validOwnerID(owner) {
		return "", badRequest("invalid_owner_account_id", "owner_account_id", "owner_account_id must be a hum_ identifier")
	}
	return owner, nil
}

// CreateCheckout validates the request, rejects an existing live subscription,
// stores a pending subscription and creates a Creem subscription checkout.
func (s *Service) CreateCheckout(ctx context.Context, in CreateCheckoutInput) (CheckoutResult, error) {
	owner, err := requireOwner(in.OwnerAccountID)
	if err != nil {
		return CheckoutResult{}, err
	}
	email := strings.TrimSpace(in.OwnerEmail)
	if !validEmail(email) {
		return CheckoutResult{}, badRequest("invalid_owner_email", "owner_email", "owner_email is not a valid email address")
	}
	planCode := plans.Normalize(in.Plan)
	if !plans.Valid(planCode) {
		return CheckoutResult{}, badRequest("invalid_plan", "plan", "plan must be starter, plus, pro or max")
	}
	productID := s.products[planCode]
	if productID == "" {
		return CheckoutResult{}, serviceUnavailable("provider_unavailable", "plan is not available")
	}
	_, ok, err := s.store.GetLiveByOwner(ctx, owner)
	if err != nil {
		return CheckoutResult{}, internalError()
	}
	if ok {
		return CheckoutResult{}, conflict("already_subscribed", "an active subscription already exists")
	}
	id, err := s.generateID()
	if err != nil || !strings.HasPrefix(id, "ssub_") {
		return CheckoutResult{}, internalError()
	}
	now := s.now().UTC()
	sub := Subscription{
		ID:                id,
		OwnerAccountID:    owner,
		OwnerEmail:        email,
		Plan:              planCode,
		Status:            StatusPending,
		Provider:          "creem",
		ProviderProductID: productID,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := s.store.CreatePendingSubscription(ctx, sub); err != nil {
		if errors.Is(err, ErrLiveSubscriptionExists) {
			return CheckoutResult{}, conflict("already_subscribed", "an active subscription already exists")
		}
		return CheckoutResult{}, internalError()
	}
	session, err := s.provider.CreateCheckout(ctx, provider.CheckoutRequest{
		SubscriptionID: sub.ID,
		OwnerAccountID: owner,
		OwnerEmail:     email,
		Plan:           planCode,
		ProductID:      productID,
		SuccessURL:     s.successURL,
	})
	if err != nil {
		_ = s.store.DeletePendingSubscription(ctx, sub.ID)
		return CheckoutResult{}, mapProviderError(err, "checkout")
	}
	if strings.TrimSpace(session.CheckoutURL) == "" {
		_ = s.store.DeletePendingSubscription(ctx, sub.ID)
		return CheckoutResult{}, badGateway("provider_checkout_failed", "payment provider returned no checkout URL")
	}
	now = s.now().UTC()
	if err := s.store.UpdatePendingCheckout(ctx, sub.ID, session.SessionID, session.CheckoutURL, session.ExpiresAt, now); err != nil {
		_ = s.store.DeletePendingSubscription(ctx, sub.ID)
		return CheckoutResult{}, internalError()
	}
	sub.CheckoutURL = session.CheckoutURL
	sub.ProviderSessionID = session.SessionID
	sub.UpdatedAt = now
	return CheckoutResult{Subscription: sub, CheckoutURL: session.CheckoutURL}, nil
}

// GetSubscription returns the owner's latest subscription (live or most recent).
func (s *Service) GetSubscription(ctx context.Context, ownerAccountID string) (Subscription, bool, error) {
	owner, err := requireOwner(ownerAccountID)
	if err != nil {
		return Subscription{}, false, err
	}
	sub, ok, storeErr := s.store.GetLatestByOwner(ctx, owner)
	if storeErr != nil {
		return Subscription{}, false, internalError()
	}
	if ok && abandonedCheckout(sub) {
		// An abandoned/canceled checkout was never a subscription the user had.
		// Keep the row for late paid webhooks but hide it from the page.
		return Subscription{}, false, nil
	}
	return sub, ok, nil
}

// abandonedCheckout reports whether the row is a terminal pending-checkout
// attempt that never linked to a provider subscription (never paid). Rows that
// did link to a provider keep showing as subscription history.
func abandonedCheckout(sub Subscription) bool {
	if sub.ProviderSubscriptionID != "" {
		return false
	}
	return sub.Status == StatusCanceled || sub.Status == StatusExpired
}

func (s *Service) requireLiveSubscription(ctx context.Context, owner string) (Subscription, error) {
	sub, ok, err := s.store.GetLiveByOwner(ctx, owner)
	if err != nil {
		return Subscription{}, internalError()
	}
	if ok {
		return sub, nil
	}
	latest, latestOK, err := s.store.GetLatestByOwner(ctx, owner)
	if err != nil {
		return Subscription{}, internalError()
	}
	if latestOK && latest.Status == StatusPending {
		return Subscription{}, conflict("checkout_pending", "subscription checkout is still pending")
	}
	return Subscription{}, notFound("subscription_not_found", "no active subscription")
}

func mapProviderError(err error, action string) error {
	var apiErr *provider.CreemAPIError
	if errors.As(err, &apiErr) {
		if apiErr.Status == http.StatusPaymentRequired {
			return paymentDeclined()
		}
		return badGateway("provider_"+action+"_failed", "payment provider request failed")
	}
	if provider.IsConfigError(err) {
		return serviceUnavailable("provider_unavailable", "payment provider is not configured")
	}
	return badGateway("provider_"+action+"_failed", "payment provider request failed")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func applySnapshotPeriod(sub *Subscription, snap provider.SubscriptionSnapshot) {
	if snap.CurrentPeriodStart != nil {
		sub.CurrentPeriodStart = copyTime(snap.CurrentPeriodStart)
	}
	if snap.CurrentPeriodEnd != nil {
		sub.CurrentPeriodEnd = copyTime(snap.CurrentPeriodEnd)
	}
}

func (s *Service) applyStateWithRetry(ctx context.Context, current Subscription, mutate func(Subscription) (Subscription, error), now time.Time) (Subscription, []GrantSync, error) {
	for attempt := 0; attempt < 3; attempt++ {
		next, err := mutate(current.Clone())
		if err != nil {
			return Subscription{}, nil, err
		}
		next.ID = current.ID
		next.UpdatedAt = now
		pending, err := s.store.ApplyState(ctx, next, current.Version, desiredSyncs(next))
		if errors.Is(err, ErrVersionConflict) {
			reloaded, ok, lerr := s.store.GetSubscription(ctx, current.ID)
			if lerr != nil || !ok {
				return Subscription{}, nil, internalError()
			}
			current = reloaded
			continue
		}
		if err != nil {
			return Subscription{}, nil, internalError()
		}
		next.Version = current.Version + 1
		return next, pending, nil
	}
	return Subscription{}, nil, conflict("state_conflict", "subscription was updated concurrently; retry")
}

func boundedReason(err error) string {
	text := strings.TrimSpace(err.Error())
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}

func (s *Service) pushPending(ctx context.Context, pending []GrantSync) error {
	var firstErr error
	for _, item := range pending {
		desired := item.SyncDesired
		if err := s.sync.Sync(ctx, item.Target, desired); err != nil {
			reason := boundedReason(err)
			_ = s.store.RecordSyncFailure(ctx, item.IdempotencyKey, reason, s.now().UTC())
			s.logger.Printf("subscription: entitlement sync to %s failed: %s", item.Target, reason)
			if firstErr == nil {
				firstErr = serviceUnavailable("entitlement_sync_failed", "entitlement sync failed")
			}
			continue
		}
		if err := s.store.MarkSyncSynced(ctx, item.IdempotencyKey, s.now().UTC()); err != nil {
			s.logger.Printf("subscription: marking entitlement sync to %s synced failed", item.Target)
			if firstErr == nil {
				firstErr = internalError()
			}
		}
	}
	return firstErr
}

func (s *Service) finishSync(ctx context.Context, subscriptionID string, pending []GrantSync) error {
	if err := s.pushPending(ctx, pending); err != nil {
		return err
	}
	remaining, err := s.store.ListPendingSyncForSubscription(ctx, subscriptionID)
	if err != nil {
		return internalError()
	}
	if len(remaining) > 0 {
		return serviceUnavailable("entitlement_sync_failed", "entitlement sync is pending")
	}
	return nil
}

func (s *Service) flushPendingForSubscription(ctx context.Context, subscriptionID string) error {
	pending, err := s.store.ListPendingSyncForSubscription(ctx, subscriptionID)
	if err != nil {
		return internalError()
	}
	if len(pending) == 0 {
		return nil
	}
	return s.finishSync(ctx, subscriptionID, pending)
}

// Upgrade changes the subscription plan. Higher tiers are applied immediately
// with proration-charge-immediately; lower tiers are stored as pending_plan.
func (s *Service) Upgrade(ctx context.Context, ownerAccountID, planCode string) (Subscription, error) {
	owner, err := requireOwner(ownerAccountID)
	if err != nil {
		return Subscription{}, err
	}
	target := plans.Normalize(planCode)
	if !plans.Valid(target) {
		return Subscription{}, badRequest("invalid_plan", "plan", "plan must be starter, plus, pro or max")
	}
	sub, err := s.requireLiveSubscription(ctx, owner)
	if err != nil {
		return Subscription{}, err
	}
	if sub.Status != StatusActive && sub.Status != StatusScheduledCancel {
		return Subscription{}, conflict("invalid_state", "subscription state does not allow a plan change")
	}
	targetProduct := s.products[target]
	if targetProduct == "" {
		return Subscription{}, serviceUnavailable("provider_unavailable", "plan is not available")
	}
	if sub.ProviderSubscriptionID == "" {
		return Subscription{}, conflict("provider_subscription_missing", "subscription is not linked to a provider subscription yet")
	}
	now := s.now().UTC()
	targetRank := plans.Rank(target)
	servedRank := plans.Rank(sub.Plan)

	switch {
	case targetRank == servedRank:
		if sub.PendingPlan != "" {
			// Clear the pending downgrade. If it was already scheduled with
			// Creem, revert the provider schedule to the served plan with
			// proration-none (no immediate charge).
			var snap provider.SubscriptionSnapshot
			if sub.PendingDowngradeApplied {
				var upgradeErr error
				snap, upgradeErr = s.provider.Upgrade(ctx, sub.ProviderSubscriptionID, s.products[sub.Plan], provider.UpdateBehaviorProrationNone)
				if upgradeErr != nil {
					return Subscription{}, mapProviderError(upgradeErr, "upgrade")
				}
				if snap.Plan != "" && snap.Plan != sub.Plan {
					return Subscription{}, badGateway("provider_state_mismatch", "payment provider returned an unexpected plan")
				}
			}
			next, pending, stateErr := s.applyStateWithRetry(ctx, sub, func(cur Subscription) (Subscription, error) {
				cur.PendingPlan = ""
				cur.PendingDowngradeApplied = false
				if sub.PendingDowngradeApplied {
					cur.ProviderProductID = firstNonEmpty(snap.ProductID, s.products[sub.Plan])
					applySnapshotPeriod(&cur, snap)
				}
				return cur, nil
			}, now)
			if stateErr != nil {
				return Subscription{}, stateErr
			}
			if syncErr := s.finishSync(ctx, next.ID, pending); syncErr != nil {
				return Subscription{}, syncErr
			}
			return next, nil
		}
		// Same plan without a pending change: if an earlier upgrade left a
		// pending entitlement sync, flush it and return the current state;
		// otherwise report a conflict.
		pendingBefore, listErr := s.store.ListPendingSyncForSubscription(ctx, sub.ID)
		if listErr != nil {
			return Subscription{}, internalError()
		}
		if len(pendingBefore) > 0 {
			if err := s.flushPendingForSubscription(ctx, sub.ID); err != nil {
				return Subscription{}, err
			}
			reloaded, ok, loadErr := s.store.GetSubscription(ctx, sub.ID)
			if loadErr != nil || !ok {
				return Subscription{}, internalError()
			}
			return reloaded, nil
		}
		return Subscription{}, conflict("same_plan", "subscription is already on this plan")

	case targetRank > servedRank:
		snap, upgradeErr := s.provider.Upgrade(ctx, sub.ProviderSubscriptionID, targetProduct, provider.UpdateBehaviorProrationChargeImmediately)
		if upgradeErr != nil {
			// 402 leaves the stored subscription and entitlements unchanged.
			return Subscription{}, mapProviderError(upgradeErr, "upgrade")
		}
		if snap.Plan != "" && snap.Plan != target {
			return Subscription{}, badGateway("provider_state_mismatch", "payment provider returned an unexpected plan")
		}
		next, pending, stateErr := s.applyStateWithRetry(ctx, sub, func(cur Subscription) (Subscription, error) {
			cur.Plan = target
			cur.PendingPlan = ""
			cur.PendingDowngradeApplied = false
			cur.ProviderProductID = firstNonEmpty(snap.ProductID, targetProduct)
			if snap.ProviderCustomerID != "" {
				cur.ProviderCustomerID = snap.ProviderCustomerID
			}
			cur.RevokedAt = nil
			applySnapshotPeriod(&cur, snap)
			return cur, nil
		}, now)
		if stateErr != nil {
			return Subscription{}, stateErr
		}
		if syncErr := s.finishSync(ctx, next.ID, pending); syncErr != nil {
			return Subscription{}, syncErr
		}
		return next, nil

	default:
		// Downgrade: store pending_plan, leaving provider and entitlement alone.
		if sub.CancelAtPeriodEnd {
			return Subscription{}, conflict("invalid_state", "subscription is scheduled to cancel")
		}
		if sub.PendingPlan == target {
			return sub, nil
		}
		var snap provider.SubscriptionSnapshot
		repointed := false
		if sub.PendingDowngradeApplied && sub.PendingPlan != "" {
			// The previous downgrade was already applied to Creem inside the
			// final hour; re-point the provider schedule to the new target with
			// proration-none (no immediate charge).
			var upgradeErr error
			snap, upgradeErr = s.provider.Upgrade(ctx, sub.ProviderSubscriptionID, targetProduct, provider.UpdateBehaviorProrationNone)
			if upgradeErr != nil {
				return Subscription{}, mapProviderError(upgradeErr, "upgrade")
			}
			if snap.Plan != "" && snap.Plan != target {
				return Subscription{}, badGateway("provider_state_mismatch", "payment provider returned an unexpected plan")
			}
			repointed = true
		}
		next, pending, stateErr := s.applyStateWithRetry(ctx, sub, func(cur Subscription) (Subscription, error) {
			cur.PendingPlan = target
			if repointed {
				cur.PendingDowngradeApplied = true
				cur.ProviderProductID = firstNonEmpty(snap.ProductID, targetProduct)
				applySnapshotPeriod(&cur, snap)
			}
			return cur, nil
		}, now)
		if stateErr != nil {
			return Subscription{}, stateErr
		}
		if syncErr := s.pushPending(ctx, pending); syncErr != nil {
			return Subscription{}, syncErr
		}
		return next, nil
	}
}

// Cancel abandons a pending checkout, or schedules cancellation of a live
// subscription at the end of the current billing period while keeping the
// entitlement until current_period_end.
func (s *Service) Cancel(ctx context.Context, ownerAccountID string) (Subscription, error) {
	owner, err := requireOwner(ownerAccountID)
	if err != nil {
		return Subscription{}, err
	}
	live, liveOK, liveErr := s.store.GetLiveByOwner(ctx, owner)
	if liveErr != nil {
		return Subscription{}, internalError()
	}
	if !liveOK {
		latest, latestOK, latestErr := s.store.GetLatestByOwner(ctx, owner)
		if latestErr != nil {
			return Subscription{}, internalError()
		}
		if latestOK && latest.Status == StatusPending {
			return s.cancelPendingCheckout(ctx, latest)
		}
		return Subscription{}, notFound("subscription_not_found", "no active subscription")
	}
	sub := live
	if sub.Status == StatusScheduledCancel || sub.CancelAtPeriodEnd {
		return sub, nil
	}
	if sub.Status != StatusActive && sub.Status != StatusPastDue && sub.Status != StatusUnpaid && sub.Status != StatusPaused {
		return Subscription{}, conflict("invalid_state", "subscription state does not allow cancellation")
	}
	if sub.ProviderSubscriptionID == "" {
		return Subscription{}, conflict("provider_subscription_missing", "subscription is not linked to a provider subscription yet")
	}
	snap, cancelErr := s.provider.Cancel(ctx, sub.ProviderSubscriptionID)
	if cancelErr != nil {
		return Subscription{}, mapProviderError(cancelErr, "cancel")
	}
	now := s.now().UTC()
	next, pending, stateErr := s.applyStateWithRetry(ctx, sub, func(cur Subscription) (Subscription, error) {
		cur.Status = StatusScheduledCancel
		cur.CancelAtPeriodEnd = true
		if snap.ProductID != "" {
			cur.ProviderProductID = snap.ProductID
		}
		if snap.ProviderCustomerID != "" {
			cur.ProviderCustomerID = snap.ProviderCustomerID
		}
		return cur, nil
	}, now)
	if stateErr != nil {
		return Subscription{}, stateErr
	}
	if syncErr := s.pushPending(ctx, pending); syncErr != nil {
		s.logger.Printf("subscription: entitlement sync after cancel remains pending")
	}
	return next, nil
}

// cancelPendingCheckout abandons an unpaid checkout locally. Creem exposes no
// cancel-checkout endpoint, so the row stays terminal (with no checkout URL)
// and a later paid/active webhook can still activate it.
func (s *Service) cancelPendingCheckout(ctx context.Context, current Subscription) (Subscription, error) {
	now := s.now().UTC()
	next, pending, stateErr := s.applyStateWithRetry(ctx, current, func(cur Subscription) (Subscription, error) {
		if cur.Status != StatusPending {
			// A webhook may have activated the subscription while the cancel
			// request was in flight; never overwrite a live state.
			return Subscription{}, conflict("invalid_state", "subscription state does not allow canceling the checkout")
		}
		cur.Status = StatusCanceled
		cur.CancelAtPeriodEnd = false
		cur.CheckoutURL = ""
		return cur, nil
	}, now)
	if stateErr != nil {
		return Subscription{}, stateErr
	}
	if len(pending) > 0 {
		// Pending checkouts grant nothing; this branch is unreachable unless the
		// state machine changes. Push defensively so no desired sync is dropped.
		if syncErr := s.pushPending(ctx, pending); syncErr != nil {
			return Subscription{}, syncErr
		}
	}
	return next, nil
}

// Resume clears a scheduled cancellation.
func (s *Service) Resume(ctx context.Context, ownerAccountID string) (Subscription, error) {
	owner, err := requireOwner(ownerAccountID)
	if err != nil {
		return Subscription{}, err
	}
	sub, err := s.requireLiveSubscription(ctx, owner)
	if err != nil {
		return Subscription{}, err
	}
	if sub.Status != StatusScheduledCancel && !sub.CancelAtPeriodEnd {
		return Subscription{}, conflict("not_scheduled_cancel", "subscription is not scheduled to cancel")
	}
	if sub.ProviderSubscriptionID == "" {
		return Subscription{}, conflict("provider_subscription_missing", "subscription is not linked to a provider subscription yet")
	}
	snap, resumeErr := s.provider.Resume(ctx, sub.ProviderSubscriptionID)
	if resumeErr != nil {
		return Subscription{}, mapProviderError(resumeErr, "resume")
	}
	now := s.now().UTC()
	next, pending, stateErr := s.applyStateWithRetry(ctx, sub, func(cur Subscription) (Subscription, error) {
		cur.Status = StatusActive
		cur.CancelAtPeriodEnd = false
		if snap.ProductID != "" {
			cur.ProviderProductID = snap.ProductID
		}
		if snap.ProviderCustomerID != "" {
			cur.ProviderCustomerID = snap.ProviderCustomerID
		}
		if cur.CurrentPeriodStart == nil && snap.CurrentPeriodStart != nil {
			cur.CurrentPeriodStart = copyTime(snap.CurrentPeriodStart)
		}
		setPeriodEndIfLater(&cur, snap.CurrentPeriodEnd)
		return cur, nil
	}, now)
	if stateErr != nil {
		return Subscription{}, stateErr
	}
	if syncErr := s.pushPending(ctx, pending); syncErr != nil {
		s.logger.Printf("subscription: entitlement sync after resume remains pending")
	}
	return next, nil
}

// Portal returns a Creem customer billing portal link for the owner's latest
// subscription.
func (s *Service) Portal(ctx context.Context, ownerAccountID string) (string, error) {
	owner, err := requireOwner(ownerAccountID)
	if err != nil {
		return "", err
	}
	sub, ok, storeErr := s.store.GetLatestByOwner(ctx, owner)
	if storeErr != nil {
		return "", internalError()
	}
	if !ok {
		return "", notFound("subscription_not_found", "subscription not found")
	}
	if sub.ProviderCustomerID == "" {
		return "", conflict("billing_profile_unavailable", "billing profile is not available yet")
	}
	link, portalErr := s.provider.Portal(ctx, sub.ProviderCustomerID)
	if portalErr != nil {
		return "", mapProviderError(portalErr, "portal")
	}
	if strings.TrimSpace(link) == "" {
		return "", badGateway("provider_portal_failed", "payment provider returned no portal link")
	}
	return link, nil
}

// ParseWebhook verifies and parses a raw Creem webhook request.
func (s *Service) ParseWebhook(rawBody []byte, headers http.Header) provider.WebhookResult {
	return s.provider.ParseWebhook(rawBody, headers)
}

type sanitizedEvent struct {
	EventID                string  `json:"event_id"`
	EventType              string  `json:"event_type"`
	CreatedAt              string  `json:"created_at"`
	SubscriptionID         string  `json:"subscription_id,omitempty"`
	ProviderSubscriptionID string  `json:"provider_subscription_id,omitempty"`
	OwnerAccountID         string  `json:"owner_account_id,omitempty"`
	ProductID              string  `json:"product_id,omitempty"`
	Plan                   string  `json:"plan,omitempty"`
	Status                 string  `json:"status,omitempty"`
	CurrentPeriodStart     *string `json:"current_period_start,omitempty"`
	CurrentPeriodEnd       *string `json:"current_period_end,omitempty"`
	CancelAtPeriodEnd      bool    `json:"cancel_at_period_end,omitempty"`
}

func sanitizeEvent(ev provider.WebhookEvent) sanitizedEvent {
	return sanitizedEvent{
		EventID:                ev.EventID,
		EventType:              ev.EventType,
		CreatedAt:              ev.CreatedAt.UTC().Format(time.RFC3339),
		SubscriptionID:         ev.SubscriptionID,
		ProviderSubscriptionID: ev.ProviderSubscriptionID,
		OwnerAccountID:         ev.OwnerAccountID,
		ProductID:              ev.ProductID,
		Plan:                   ev.Plan,
		Status:                 ev.Status,
		CurrentPeriodStart:     formatTimePointer(ev.CurrentPeriodStart),
		CurrentPeriodEnd:       formatTimePointer(ev.CurrentPeriodEnd),
		CancelAtPeriodEnd:      ev.CancelAtPeriodEnd,
	}
}

func (s *Service) resolveEventSubscription(ctx context.Context, ev provider.WebhookEvent) (Subscription, error) {
	if ev.OwnerAccountID == "" {
		return Subscription{}, badRequest("invalid_owner_metadata", "", "webhook owner metadata is missing")
	}
	var (
		found Subscription
		ok    bool
		err   error
	)
	if ev.EventType == "checkout.completed" {
		if ev.SubscriptionID == "" {
			return Subscription{}, badRequest("missing_subscription_id", "", "checkout event is missing the subscription id")
		}
		found, ok, err = s.store.GetSubscription(ctx, ev.SubscriptionID)
		if err != nil {
			return Subscription{}, internalError()
		}
		if !ok {
			return Subscription{}, notFound("subscription_not_found", "subscription not found")
		}
		if found.OwnerAccountID != ev.OwnerAccountID {
			return Subscription{}, badRequest("owner_mismatch", "", "webhook owner does not match the subscription")
		}
		return found, nil
	}
	if ev.SubscriptionID != "" {
		found, ok, err = s.store.GetSubscription(ctx, ev.SubscriptionID)
		if err != nil {
			return Subscription{}, internalError()
		}
		if ok {
			if found.OwnerAccountID != ev.OwnerAccountID {
				return Subscription{}, badRequest("owner_mismatch", "", "webhook owner does not match the subscription")
			}
			if ev.ProviderSubscriptionID != "" && found.ProviderSubscriptionID != "" && found.ProviderSubscriptionID != ev.ProviderSubscriptionID {
				return Subscription{}, conflict("provider_subscription_mismatch", "webhook provider subscription does not match")
			}
			return found, nil
		}
	}
	if ev.ProviderSubscriptionID != "" {
		found, ok, err = s.store.GetByProviderSubscriptionID(ctx, ev.ProviderSubscriptionID)
		if err != nil {
			return Subscription{}, internalError()
		}
		if ok {
			if found.OwnerAccountID != ev.OwnerAccountID {
				return Subscription{}, badRequest("owner_mismatch", "", "webhook owner does not match the subscription")
			}
			if ev.SubscriptionID != "" && found.ID != ev.SubscriptionID {
				return Subscription{}, badRequest("subscription_id_mismatch", "", "webhook subscription id does not match")
			}
			return found, nil
		}
	}
	return Subscription{}, notFound("subscription_not_found", "subscription not found")
}

// HandleWebhook applies a verified Creem event idempotently. It returns nil
// only when the state change is durable and required entitlement pushes have
// succeeded; sync/dependency failures return an error so Creem retries.
func (s *Service) HandleWebhook(ctx context.Context, ev provider.WebhookEvent) error {
	if ev.EventID == "" || ev.EventType == "" || ev.CreatedAt.IsZero() {
		return badRequest("invalid_event", "", "webhook event is incomplete")
	}
	payload, err := json.Marshal(sanitizeEvent(ev))
	if err != nil {
		return internalError()
	}
	state, err := s.store.ClaimEvent(ctx, Event{
		ID:                     ev.EventID,
		Type:                   ev.EventType,
		SubscriptionID:         ev.SubscriptionID,
		ProviderSubscriptionID: ev.ProviderSubscriptionID,
		OwnerAccountID:         ev.OwnerAccountID,
		CreatedAt:              ev.CreatedAt,
		Payload:                payload,
	})
	if err != nil {
		return internalError()
	}
	if state.Status == EventProcessed {
		return nil
	}
	failEvent := func(reason string, retErr error) error {
		_ = s.store.MarkEventFailed(ctx, ev.EventID, reason)
		return retErr
	}
	sub, resolveErr := s.resolveEventSubscription(ctx, ev)
	if resolveErr != nil {
		code := "invalid_event"
		var apiErr *APIError
		if errors.As(resolveErr, &apiErr) {
			code = apiErr.Code
		}
		return failEvent(code, resolveErr)
	}
	now := s.now().UTC()
	for attempt := 0; attempt < 3; attempt++ {
		current, ok, loadErr := s.store.GetSubscription(ctx, sub.ID)
		if loadErr != nil {
			return failEvent("state_load_failed", internalError())
		}
		if !ok {
			return failEvent("subscription_not_found", notFound("subscription_not_found", "subscription not found"))
		}
		if current.LastEventAt != nil && ev.CreatedAt.Before(*current.LastEventAt) {
			// Stale/out-of-order event: acknowledge without touching state.
			if err := s.store.MarkEventProcessed(ctx, ev.EventID, now); err != nil {
				return internalError()
			}
			return nil
		}
		next, ignored, applyErr := applyEvent(current, ev, now)
		if applyErr != nil {
			code := "invalid_event"
			var apiErr *APIError
			if errors.As(applyErr, &apiErr) {
				code = apiErr.Code
			}
			return failEvent(code, applyErr)
		}
		if ignored {
			if err := s.store.MarkEventProcessed(ctx, ev.EventID, now); err != nil {
				return internalError()
			}
			return nil
		}
		pending, applyStateErr := s.store.ApplyState(ctx, next, current.Version, desiredSyncs(next))
		if errors.Is(applyStateErr, ErrVersionConflict) {
			continue
		}
		if applyStateErr != nil {
			return failEvent("state_persist_failed", internalError())
		}
		if syncErr := s.pushPending(ctx, pending); syncErr != nil {
			return failEvent("entitlement_sync_failed", syncErr)
		}
		remaining, listErr := s.store.ListPendingSyncForSubscription(ctx, current.ID)
		if listErr != nil {
			return failEvent("sync_check_failed", internalError())
		}
		if len(remaining) > 0 {
			return failEvent("entitlement_sync_failed", serviceUnavailable("entitlement_sync_failed", "entitlement sync is pending"))
		}
		if err := s.store.MarkEventProcessed(ctx, ev.EventID, now); err != nil {
			return internalError()
		}
		return nil
	}
	return failEvent("state_conflict", serviceUnavailable("state_conflict", "subscription state changed concurrently; retry"))
}
