package payment

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/provider"
)

const (
	testOrderIDValue = "mord_0123456789abcdef0123456789abcdef"
	testSuccessBase  = "https://mail.agtim.io/billing/success?order="
)

var testNowValue = time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)

type fakeEventRecord struct {
	event       Event
	status      string
	attempts    int
	lastError   string
	processedAt *time.Time
}

type fakeStore struct {
	mu                    sync.Mutex
	orders                map[string]Order
	events                map[string]*fakeEventRecord
	trace                 []string
	createErr             error
	getErr                error
	updateCheckoutErr     error
	markFailedErr         error
	claimErr              error
	recordErr             error
	markGrantedErr        error
	markProcessedErr      error
	markEventFailedErr    error
	failMarkGrantedOnce   int
	failMarkProcessedOnce int
}

func newFakeStore() *fakeStore {
	return &fakeStore{orders: map[string]Order{}, events: map[string]*fakeEventRecord{}}
}

func cloneOrder(order Order) Order {
	if order.ExpiresAt != nil {
		v := *order.ExpiresAt
		order.ExpiresAt = &v
	}
	if order.PaidAt != nil {
		v := *order.PaidAt
		order.PaidAt = &v
	}
	if order.GrantedAt != nil {
		v := *order.GrantedAt
		order.GrantedAt = &v
	}
	return order
}

func (s *fakeStore) addTrace(entry string) { s.trace = append(s.trace, entry) }

func (s *fakeStore) CreateOrder(_ context.Context, order Order) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return s.createErr
	}
	if _, exists := s.orders[order.ID]; exists {
		return errors.New("duplicate order")
	}
	s.orders[order.ID] = cloneOrder(order)
	s.addTrace("create_order")
	return nil
}

func (s *fakeStore) GetOrder(_ context.Context, id string) (Order, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return Order{}, false, s.getErr
	}
	order, ok := s.orders[id]
	if !ok {
		return Order{}, false, nil
	}
	return cloneOrder(order), true, nil
}

func (s *fakeStore) UpdateOrderCheckout(_ context.Context, id, sessionID, checkoutURL string, expiresAt *time.Time, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updateCheckoutErr != nil {
		return s.updateCheckoutErr
	}
	order, ok := s.orders[id]
	if !ok {
		return errors.New("order not found")
	}
	if order.Status != StatusPending {
		return errors.New("order is no longer pending")
	}
	order.ProviderSessionID = sessionID
	order.CheckoutURL = checkoutURL
	if expiresAt != nil {
		v := *expiresAt
		order.ExpiresAt = &v
	} else {
		order.ExpiresAt = nil
	}
	order.UpdatedAt = now
	s.orders[id] = order
	s.addTrace("update_checkout")
	return nil
}

func (s *fakeStore) MarkOrderFailed(_ context.Context, id, reason string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.markFailedErr != nil {
		return s.markFailedErr
	}
	order, ok := s.orders[id]
	if !ok || order.Status != StatusPending {
		return nil
	}
	order.Status = StatusFailed
	order.FailureReason = reason
	order.UpdatedAt = now
	s.orders[id] = order
	s.addTrace("mark_order_failed")
	return nil
}

func (s *fakeStore) ClaimEvent(_ context.Context, event Event) (EventState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimErr != nil {
		return EventState{}, s.claimErr
	}
	record, ok := s.events[event.DedupeKey]
	if !ok {
		record = &fakeEventRecord{event: event, status: EventProcessing, attempts: 1}
		s.events[event.DedupeKey] = record
	} else if record.status != EventProcessed {
		record.attempts++
		record.status = EventProcessing
		record.lastError = ""
	}
	s.addTrace("claim_event")
	return EventState{Status: record.status, Attempts: record.attempts}, nil
}

func (s *fakeStore) RecordProviderPayment(_ context.Context, id, providerOrderID, providerPaymentID, grantIdempotencyKey string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordErr != nil {
		return s.recordErr
	}
	order, ok := s.orders[id]
	if !ok {
		return nil
	}
	switch order.Status {
	case StatusPending, StatusFailed, StatusExpired:
		order.Status = StatusPaid
		if order.PaidAt == nil {
			paidAt := now
			order.PaidAt = &paidAt
		}
		order.FailureReason = ""
	case StatusPaid:
	default:
		return nil
	}
	if order.ProviderOrderID == "" {
		order.ProviderOrderID = providerOrderID
	}
	if order.ProviderPaymentID == "" {
		order.ProviderPaymentID = providerPaymentID
	}
	if order.GrantIdempotencyKey == "" {
		order.GrantIdempotencyKey = grantIdempotencyKey
	}
	order.UpdatedAt = now
	s.orders[id] = order
	s.addTrace("record_payment")
	return nil
}

func (s *fakeStore) MarkOrderGranted(_ context.Context, id string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failMarkGrantedOnce > 0 {
		s.failMarkGrantedOnce--
		return errors.New("grant state commit failed")
	}
	if s.markGrantedErr != nil {
		return s.markGrantedErr
	}
	order, ok := s.orders[id]
	if !ok || order.Status != StatusPaid {
		return nil
	}
	order.Status = StatusGranted
	if order.GrantedAt == nil {
		grantedAt := now
		order.GrantedAt = &grantedAt
	}
	order.UpdatedAt = now
	s.orders[id] = order
	s.addTrace("mark_granted")
	return nil
}

func (s *fakeStore) MarkEventProcessed(_ context.Context, dedupeKey string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failMarkProcessedOnce > 0 {
		s.failMarkProcessedOnce--
		return errors.New("event processed commit failed")
	}
	if s.markProcessedErr != nil {
		return s.markProcessedErr
	}
	record, ok := s.events[dedupeKey]
	if !ok {
		return errors.New("event not found")
	}
	record.status = EventProcessed
	record.lastError = ""
	processedAt := now
	record.processedAt = &processedAt
	s.addTrace("mark_event_processed")
	return nil
}

func (s *fakeStore) MarkEventFailed(_ context.Context, dedupeKey, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.markEventFailedErr != nil {
		return s.markEventFailedErr
	}
	record, ok := s.events[dedupeKey]
	if !ok || record.status == EventProcessed {
		return nil
	}
	record.status = EventFailed
	record.lastError = reason
	s.addTrace("mark_event_failed")
	return nil
}

func (s *fakeStore) orderSnapshot(id string) (Order, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	order, ok := s.orders[id]
	return cloneOrder(order), ok
}

func (s *fakeStore) eventSnapshot(key string) (fakeEventRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.events[key]
	if !ok {
		return fakeEventRecord{}, false
	}
	return *record, true
}

func (s *fakeStore) orderCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.orders)
}

func (s *fakeStore) setOrderStatus(id, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	order := s.orders[id]
	order.Status = status
	s.orders[id] = order
}

func (s *fakeStore) setGetErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getErr = err
}

type fakeProvider struct {
	name     provider.Name
	mu       sync.Mutex
	requests []provider.CheckoutRequest
	createFn func(context.Context, provider.CheckoutRequest) (provider.CheckoutSession, error)
}

func (p *fakeProvider) Name() provider.Name { return p.name }

func (p *fakeProvider) CreateCheckout(ctx context.Context, in provider.CheckoutRequest) (provider.CheckoutSession, error) {
	p.mu.Lock()
	p.requests = append(p.requests, in)
	fn := p.createFn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, in)
	}
	expires := testNowValue.Add(time.Hour)
	return provider.CheckoutSession{
		CheckoutURL: "https://checkout.example.test/" + in.OrderID,
		SessionID:   "sess_" + string(p.name),
		ExpiresAt:   &expires,
	}, nil
}

func (p *fakeProvider) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func (p *fakeProvider) requestsCopy() []provider.CheckoutRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]provider.CheckoutRequest(nil), p.requests...)
}

func (p *fakeProvider) ParseWebhook([]byte, http.Header) provider.WebhookResult {
	return provider.WebhookResult{Status: 500, Error: "not_used_in_service_test"}
}

type fakeGrants struct {
	mu        sync.Mutex
	calls     []GrantRequest
	failCount int
	failErr   error
}

func (g *fakeGrants) Grant(_ context.Context, req GrantRequest) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, req)
	if g.failCount > 0 {
		g.failCount--
		if g.failErr != nil {
			return g.failErr
		}
		return errors.New("mailbox unavailable")
	}
	return nil
}

func (g *fakeGrants) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.calls)
}

func (g *fakeGrants) callsCopy() []GrantRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]GrantRequest(nil), g.calls...)
}

type testEnv struct {
	svc       *Service
	store     *fakeStore
	grants    *fakeGrants
	providers map[provider.Name]*fakeProvider
}

func newTestEnv(t *testing.T, names []provider.Name, mutate func(*Options)) *testEnv {
	t.Helper()
	store := newFakeStore()
	grants := &fakeGrants{}
	providerMap := make(map[provider.Name]provider.Provider, len(names))
	fakeMap := make(map[provider.Name]*fakeProvider, len(names))
	for _, name := range names {
		fp := &fakeProvider{name: name}
		fakeMap[name] = fp
		providerMap[name] = fp
	}
	opts := Options{
		Store:           store,
		Grants:          grants,
		Providers:       providerMap,
		UnitPriceCents:  20,
		MinQuantity:     20,
		MaxQuantity:     10000,
		TermMonths:      12,
		Currency:        "USD",
		SuccessURL:      func(orderID string) string { return testSuccessBase + orderID },
		Now:             func() time.Time { return testNowValue },
		GenerateOrderID: func() (string, error) { return testOrderIDValue, nil },
	}
	if mutate != nil {
		mutate(&opts)
	}
	svc, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return &testEnv{svc: svc, store: store, grants: grants, providers: fakeMap}
}

func (e *testEnv) provider(t *testing.T, name provider.Name) *fakeProvider {
	t.Helper()
	p, ok := e.providers[name]
	if !ok {
		t.Fatalf("provider %s not configured in test env", name)
	}
	return p
}

func (e *testEnv) createOrder(t *testing.T, quantity int, providerName string) Order {
	t.Helper()
	order, err := e.svc.CreateOrder(context.Background(), CreateOrderInput{
		BuyerAccountID: "hum_buyer_1",
		BuyerEmail:     "buyer@example.test",
		AgentID:        "agt_agent_1",
		Quantity:       quantity,
		Provider:       providerName,
	})
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	return order
}

func eventTypeFor(providerName string) string {
	if providerName == string(provider.NameCreem) {
		return "checkout.completed"
	}
	return "order.completed"
}

func completedEvent(order Order, eventID string, amount int64) provider.WebhookEvent {
	name := provider.Name(order.Provider)
	eventType := eventTypeFor(order.Provider)
	return provider.WebhookEvent{
		Provider:          name,
		EventType:         eventType,
		EventID:           eventID,
		DedupeKey:         order.Provider + ":" + eventType + ":" + eventID,
		IdempotencyKey:    provider.IdempotencyKey(name, eventID),
		OrderID:           order.ID,
		OwnerAccountID:    order.OwnerAccountID,
		AgentID:           order.AgentID,
		Quantity:          order.Quantity,
		ProviderOrderID:   "ORD_provider_1",
		ProviderPaymentID: "PAY_provider_1",
		AmountCents:       &amount,
		Currency:          "USD",
	}
}

func expectAPIError(t *testing.T, err error, status int, code string) *APIError {
	t.Helper()
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error %v (%T) is not an *APIError", err, err)
	}
	if apiErr.Status != status || apiErr.Code != code {
		t.Fatalf("APIError = %+v; want status %d code %s", apiErr, status, code)
	}
	return apiErr
}

func TestCreateOrderComputesPriceAndCreatesProviderCheckout(t *testing.T) {
	for _, quantity := range []int{20, 10000} {
		t.Run("quantity", func(t *testing.T) {
			env := newTestEnv(t, []provider.Name{provider.NameWaffo, provider.NameCreem}, nil)
			fp := env.provider(t, provider.NameWaffo)
			pendingSeen := false
			fp.createFn = func(_ context.Context, in provider.CheckoutRequest) (provider.CheckoutSession, error) {
				stored, ok, err := env.store.GetOrder(context.Background(), in.OrderID)
				if err != nil || !ok {
					t.Fatalf("order must exist before provider checkout: ok=%v err=%v", ok, err)
				}
				// The order must already be durable and still pending with no
				// checkout URL before the provider session is created.
				pendingSeen = stored.Status == StatusPending && stored.CheckoutURL == "" && stored.AmountCents == int64(quantity)*20
				expires := testNowValue.Add(time.Hour)
				return provider.CheckoutSession{CheckoutURL: "https://checkout.waffo.test/1", SessionID: "sess_1", ExpiresAt: &expires}, nil
			}
			order := env.createOrder(t, quantity, "waffo")
			if !pendingSeen {
				t.Fatal("order must be persisted as pending before the provider checkout call")
			}
			expectedAmount := int64(quantity) * 20
			if order.Status != StatusPending || order.UnitPriceCents != 20 || order.AmountCents != expectedAmount ||
				order.Currency != "USD" || order.TermMonths != 12 || order.Quantity != quantity {
				t.Fatalf("order = %+v", order)
			}
			if order.CheckoutURL != "https://checkout.waffo.test/1" || order.ProviderSessionID != "sess_1" ||
				order.ExpiresAt == nil || !order.ExpiresAt.Equal(testNowValue.Add(time.Hour)) {
				t.Fatalf("checkout fields = %+v", order)
			}
			stored, ok := env.store.orderSnapshot(testOrderIDValue)
			if !ok || stored.Status != StatusPending || stored.CheckoutURL != order.CheckoutURL {
				t.Fatalf("stored order = %+v, ok=%v", stored, ok)
			}
			requests := fp.requestsCopy()
			if len(requests) != 1 {
				t.Fatalf("provider requests = %d", len(requests))
			}
			req := requests[0]
			if req.OrderID != testOrderIDValue || req.OwnerAccountID != order.OwnerAccountID || req.AgentID != order.AgentID || req.BuyerAccountID != "hum_buyer_1" ||
				req.BuyerEmail != "buyer@example.test" || req.Quantity != quantity || req.AmountCents != expectedAmount ||
				req.Currency != "USD" || req.SuccessURL != testSuccessBase+testOrderIDValue {
				t.Fatalf("checkout request = %+v", req)
			}
			if env.store.orderCount() != 1 {
				t.Fatalf("order count = %d", env.store.orderCount())
			}
		})
	}
}

func TestCreateOrderSupportsCreemOnly(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameCreem}, nil)
	order := env.createOrder(t, 20, "creem")
	if order.Provider != "creem" || order.ProviderSessionID != "sess_creem" {
		t.Fatalf("order = %+v", order)
	}
	if env.provider(t, provider.NameCreem).requestCount() != 1 {
		t.Fatal("creem checkout must be called once")
	}
}

func TestCreateOrderValidationRejectsBadInputs(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
	valid := CreateOrderInput{
		BuyerAccountID: "hum_buyer_1",
		BuyerEmail:     "buyer@example.test",
		AgentID:        "agt_agent_1",
		Quantity:       20,
		Provider:       "waffo",
	}
	cases := []struct {
		name   string
		mutate func(*CreateOrderInput)
		status int
		code   string
		field  string
	}{
		{"bad buyer prefix", func(in *CreateOrderInput) { in.BuyerAccountID = "usr_1" }, 400, "invalid_buyer_account_id", "buyer_account_id"},
		{"empty buyer suffix", func(in *CreateOrderInput) { in.BuyerAccountID = "hum_" }, 400, "invalid_buyer_account_id", "buyer_account_id"},
		{"bad agent prefix", func(in *CreateOrderInput) { in.AgentID = "human_1" }, 400, "invalid_agent_id", "agent_id"},
		{"bad agent characters", func(in *CreateOrderInput) { in.AgentID = "agt_bad/id" }, 400, "invalid_agent_id", "agent_id"},
		{"bad owner prefix", func(in *CreateOrderInput) { in.OwnerAccountID = "agt_1" }, 400, "invalid_owner_account_id", "owner_account_id"},
		{"empty owner suffix", func(in *CreateOrderInput) { in.OwnerAccountID = "hum_" }, 400, "invalid_owner_account_id", "owner_account_id"},
		{"bad owner characters", func(in *CreateOrderInput) { in.OwnerAccountID = "hum_bad/id" }, 400, "invalid_owner_account_id", "owner_account_id"},
		{"missing owner and agent", func(in *CreateOrderInput) { in.AgentID = ""; in.OwnerAccountID = "" }, 400, "missing_owner_or_agent", "owner_account_id"},
		{"bad email", func(in *CreateOrderInput) { in.BuyerEmail = "not-an-email" }, 400, "invalid_buyer_email", "buyer_email"},
		{"email display name rejected", func(in *CreateOrderInput) { in.BuyerEmail = "Buyer <buyer@example.test>" }, 400, "invalid_buyer_email", "buyer_email"},
		{"quantity below minimum", func(in *CreateOrderInput) { in.Quantity = 19 }, 400, "invalid_quantity", "quantity"},
		{"quantity above maximum", func(in *CreateOrderInput) { in.Quantity = 10001 }, 400, "invalid_quantity", "quantity"},
		{"quantity zero", func(in *CreateOrderInput) { in.Quantity = 0 }, 400, "invalid_quantity", "quantity"},
		{"unsupported alipay", func(in *CreateOrderInput) { in.Provider = "alipay" }, 400, "unsupported_provider", "provider"},
		{"empty provider", func(in *CreateOrderInput) { in.Provider = "" }, 400, "unsupported_provider", "provider"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := valid
			tc.mutate(&input)
			_, err := env.svc.CreateOrder(context.Background(), input)
			apiErr := expectAPIError(t, err, tc.status, tc.code)
			if apiErr.Field != tc.field {
				t.Fatalf("field = %q, want %q", apiErr.Field, tc.field)
			}
		})
	}
	if env.store.orderCount() != 0 || env.provider(t, provider.NameWaffo).requestCount() != 0 || env.grants.callCount() != 0 {
		t.Fatalf("invalid requests must not create orders or call providers/grants: orders=%d requests=%d grants=%d",
			env.store.orderCount(), env.provider(t, provider.NameWaffo).requestCount(), env.grants.callCount())
	}

	// Empty buyer_email is optional.
	input := valid
	input.BuyerEmail = ""
	input.Provider = "waffo"
	if _, err := env.svc.CreateOrder(context.Background(), input); err != nil {
		t.Fatalf("empty buyer email must be allowed: %v", err)
	}
}

func TestCreateOrderTargetsOwnerAndLegacyAgent(t *testing.T) {
	cases := []struct {
		name           string
		ownerAccountID string
		agentID        string
	}{
		{name: "owner only", ownerAccountID: "hum_owner_1", agentID: ""},
		{name: "legacy agent only", ownerAccountID: "", agentID: "agt_agent_1"},
		{name: "owner and legacy agent", ownerAccountID: "hum_owner_1", agentID: "agt_agent_1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
			order, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
				BuyerAccountID: "hum_buyer_1",
				OwnerAccountID: tc.ownerAccountID,
				AgentID:        tc.agentID,
				Quantity:       20,
				Provider:       "waffo",
			})
			if err != nil {
				t.Fatalf("CreateOrder: %v", err)
			}
			if order.OwnerAccountID != tc.ownerAccountID || order.AgentID != tc.agentID {
				t.Fatalf("order target = owner %q agent %q, want owner %q agent %q",
					order.OwnerAccountID, order.AgentID, tc.ownerAccountID, tc.agentID)
			}
			stored, ok := env.store.orderSnapshot(order.ID)
			if !ok || stored.OwnerAccountID != tc.ownerAccountID || stored.AgentID != tc.agentID {
				t.Fatalf("stored order = %+v, ok=%v", stored, ok)
			}
			requests := env.provider(t, provider.NameWaffo).requestsCopy()
			if len(requests) != 1 {
				t.Fatalf("provider requests = %d", len(requests))
			}
			if requests[0].OwnerAccountID != tc.ownerAccountID || requests[0].AgentID != tc.agentID {
				t.Fatalf("checkout request = %+v", requests[0])
			}
		})
	}
}

func TestCreateOrderRejectsUnavailableProvider(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
	_, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
		BuyerAccountID: "hum_buyer_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "creem",
	})
	expectAPIError(t, err, 503, "provider_unavailable")
	if env.store.orderCount() != 0 {
		t.Fatal("unavailable provider must not create an order")
	}
}

func TestCreateOrderProviderFailures(t *testing.T) {
	t.Run("api error marks order failed and hides provider detail", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		fp := env.provider(t, provider.NameWaffo)
		fp.createFn = func(context.Context, provider.CheckoutRequest) (provider.CheckoutSession, error) {
			return provider.CheckoutSession{}, errors.New("provider internal detail")
		}
		_, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
		})
		apiErr := expectAPIError(t, err, 502, "provider_checkout_failed")
		if strings.Contains(apiErr.Message, "provider internal detail") {
			t.Fatalf("provider detail leaked in API error: %q", apiErr.Message)
		}
		order, _ := env.store.orderSnapshot(testOrderIDValue)
		if order.Status != StatusFailed || !strings.Contains(order.FailureReason, "provider internal detail") {
			t.Fatalf("order = %+v", order)
		}
	})
	t.Run("config error is 503", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		env.provider(t, provider.NameWaffo).createFn = func(context.Context, provider.CheckoutRequest) (provider.CheckoutSession, error) {
			return provider.CheckoutSession{}, &provider.ConfigError{Message: "missing product id"}
		}
		_, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
		})
		expectAPIError(t, err, 503, "provider_unavailable")
		order, _ := env.store.orderSnapshot(testOrderIDValue)
		if order.Status != StatusFailed {
			t.Fatalf("order status = %s, want failed", order.Status)
		}
	})
	t.Run("empty checkout URL fails", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		env.provider(t, provider.NameWaffo).createFn = func(context.Context, provider.CheckoutRequest) (provider.CheckoutSession, error) {
			return provider.CheckoutSession{SessionID: "sess"}, nil
		}
		_, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
		})
		expectAPIError(t, err, 502, "provider_checkout_failed")
		order, _ := env.store.orderSnapshot(testOrderIDValue)
		if order.Status != StatusFailed || order.CheckoutURL != "" {
			t.Fatalf("order = %+v", order)
		}
	})
	t.Run("checkout persist failure", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		env.store.updateCheckoutErr = errors.New("db down")
		_, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
		})
		expectAPIError(t, err, 500, "internal_error")
		order, _ := env.store.orderSnapshot(testOrderIDValue)
		if order.Status != StatusFailed || order.FailureReason != "checkout_persist_failed" || order.CheckoutURL != "" {
			t.Fatalf("order = %+v", order)
		}
	})
	t.Run("store create failure does not call provider", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		env.store.createErr = errors.New("insert failed with buyer@example.test")
		_, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", BuyerEmail: "buyer@example.test", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
		})
		if err == nil {
			t.Fatal("store failure must be returned")
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			t.Fatalf("store failure must be an internal (non-API) error, got %+v", apiErr)
		}
		if env.provider(t, provider.NameWaffo).requestCount() != 0 {
			t.Fatal("provider must not be called when persistence fails")
		}
	})
	t.Run("order id generation failure", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, func(opts *Options) {
			opts.GenerateOrderID = func() (string, error) { return "", errors.New("entropy unavailable") }
		})
		if _, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
		}); err == nil {
			t.Fatal("id generation failure must fail")
		}
		if env.store.orderCount() != 0 || env.provider(t, provider.NameWaffo).requestCount() != 0 {
			t.Fatal("no order/provider call expected after id generation failure")
		}
	})
}

func TestCatalogAvailabilityAndDefaults(t *testing.T) {
	t.Run("both providers", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo, provider.NameCreem}, nil)
		catalog := env.svc.Catalog()
		if catalog.UnitPriceUSD != "0.20" || catalog.MinQuantity != 20 || catalog.TermMonths != 12 || catalog.Currency != "USD" || catalog.DefaultProvider != "waffo" {
			t.Fatalf("catalog = %+v", catalog)
		}
		if len(catalog.Providers) != 2 || catalog.Providers[0].ID != "waffo" || catalog.Providers[0].Label != "Waffo" || !catalog.Providers[0].Available ||
			catalog.Providers[1].ID != "creem" || catalog.Providers[1].Label != "Creem" || !catalog.Providers[1].Available {
			t.Fatalf("providers = %+v", catalog.Providers)
		}
	})
	t.Run("only creem", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameCreem}, nil)
		catalog := env.svc.Catalog()
		if catalog.DefaultProvider != "creem" || catalog.Providers[0].Available || !catalog.Providers[1].Available {
			t.Fatalf("catalog = %+v", catalog)
		}
	})
	t.Run("none", func(t *testing.T) {
		env := newTestEnv(t, nil, nil)
		catalog := env.svc.Catalog()
		if catalog.DefaultProvider != "" || catalog.Providers[0].Available || catalog.Providers[1].Available {
			t.Fatalf("catalog = %+v", catalog)
		}
	})
}

func TestCustomPricingAndLimits(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, func(opts *Options) {
		opts.UnitPriceCents = 25
		opts.MinQuantity = 2
		opts.MaxQuantity = 5
		opts.TermMonths = 6
	})
	order := env.createOrder(t, 3, "waffo")
	if order.UnitPriceCents != 25 || order.AmountCents != 75 || order.TermMonths != 6 {
		t.Fatalf("order = %+v", order)
	}
	if catalog := env.svc.Catalog(); catalog.UnitPriceUSD != "0.25" || catalog.MinQuantity != 2 || catalog.TermMonths != 6 {
		t.Fatalf("catalog = %+v", catalog)
	}
	for _, quantity := range []int{1, 6} {
		_, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", AgentID: "agt_agent_1", Quantity: quantity, Provider: "waffo",
		})
		expectAPIError(t, err, 400, "invalid_quantity")
	}
}

func TestWebhookFullLifecycleIsIdempotent(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
	order := env.createOrder(t, 20, "waffo")
	event := completedEvent(order, "evt_1", 400)
	if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	stored, _ := env.store.orderSnapshot(order.ID)
	if stored.Status != StatusGranted || stored.PaidAt == nil || !stored.PaidAt.Equal(testNowValue) ||
		stored.GrantedAt == nil || !stored.GrantedAt.Equal(testNowValue) ||
		stored.ProviderOrderID != "ORD_provider_1" || stored.ProviderPaymentID != "PAY_provider_1" || stored.FailureReason != "" {
		t.Fatalf("stored order = %+v", stored)
	}
	grants := env.grants.callsCopy()
	if len(grants) != 1 {
		t.Fatalf("grant calls = %d", len(grants))
	}
	grant := grants[0]
	if grant.AgentID != order.AgentID || grant.Quantity != 20 || grant.OrderID != order.ID ||
		grant.BuyerAccountID != "hum_buyer_1" || !grant.StartsAt.Equal(testNowValue) ||
		!grant.ExpiresAt.Equal(testNowValue.AddDate(0, 12, 0)) || grant.IdempotencyKey != "waffo:evt_1" {
		t.Fatalf("grant request = %+v", grant)
	}
	record, ok := env.store.eventSnapshot(event.DedupeKey)
	if !ok || record.status != EventProcessed || record.attempts != 1 || record.processedAt == nil || record.lastError != "" {
		t.Fatalf("event record = %+v, ok=%v", record, ok)
	}
	if strings.Contains(string(record.event.Payload), "buyer@example.test") || strings.Contains(string(record.event.Payload), "buyerEmail") {
		t.Fatalf("event payload must not contain buyer email: %s", record.event.Payload)
	}

	// Same event redelivery: processed short-circuits without a second grant or
	// even another order read.
	env.store.setGetErr(errors.New("database must not be read for a processed event"))
	if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
		t.Fatalf("duplicate processed event: %v", err)
	}
	if env.grants.callCount() != 1 {
		t.Fatalf("duplicate event must not grant again: %d", env.grants.callCount())
	}
	if record, _ := env.store.eventSnapshot(event.DedupeKey); record.attempts != 1 {
		t.Fatalf("processed event attempts = %d, want 1", record.attempts)
	}
	env.store.setGetErr(nil)

	// A different event id for the already-granted order is acknowledged and
	// recorded, but never grants a second time.
	second := completedEvent(order, "evt_2", 400)
	if err := env.svc.HandleWebhook(context.Background(), second); err != nil {
		t.Fatalf("second event: %v", err)
	}
	if env.grants.callCount() != 1 {
		t.Fatalf("second event granted again: %d", env.grants.callCount())
	}
	if record, ok := env.store.eventSnapshot(second.DedupeKey); !ok || record.status != EventProcessed {
		t.Fatalf("second event record = %+v, ok=%v", record, ok)
	}
}

func TestWebhookOwnerTargetingAndLegacyCompatibility(t *testing.T) {
	t.Run("owner-only order grants to owner", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", OwnerAccountID: "hum_owner_1", Quantity: 20, Provider: "waffo",
		})
		if err != nil {
			t.Fatalf("CreateOrder: %v", err)
		}
		event := completedEvent(order, "evt_owner_1", 400)
		if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		calls := env.grants.callsCopy()
		if len(calls) != 1 || calls[0].OwnerAccountID != "hum_owner_1" || calls[0].AgentID != "" {
			t.Fatalf("grant calls = %+v", calls)
		}
		stored, _ := env.store.orderSnapshot(order.ID)
		if stored.Status != StatusGranted {
			t.Fatalf("stored order = %+v", stored)
		}
	})
	t.Run("owner and legacy agent order prefers owner for grant", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", OwnerAccountID: "hum_owner_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
		})
		if err != nil {
			t.Fatalf("CreateOrder: %v", err)
		}
		event := completedEvent(order, "evt_owner_2", 400)
		if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		calls := env.grants.callsCopy()
		if len(calls) != 1 || calls[0].OwnerAccountID != "hum_owner_1" || calls[0].AgentID != "" {
			t.Fatalf("grant calls = %+v", calls)
		}
	})
	t.Run("legacy agent-only order grants via agent", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order := env.createOrder(t, 20, "waffo")
		event := completedEvent(order, "evt_legacy_1", 400)
		event.OwnerAccountID = ""
		if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		calls := env.grants.callsCopy()
		if len(calls) != 1 || calls[0].OwnerAccountID != "" || calls[0].AgentID != "agt_agent_1" {
			t.Fatalf("grant calls = %+v", calls)
		}
	})
	t.Run("missing owner metadata is tolerated when order has owner", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", OwnerAccountID: "hum_owner_1", Quantity: 20, Provider: "waffo",
		})
		if err != nil {
			t.Fatalf("CreateOrder: %v", err)
		}
		event := completedEvent(order, "evt_owner_missing", 400)
		event.OwnerAccountID = ""
		if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		calls := env.grants.callsCopy()
		if len(calls) != 1 || calls[0].OwnerAccountID != "hum_owner_1" || calls[0].AgentID != "" {
			t.Fatalf("grant calls = %+v", calls)
		}
	})
	t.Run("owner metadata mismatch is rejected", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", OwnerAccountID: "hum_owner_1", Quantity: 20, Provider: "waffo",
		})
		if err != nil {
			t.Fatalf("CreateOrder: %v", err)
		}
		event := completedEvent(order, "evt_owner_mismatch", 400)
		event.OwnerAccountID = "hum_owner_2"
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "metadata_mismatch")
		if env.grants.callCount() != 0 {
			t.Fatal("owner mismatch must not grant")
		}
		if stored, _ := env.store.orderSnapshot(order.ID); stored.Status != StatusPending {
			t.Fatalf("order = %+v", stored)
		}
		record, _ := env.store.eventSnapshot(event.DedupeKey)
		if record.status != EventFailed || record.lastError != "metadata_mismatch" {
			t.Fatalf("event = %+v", record)
		}
	})
	t.Run("agent metadata compared only when both sides have agent", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", OwnerAccountID: "hum_owner_1", Quantity: 20, Provider: "waffo",
		})
		if err != nil {
			t.Fatalf("CreateOrder: %v", err)
		}
		event := completedEvent(order, "evt_owner_agent_tolerated", 400)
		event.AgentID = "agt_unrelated"
		if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
	})
	t.Run("both-present order rejects mismatched event agent", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
			BuyerAccountID: "hum_buyer_1", OwnerAccountID: "hum_owner_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
		})
		if err != nil {
			t.Fatalf("CreateOrder: %v", err)
		}
		event := completedEvent(order, "evt_both_agent_mismatch", 400)
		event.AgentID = "agt_other"
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "metadata_mismatch")
		if env.grants.callCount() != 0 {
			t.Fatal("agent mismatch must not grant")
		}
	})
}

func TestWebhookOwnerGrantFailureRetriesWithOwnerPayload(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
	order, err := env.svc.CreateOrder(context.Background(), CreateOrderInput{
		BuyerAccountID: "hum_buyer_1", OwnerAccountID: "hum_owner_1", Quantity: 20, Provider: "waffo",
	})
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	env.grants.failCount = 1
	env.grants.failErr = errors.New("mailbox unavailable")
	event := completedEvent(order, "evt_owner_retry", 400)
	expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 503, "grant_failed")
	stored, _ := env.store.orderSnapshot(order.ID)
	if stored.Status != StatusPaid || stored.GrantedAt != nil {
		t.Fatalf("order after grant failure = %+v", stored)
	}
	if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
		t.Fatalf("retry HandleWebhook: %v", err)
	}
	stored, _ = env.store.orderSnapshot(order.ID)
	if stored.Status != StatusGranted {
		t.Fatalf("order after retry = %+v", stored)
	}
	calls := env.grants.callsCopy()
	if len(calls) != 2 {
		t.Fatalf("grant calls = %d", len(calls))
	}
	for _, call := range calls {
		if call.OwnerAccountID != "hum_owner_1" || call.AgentID != "" || call.IdempotencyKey != "waffo:evt_owner_retry" {
			t.Fatalf("grant retry payload = %+v", call)
		}
	}
	if calls[0].IdempotencyKey != calls[1].IdempotencyKey {
		t.Fatalf("grant retries must reuse idempotency key: %+v", calls)
	}
	record, _ := env.store.eventSnapshot(event.DedupeKey)
	if record.status != EventProcessed || record.attempts != 2 {
		t.Fatalf("event after retry = %+v", record)
	}
}

func TestWebhookGrantFailureKeepsPaidAndRetrySucceeds(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
	order := env.createOrder(t, 20, "waffo")
	env.grants.failCount = 1
	env.grants.failErr = errors.New("mailbox internal detail")
	event := completedEvent(order, "evt_retry", 400)
	err := env.svc.HandleWebhook(context.Background(), event)
	apiErr := expectAPIError(t, err, 503, "grant_failed")
	if strings.Contains(apiErr.Message, "mailbox internal detail") {
		t.Fatalf("mailbox error detail leaked: %q", apiErr.Message)
	}
	stored, _ := env.store.orderSnapshot(order.ID)
	if stored.Status != StatusPaid || stored.PaidAt == nil || stored.GrantedAt != nil || stored.ProviderOrderID != "ORD_provider_1" {
		t.Fatalf("order after grant failure = %+v", stored)
	}
	record, _ := env.store.eventSnapshot(event.DedupeKey)
	if record.status != EventFailed || record.attempts != 1 || record.lastError != "grant_failed" || record.processedAt != nil {
		t.Fatalf("event after grant failure = %+v", record)
	}
	if env.grants.callCount() != 1 {
		t.Fatalf("grant calls = %d", env.grants.callCount())
	}

	if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
		t.Fatalf("retry HandleWebhook: %v", err)
	}
	stored, _ = env.store.orderSnapshot(order.ID)
	if stored.Status != StatusGranted || stored.GrantedAt == nil {
		t.Fatalf("order after retry = %+v", stored)
	}
	record, _ = env.store.eventSnapshot(event.DedupeKey)
	if record.status != EventProcessed || record.attempts != 2 || record.processedAt == nil || record.lastError != "" {
		t.Fatalf("event after retry = %+v", record)
	}
	calls := env.grants.callsCopy()
	if len(calls) != 2 || calls[0].IdempotencyKey != calls[1].IdempotencyKey {
		t.Fatalf("grant retries must reuse the idempotency key: %+v", calls)
	}
	if stored.Status == StatusGranted && env.grants.callCount() != 2 {
		t.Fatalf("unexpected grant count = %d", env.grants.callCount())
	}
}

func TestWebhookDifferentEventReusesFirstGrantKey(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
	order := env.createOrder(t, 20, "waffo")
	env.grants.failCount = 1
	first := completedEvent(order, "evt_first", 400)
	expectAPIError(t, env.svc.HandleWebhook(context.Background(), first), 503, "grant_failed")
	stored, _ := env.store.orderSnapshot(order.ID)
	if stored.Status != StatusPaid || stored.GrantIdempotencyKey != "waffo:evt_first" {
		t.Fatalf("order after first failure = %+v", stored)
	}

	// A different event id for the same paid order reuses the first event's
	// grant key, so mailbox idempotency prevents a second quota grant.
	second := completedEvent(order, "evt_second", 400)
	if err := env.svc.HandleWebhook(context.Background(), second); err != nil {
		t.Fatalf("second event: %v", err)
	}
	stored, _ = env.store.orderSnapshot(order.ID)
	if stored.Status != StatusGranted || stored.GrantIdempotencyKey != "waffo:evt_first" {
		t.Fatalf("order after second event = %+v", stored)
	}
	calls := env.grants.callsCopy()
	if len(calls) != 2 || calls[0].IdempotencyKey != "waffo:evt_first" || calls[1].IdempotencyKey != "waffo:evt_first" {
		t.Fatalf("grant calls must reuse the first event key: %+v", calls)
	}
	if record, ok := env.store.eventSnapshot(second.DedupeKey); !ok || record.status != EventProcessed {
		t.Fatalf("second event record = %+v, ok=%v", record, ok)
	}
	// A late redelivery of the first event is acknowledged without another grant.
	if err := env.svc.HandleWebhook(context.Background(), first); err != nil {
		t.Fatalf("late first event: %v", err)
	}
	if env.grants.callCount() != 2 {
		t.Fatalf("late first event must not grant again: %d", env.grants.callCount())
	}
	if record, ok := env.store.eventSnapshot(first.DedupeKey); !ok || record.status != EventProcessed {
		t.Fatalf("first event record = %+v, ok=%v", record, ok)
	}
}

func TestWebhookRecoversWhenGrantStateCommitFails(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
	order := env.createOrder(t, 20, "waffo")
	env.store.failMarkGrantedOnce = 1
	event := completedEvent(order, "evt_db_fail", 400)
	if err := env.svc.HandleWebhook(context.Background(), event); err == nil {
		t.Fatal("first attempt must fail while order state is not committed")
	}
	stored, _ := env.store.orderSnapshot(order.ID)
	if stored.Status != StatusPaid {
		t.Fatalf("order = %+v, want still paid", stored)
	}
	record, _ := env.store.eventSnapshot(event.DedupeKey)
	if record.status != EventProcessing {
		t.Fatalf("event = %+v, want processing", record)
	}
	if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
		t.Fatalf("retry HandleWebhook: %v", err)
	}
	stored, _ = env.store.orderSnapshot(order.ID)
	if stored.Status != StatusGranted {
		t.Fatalf("order after retry = %+v", stored)
	}
	calls := env.grants.callsCopy()
	if len(calls) != 2 || calls[0].IdempotencyKey != calls[1].IdempotencyKey {
		t.Fatalf("grant retry = %+v", calls)
	}
	if record, _ := env.store.eventSnapshot(event.DedupeKey); record.status != EventProcessed || record.attempts != 2 {
		t.Fatalf("event after retry = %+v", record)
	}
}

func TestWebhookRecoversWhenProcessedMarkerFails(t *testing.T) {
	env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
	order := env.createOrder(t, 20, "waffo")
	env.store.failMarkProcessedOnce = 1
	event := completedEvent(order, "evt_marker_fail", 400)
	if err := env.svc.HandleWebhook(context.Background(), event); err == nil {
		t.Fatal("first attempt must fail while event marker is not committed")
	}
	stored, _ := env.store.orderSnapshot(order.ID)
	if stored.Status != StatusGranted {
		t.Fatalf("order = %+v, want granted", stored)
	}
	if env.grants.callCount() != 1 {
		t.Fatalf("grant calls = %d", env.grants.callCount())
	}
	if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
		t.Fatalf("retry HandleWebhook: %v", err)
	}
	if env.grants.callCount() != 1 {
		t.Fatalf("retry after granted must not call mailbox again: %d", env.grants.callCount())
	}
	if record, _ := env.store.eventSnapshot(event.DedupeKey); record.status != EventProcessed {
		t.Fatalf("event after retry = %+v", record)
	}
}

func TestWebhookValidatesAmountCurrencyMetadataAndOrder(t *testing.T) {
	base := func(t *testing.T) (*testEnv, Order, provider.WebhookEvent) {
		t.Helper()
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order := env.createOrder(t, 20, "waffo")
		return env, order, completedEvent(order, "evt_1", 400)
	}
	t.Run("underpayment", func(t *testing.T) {
		env, order, event := base(t)
		event.AmountCents = int64Ptr(399)
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "amount_mismatch")
		stored, _ := env.store.orderSnapshot(order.ID)
		if stored.Status != StatusPending || stored.PaidAt != nil {
			t.Fatalf("order = %+v", stored)
		}
		record, _ := env.store.eventSnapshot(event.DedupeKey)
		if record.status != EventFailed || record.lastError != "amount_mismatch" || record.attempts != 1 {
			t.Fatalf("event = %+v", record)
		}
		if env.grants.callCount() != 0 {
			t.Fatal("underpaid event must not grant")
		}
	})
	t.Run("overpayment is accepted", func(t *testing.T) {
		env, order, event := base(t)
		event.AmountCents = int64Ptr(450)
		if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
			t.Fatalf("overpayment: %v", err)
		}
		if stored, _ := env.store.orderSnapshot(order.ID); stored.Status != StatusGranted {
			t.Fatalf("order = %+v", stored)
		}
		if env.grants.callCount() != 1 {
			t.Fatalf("grant calls = %d", env.grants.callCount())
		}
	})
	t.Run("missing amount", func(t *testing.T) {
		env, _, event := base(t)
		event.AmountCents = nil
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "amount_mismatch")
		if env.grants.callCount() != 0 {
			t.Fatal("missing amount must not grant")
		}
	})
	t.Run("currency mismatch", func(t *testing.T) {
		env, order, event := base(t)
		event.Currency = "EUR"
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "currency_mismatch")
		if stored, _ := env.store.orderSnapshot(order.ID); stored.Status != StatusPending {
			t.Fatalf("order = %+v", stored)
		}
		if env.grants.callCount() != 0 {
			t.Fatal("currency mismatch must not grant")
		}
	})
	t.Run("empty currency", func(t *testing.T) {
		env, _, event := base(t)
		event.Currency = ""
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "currency_mismatch")
	})
	t.Run("agent metadata mismatch", func(t *testing.T) {
		env, _, event := base(t)
		event.AgentID = "agt_other"
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "metadata_mismatch")
		if env.grants.callCount() != 0 {
			t.Fatal("agent mismatch must not grant")
		}
	})
	t.Run("quantity metadata mismatch", func(t *testing.T) {
		env, _, event := base(t)
		event.Quantity = 21
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "metadata_mismatch")
		if env.grants.callCount() != 0 {
			t.Fatal("quantity mismatch must not grant")
		}
	})
	t.Run("provider mismatch", func(t *testing.T) {
		env, order, event := base(t)
		event.Provider = provider.NameCreem
		event.EventType = "checkout.completed"
		event.DedupeKey = "creem:checkout.completed:evt_cross"
		event.IdempotencyKey = "creem:evt_cross"
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "provider_mismatch")
		if stored, _ := env.store.orderSnapshot(order.ID); stored.Status != StatusPending {
			t.Fatalf("order = %+v", stored)
		}
		if env.grants.callCount() != 0 {
			t.Fatal("provider mismatch must not grant")
		}
	})
	t.Run("unknown order", func(t *testing.T) {
		env, order, event := base(t)
		event.OrderID = "mord_ffffffffffffffffffffffffffffffff"
		event.DedupeKey = "waffo:order.completed:evt_unknown_order"
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 404, "order_not_found")
		if stored, _ := env.store.orderSnapshot(order.ID); stored.Status != StatusPending {
			t.Fatalf("existing order must stay pending: %+v", stored)
		}
		if env.grants.callCount() != 0 {
			t.Fatal("unknown order must not grant")
		}
		record, ok := env.store.eventSnapshot(event.DedupeKey)
		if !ok || record.status != EventFailed || record.lastError != "order_not_found" {
			t.Fatalf("event = %+v, ok=%v", record, ok)
		}
	})
	t.Run("incomplete verified event", func(t *testing.T) {
		env, _, event := base(t)
		event.EventID = ""
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 400, "invalid_event")
		if len(env.store.trace) != 2 {
			t.Fatalf("incomplete event must not touch events table: %v", env.store.trace)
		}
	})
}

func TestWebhookRejectsRefundedOrderAndProviderOrderMismatch(t *testing.T) {
	t.Run("refunded order", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order := env.createOrder(t, 20, "waffo")
		env.store.setOrderStatus(order.ID, StatusRefunded)
		event := completedEvent(order, "evt_refunded", 400)
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), event), 409, "order_refunded")
		if env.grants.callCount() != 0 {
			t.Fatal("refunded order must not grant")
		}
		if stored, _ := env.store.orderSnapshot(order.ID); stored.Status != StatusRefunded {
			t.Fatalf("order status changed: %+v", stored)
		}
	})
	t.Run("different provider order after payment", func(t *testing.T) {
		env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
		order := env.createOrder(t, 20, "waffo")
		env.grants.failCount = 1
		first := completedEvent(order, "evt_first", 400)
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), first), 503, "grant_failed")
		if stored, _ := env.store.orderSnapshot(order.ID); stored.Status != StatusPaid || stored.ProviderOrderID != "ORD_provider_1" {
			t.Fatalf("order = %+v", stored)
		}
		second := completedEvent(order, "evt_second", 400)
		second.ProviderOrderID = "ORD_provider_2"
		expectAPIError(t, env.svc.HandleWebhook(context.Background(), second), 409, "provider_order_mismatch")
		if env.grants.callCount() != 1 {
			t.Fatalf("mismatched provider order must not grant: %d", env.grants.callCount())
		}
		record, _ := env.store.eventSnapshot(second.DedupeKey)
		if record.status != EventFailed || record.lastError != "provider_order_mismatch" {
			t.Fatalf("event = %+v", record)
		}
	})
}

func TestWebhookAcceptsLatePaymentForFailedAndExpiredOrders(t *testing.T) {
	for _, initialStatus := range []string{StatusFailed, StatusExpired} {
		t.Run(initialStatus, func(t *testing.T) {
			env := newTestEnv(t, []provider.Name{provider.NameWaffo}, nil)
			order := env.createOrder(t, 20, "waffo")
			if initialStatus == StatusExpired {
				env.store.setOrderStatus(order.ID, StatusExpired)
			} else {
				env.store.setOrderStatus(order.ID, StatusFailed)
			}
			event := completedEvent(order, "evt_late", 400)
			if err := env.svc.HandleWebhook(context.Background(), event); err != nil {
				t.Fatalf("late valid webhook: %v", err)
			}
			stored, _ := env.store.orderSnapshot(order.ID)
			if stored.Status != StatusGranted || stored.PaidAt == nil || stored.GrantedAt == nil {
				t.Fatalf("order = %+v", stored)
			}
			if env.grants.callCount() != 1 {
				t.Fatalf("grant calls = %d", env.grants.callCount())
			}
		})
	}
}

func TestServiceOptionsValidation(t *testing.T) {
	store := newFakeStore()
	grants := &fakeGrants{}
	if _, err := New(Options{}); err == nil {
		t.Fatal("missing store/grants must fail")
	}
	if _, err := New(Options{Store: store}); err == nil {
		t.Fatal("missing grants must fail")
	}
	if _, err := New(Options{Store: store, Grants: grants, UnitPriceCents: -1}); err == nil {
		t.Fatal("negative unit price must fail")
	}
	if _, err := New(Options{Store: store, Grants: grants, MinQuantity: 10, MaxQuantity: 5}); err == nil {
		t.Fatal("max below min must fail")
	}
	if _, err := New(Options{Store: store, Grants: grants, TermMonths: 121}); err == nil {
		t.Fatal("term over 120 months must fail")
	}
	if _, err := New(Options{Store: store, Grants: grants, Currency: "EUR"}); err == nil {
		t.Fatal("non-USD currency must fail")
	}
	svc, err := New(Options{Store: store, Grants: grants, Currency: ""})
	if err != nil || svc.Catalog().UnitPriceUSD != "0.20" || svc.Catalog().Currency != "USD" {
		t.Fatalf("defaults: svc=%v err=%v", svc, err)
	}
}

func int64Ptr(value int64) *int64 { return &value }
