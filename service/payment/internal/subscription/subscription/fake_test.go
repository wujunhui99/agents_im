package subscription

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/plans"
	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
)

type fakeEvent struct {
	event    Event
	status   string
	attempts int
	lastErr  string
}

type fakeStore struct {
	mu         sync.Mutex
	subs       map[string]*Subscription
	events     map[string]*fakeEvent
	syncs      map[string]*GrantSync
	nextSyncID int64
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		subs:   map[string]*Subscription{},
		events: map[string]*fakeEvent{},
		syncs:  map[string]*GrantSync{},
	}
}

func (s *fakeStore) Ping(context.Context) error { return nil }

func (s *fakeStore) CreatePendingSubscription(_ context.Context, sub Subscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.subs {
		if existing.OwnerAccountID != sub.OwnerAccountID {
			continue
		}
		if LiveStatus(existing.Status) {
			return ErrLiveSubscriptionExists
		}
	}
	now := sub.UpdatedAt
	for _, existing := range s.subs {
		if existing.OwnerAccountID == sub.OwnerAccountID && existing.Status == StatusPending {
			existing.Status = StatusExpired
			existing.CancelAtPeriodEnd = false
			existing.CheckoutURL = ""
			existing.UpdatedAt = now
		}
	}
	copied := sub.Clone()
	s.subs[sub.ID] = &copied
	return nil
}

func (s *fakeStore) DeletePendingSubscription(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub, ok := s.subs[id]; ok && sub.Status == StatusPending {
		delete(s.subs, id)
	}
	return nil
}

func (s *fakeStore) UpdatePendingCheckout(_ context.Context, id, sessionID, checkoutURL string, _ *time.Time, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subs[id]
	if !ok || sub.Status != StatusPending {
		return errors.New("pending subscription not found")
	}
	sub.ProviderSessionID = sessionID
	sub.CheckoutURL = checkoutURL
	sub.UpdatedAt = now
	return nil
}

func (s *fakeStore) GetSubscription(_ context.Context, id string) (Subscription, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subs[id]
	if !ok {
		return Subscription{}, false, nil
	}
	return sub.Clone(), true, nil
}

func (s *fakeStore) GetByProviderSubscriptionID(_ context.Context, providerSubID string) (Subscription, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if providerSubID == "" {
		return Subscription{}, false, nil
	}
	for _, sub := range s.subs {
		if sub.ProviderSubscriptionID == providerSubID {
			return sub.Clone(), true, nil
		}
	}
	return Subscription{}, false, nil
}

func (s *fakeStore) GetLatestByOwner(_ context.Context, owner string) (Subscription, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *Subscription
	for _, sub := range s.subs {
		if sub.OwnerAccountID != owner {
			continue
		}
		if best == nil || sub.CreatedAt.After(best.CreatedAt) || (sub.CreatedAt.Equal(best.CreatedAt) && sub.ID > best.ID) {
			best = sub
		}
	}
	if best == nil {
		return Subscription{}, false, nil
	}
	return best.Clone(), true, nil
}

func (s *fakeStore) GetLiveByOwner(_ context.Context, owner string) (Subscription, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *Subscription
	for _, sub := range s.subs {
		if sub.OwnerAccountID != owner || !LiveStatus(sub.Status) {
			continue
		}
		if best == nil || sub.CreatedAt.After(best.CreatedAt) || (sub.CreatedAt.Equal(best.CreatedAt) && sub.ID > best.ID) {
			best = sub
		}
	}
	if best == nil {
		return Subscription{}, false, nil
	}
	return best.Clone(), true, nil
}

func (s *fakeStore) ClaimEvent(_ context.Context, event Event) (EventState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.events[event.ID]
	if ok {
		if existing.status != EventProcessed {
			existing.attempts++
			existing.status = EventProcessing
			existing.lastErr = ""
		}
		return EventState{Status: existing.status, Attempts: existing.attempts}, nil
	}
	record := &fakeEvent{event: event, status: EventProcessing, attempts: 1}
	s.events[event.ID] = record
	return EventState{Status: record.status, Attempts: record.attempts}, nil
}

func (s *fakeStore) MarkEventProcessed(_ context.Context, eventID string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.events[eventID]
	if !ok {
		return errors.New("event not found")
	}
	record.status = EventProcessed
	record.lastErr = ""
	return nil
}

func (s *fakeStore) MarkEventFailed(_ context.Context, eventID, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.events[eventID]
	if !ok || record.status == EventProcessed {
		return nil
	}
	record.status = EventFailed
	record.lastErr = reason
	return nil
}

func (s *fakeStore) ApplyState(_ context.Context, sub Subscription, expectedVersion int64, syncs []SyncDesired) ([]GrantSync, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.subs[sub.ID]
	if !ok {
		return nil, errors.New("subscription not found")
	}
	if current.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	next := sub.Clone()
	next.Version = expectedVersion + 1
	s.subs[sub.ID] = &next
	pending := make([]GrantSync, 0, len(syncs))
	for _, desired := range syncs {
		for _, item := range s.syncs {
			if item.SubscriptionID == desired.SubscriptionID && item.Target == desired.Target &&
				item.IdempotencyKey != desired.IdempotencyKey && item.SyncStatus == SyncPending {
				item.SyncStatus = SyncSuperseded
			}
		}
		if existing, exists := s.syncs[desired.IdempotencyKey]; exists {
			if existing.SyncStatus == SyncSuperseded {
				existing.SyncStatus = SyncPending
				existing.LastError = ""
			}
			if existing.SyncStatus == SyncPending {
				pending = append(pending, *existing)
			}
			continue
		}
		s.nextSyncID++
		item := &GrantSync{ID: s.nextSyncID, SyncDesired: desired, SyncStatus: SyncPending}
		s.syncs[desired.IdempotencyKey] = item
		pending = append(pending, *item)
	}
	return pending, nil
}

func (s *fakeStore) MarkSyncSynced(_ context.Context, key string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.syncs[key]
	if !ok {
		return errors.New("grant sync not found")
	}
	item.SyncStatus = SyncSynced
	item.LastError = ""
	return nil
}

func (s *fakeStore) RecordSyncFailure(_ context.Context, key, reason string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item, ok := s.syncs[key]; ok && item.SyncStatus == SyncPending {
		item.Attempts++
		item.LastError = reason
	}
	return nil
}

func (s *fakeStore) ListPendingSync(_ context.Context, limit int) ([]GrantSync, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]GrantSync, 0)
	for _, item := range s.syncs {
		if item.SyncStatus == SyncPending {
			items = append(items, *item)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func (s *fakeStore) ListPendingSyncForSubscription(_ context.Context, subscriptionID string) ([]GrantSync, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]GrantSync, 0)
	for _, item := range s.syncs {
		if item.SubscriptionID == subscriptionID && item.SyncStatus == SyncPending {
			items = append(items, *item)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (s *fakeStore) ListExpiryCandidates(_ context.Context, now time.Time) ([]Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]Subscription, 0)
	for _, sub := range s.subs {
		if LiveStatus(sub.Status) && sub.CurrentPeriodEnd != nil && !sub.CurrentPeriodEnd.After(now) {
			items = append(items, sub.Clone())
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (s *fakeStore) ListStalePending(_ context.Context, cutoff time.Time) ([]Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]Subscription, 0)
	for _, sub := range s.subs {
		if sub.Status == StatusPending && !sub.CreatedAt.After(cutoff) {
			items = append(items, sub.Clone())
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (s *fakeStore) ListDowngradeCandidates(_ context.Context, now time.Time) ([]Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]Subscription, 0)
	for _, sub := range s.subs {
		if (sub.Status == StatusActive || sub.Status == StatusPastDue || sub.Status == StatusUnpaid || sub.Status == StatusPaused) &&
			sub.PendingPlan != "" && !sub.PendingDowngradeApplied &&
			!sub.CancelAtPeriodEnd && sub.CurrentPeriodEnd != nil &&
			!sub.CurrentPeriodEnd.Add(-time.Hour).After(now) && sub.CurrentPeriodEnd.After(now) {
			items = append(items, sub.Clone())
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (s *fakeStore) allSyncs() []GrantSync {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]GrantSync, 0, len(s.syncs))
	for _, item := range s.syncs {
		items = append(items, *item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}

type upgradeCall struct {
	providerSubscriptionID string
	productID              string
	behavior               string
}

type fakeProvider struct {
	mu           sync.Mutex
	productPlan  map[string]string
	checkoutCall []provider.CheckoutRequest
	upgrades     []upgradeCall
	cancels      []string
	resumes      []string
	portals      []string
	checkoutErr  error
	upgradeFn    func(subID, productID, behavior string) (provider.SubscriptionSnapshot, error)
	cancelFn     func(subID string) (provider.SubscriptionSnapshot, error)
	resumeFn     func(subID string) (provider.SubscriptionSnapshot, error)
	portalFn     func(customerID string) (string, error)
}

func newFakeProvider(products map[string]string) *fakeProvider {
	productPlan := make(map[string]string, len(products))
	for plan, product := range products {
		productPlan[product] = plan
	}
	return &fakeProvider{productPlan: productPlan}
}

func (p *fakeProvider) CreateCheckout(_ context.Context, in provider.CheckoutRequest) (provider.CheckoutSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.checkoutCall = append(p.checkoutCall, in)
	if p.checkoutErr != nil {
		return provider.CheckoutSession{}, p.checkoutErr
	}
	return provider.CheckoutSession{CheckoutURL: "https://checkout.creem.test/" + in.SubscriptionID, SessionID: "chk_" + in.SubscriptionID}, nil
}

func (p *fakeProvider) Upgrade(_ context.Context, providerSubscriptionID, productID, behavior string) (provider.SubscriptionSnapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.upgrades = append(p.upgrades, upgradeCall{providerSubscriptionID: providerSubscriptionID, productID: productID, behavior: behavior})
	if p.upgradeFn != nil {
		return p.upgradeFn(providerSubscriptionID, productID, behavior)
	}
	return provider.SubscriptionSnapshot{
		ProviderSubscriptionID: providerSubscriptionID,
		ProductID:              productID,
		Plan:                   p.productPlan[productID],
		Status:                 "active",
	}, nil
}

func (p *fakeProvider) Cancel(_ context.Context, providerSubscriptionID string) (provider.SubscriptionSnapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancels = append(p.cancels, providerSubscriptionID)
	if p.cancelFn != nil {
		return p.cancelFn(providerSubscriptionID)
	}
	return provider.SubscriptionSnapshot{ProviderSubscriptionID: providerSubscriptionID, Status: "active"}, nil
}

func (p *fakeProvider) Resume(_ context.Context, providerSubscriptionID string) (provider.SubscriptionSnapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resumes = append(p.resumes, providerSubscriptionID)
	if p.resumeFn != nil {
		return p.resumeFn(providerSubscriptionID)
	}
	return provider.SubscriptionSnapshot{ProviderSubscriptionID: providerSubscriptionID, Status: "active"}, nil
}

func (p *fakeProvider) Portal(_ context.Context, customerID string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.portals = append(p.portals, customerID)
	if p.portalFn != nil {
		return p.portalFn(customerID)
	}
	return "https://portal.creem.test/" + customerID, nil
}

func (p *fakeProvider) ParseWebhook([]byte, http.Header) provider.WebhookResult {
	return provider.WebhookResult{Status: http.StatusServiceUnavailable, Error: "provider_unavailable"}
}

type syncCall struct {
	target  string
	desired SyncDesired
}

type fakeSyncer struct {
	mu            sync.Mutex
	calls         []syncCall
	failRemaining map[string]int
	failAlways    map[string]bool
}

func newFakeSyncer() *fakeSyncer {
	return &fakeSyncer{failRemaining: map[string]int{}, failAlways: map[string]bool{}}
}

func (s *fakeSyncer) Sync(_ context.Context, target string, desired SyncDesired) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, syncCall{target: target, desired: desired})
	if s.failAlways[target] {
		return &SyncError{Target: target, Reason: target + " sync injected failure"}
	}
	if remaining := s.failRemaining[target]; remaining > 0 {
		s.failRemaining[target] = remaining - 1
		return &SyncError{Target: target, Reason: target + " sync injected failure"}
	}
	return nil
}

func (s *fakeSyncer) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *fakeSyncer) callsFor(target string) []SyncDesired {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SyncDesired, 0)
	for _, call := range s.calls {
		if call.target == target {
			out = append(out, call.desired)
		}
	}
	return out
}

type testClock struct {
	now time.Time
}

type testHarness struct {
	service  *Service
	store    *fakeStore
	provider *fakeProvider
	syncer   *fakeSyncer
	clock    *testClock
	products map[string]string
}

func testProductsMap() map[string]string {
	return map[string]string{
		plans.CodeStarter: "prod_starter",
		plans.CodePlus:    "prod_plus",
		plans.CodePro:     "prod_pro",
		plans.CodeMax:     "prod_max",
	}
}

func newTestHarness(t interface {
	Helper()
	Fatalf(string, ...any)
}) *testHarness {
	h := &testHarness{
		store:    newFakeStore(),
		provider: nil,
		syncer:   newFakeSyncer(),
		clock:    &testClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		products: testProductsMap(),
	}
	h.provider = newFakeProvider(h.products)
	var counter int64
	service, err := New(Options{
		Store:      h.store,
		Provider:   h.provider,
		Sync:       h.syncer,
		Products:   h.products,
		SuccessURL: "https://agtim.io/me/subscription?checkout=success",
		Now:        func() time.Time { return h.clock.now },
		GenerateID: func() (string, error) {
			counter++
			return fmt.Sprintf("ssub_%032x", counter), nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.service = service
	return h
}

func validEvent(eventID, eventType string, at time.Time, sub Subscription) provider.WebhookEvent {
	plan := sub.Plan
	if sub.PendingPlan != "" && eventType == "subscription.update" {
		plan = sub.PendingPlan
	}
	return provider.WebhookEvent{
		EventID:                eventID,
		EventType:              eventType,
		CreatedAt:              at,
		SubscriptionID:         sub.ID,
		ProviderSubscriptionID: "crem_sub_1",
		ProviderCustomerID:     "cus_1",
		OwnerAccountID:         sub.OwnerAccountID,
		Plan:                   plan,
		ProductID:              "prod_pro",
		Status:                 "active",
	}
}
