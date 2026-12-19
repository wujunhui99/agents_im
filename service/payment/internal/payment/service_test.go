package payment

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/money"
	"github.com/wujunhui99/agents_im/service/payment/internal/provider"
	"github.com/wujunhui99/agents_im/service/payment/internal/store"
)

type memoryEvent struct {
	status    string
	claimedAt time.Time
	attempts  int
}

type memoryRepo struct {
	mu     sync.Mutex
	topups map[string]*store.Topup
	events map[string]*memoryEvent
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{topups: map[string]*store.Topup{}, events: map[string]*memoryEvent{}}
}

func cloneTopup(in *store.Topup) *store.Topup {
	if in == nil {
		return nil
	}
	out := *in
	if in.ProviderMetadata != nil {
		out.ProviderMetadata = make(map[string]string, len(in.ProviderMetadata))
		for k, v := range in.ProviderMetadata {
			out.ProviderMetadata[k] = v
		}
	}
	if in.ExpiresAt != nil {
		t := *in.ExpiresAt
		out.ExpiresAt = &t
	}
	if in.CompletedAt != nil {
		t := *in.CompletedAt
		out.CompletedAt = &t
	}
	return &out
}

func (m *memoryRepo) InsertTopup(_ context.Context, t *store.Topup) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.topups[t.ID]; exists {
		return errors.New("duplicate topup")
	}
	m.topups[t.ID] = cloneTopup(t)
	return nil
}

func (m *memoryRepo) GetTopup(_ context.Context, id string) (*store.Topup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.topups[id]
	if !ok {
		return nil, &store.ErrNotFound{ID: id}
	}
	return cloneTopup(t), nil
}

func (m *memoryRepo) ClaimEvent(_ context.Context, key, _, _, _ string, now time.Time) (store.EventClaimState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	event, exists := m.events[key]
	if !exists {
		m.events[key] = &memoryEvent{status: "processing", claimedAt: now, attempts: 1}
		return store.ClaimAcquired, nil
	}
	if event.status == "processed" {
		return store.ClaimAlreadyProcessed, nil
	}
	if now.Sub(event.claimedAt) < 2*time.Minute {
		return store.ClaimInProgress, nil
	}
	event.claimedAt = now
	event.attempts++
	return store.ClaimAcquired, nil
}

func (m *memoryRepo) MarkEventProcessed(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if event, ok := m.events[key]; ok {
		event.status = "processed"
	}
	return nil
}

func (m *memoryRepo) ReleaseEventClaim(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if event, ok := m.events[key]; ok && event.status == "processing" {
		delete(m.events, key)
	}
	return nil
}

func (m *memoryRepo) FinishEvent(_ context.Context, key string, topup *store.FinalizeTopup) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if topup != nil {
		t, ok := m.topups[topup.TopupID]
		if !ok {
			return &store.ErrNotFound{ID: topup.TopupID}
		}
		t.Status = store.StatusCompleted
		if topup.OrderID != "" {
			t.OrderID = topup.OrderID
		}
		if topup.PaymentID != "" {
			t.PaymentID = topup.PaymentID
		}
		completed := topup.CompletedAt
		t.CompletedAt = &completed
	}
	if event, ok := m.events[key]; ok {
		event.status = "processed"
	}
	return nil
}

func (m *memoryRepo) ListPendingAlipayTopups(_ context.Context, limit int) ([]*store.Topup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*store.Topup
	for _, t := range m.topups {
		if t.Provider == "alipay" && t.Status == store.StatusPending {
			out = append(out, cloneTopup(t))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memoryRepo) Ping(context.Context) error { return nil }
func (m *memoryRepo) Close()                     {}

type stubProvider struct {
	name                 provider.Name
	currency             string
	supportsSubscription bool
	topupCalls           []provider.CheckoutInput
	subCalls             []provider.CheckoutInput
	topupErr             error
	subErr               error
	verify               func([]byte, http.Header) provider.WebhookResult
	queryOutcome         provider.AlipayQueryOutcome
	queryErr             error
}

func (p *stubProvider) Name() provider.Name        { return p.name }
func (p *stubProvider) Currency() string           { return p.currency }
func (p *stubProvider) SupportsSubscription() bool { return p.supportsSubscription }

func (p *stubProvider) CreateTopupCheckout(_ context.Context, in provider.CheckoutInput) (provider.CheckoutResult, error) {
	p.topupCalls = append(p.topupCalls, in)
	if p.topupErr != nil {
		return provider.CheckoutResult{}, p.topupErr
	}
	return provider.CheckoutResult{
		CheckoutURL: "https://" + string(p.name) + ".test/checkout/" + in.ID,
		ExpiresAt:   "2026-12-19T12:00:00.000Z", SessionID: "sess_" + in.ID,
	}, nil
}

func (p *stubProvider) CreateSubscriptionCheckout(_ context.Context, in provider.CheckoutInput) (provider.CheckoutResult, error) {
	p.subCalls = append(p.subCalls, in)
	if p.subErr != nil {
		return provider.CheckoutResult{}, p.subErr
	}
	return provider.CheckoutResult{
		CheckoutURL: "https://" + string(p.name) + ".test/subscription/" + in.ID,
		ExpiresAt:   "2026-12-19T12:00:00.000Z", SessionID: "sess_" + in.ID,
	}, nil
}

func (p *stubProvider) VerifyAndParseWebhook(raw []byte, headers http.Header) provider.WebhookResult {
	if p.verify != nil {
		return p.verify(raw, headers)
	}
	return provider.WebhookResult{Status: 400, Error: "no_verify_configured"}
}

func (p *stubProvider) QueryTopup(context.Context, provider.CheckoutInput) (provider.AlipayQueryOutcome, error) {
	return p.queryOutcome, p.queryErr
}

type fakeCredit struct {
	mu       sync.Mutex
	calls    []CreditGrant
	failures int
}

func (f *fakeCredit) Grant(_ context.Context, in CreditGrant) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.failures > 0 {
		f.failures--
		return errors.New("credit service unavailable")
	}
	return nil
}

func (f *fakeCredit) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type harness struct {
	svc       *Service
	repo      *memoryRepo
	credit    *fakeCredit
	providers map[provider.Name]*stubProvider
	router    *provider.Router
	dir       string
	now       time.Time
}

func newHarness(t *testing.T, active string) *harness {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "provider"), []byte(active), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "strategy"), []byte("single"), 0o600); err != nil {
		t.Fatal(err)
	}
	providers := map[provider.Name]*stubProvider{
		provider.NameCreem:  {name: provider.NameCreem, currency: "USD", supportsSubscription: true},
		provider.NameWaffo:  {name: provider.NameWaffo, currency: "USD", supportsSubscription: true},
		provider.NameAlipay: {name: provider.NameAlipay, currency: "CNY", supportsSubscription: false},
	}
	byName := map[provider.Name]provider.Provider{}
	for name, p := range providers {
		byName[name] = p
	}
	router := provider.NewRouter(byName, dir, "", provider.NameWaffo)
	rate, err := money.ParseRate("6.70")
	if err != nil {
		t.Fatal(err)
	}
	repo := newMemoryRepo()
	credit := &fakeCredit{}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	svc := NewService(Options{
		Repo: repo, Router: router, Credit: credit, PointsPerUSD: 200, MaxTopupUSD: 500,
		USDToCNY: rate, CheckoutExpiresSeconds: 7200,
		SuccessURLUAT: "https://uat.agtim.xyz/me/credit", SuccessURLProd: "https://agtim.xyz/me/credit",
		Now: func() time.Time { return now }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return &harness{svc: svc, repo: repo, credit: credit, providers: providers, router: router, dir: dir, now: now}
}

func (h *harness) setActive(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.dir, "provider"), []byte(name), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutRouterSwitchIsEffectiveOnNextRequest(t *testing.T) {
	h := newHarness(t, "creem")
	ctx := context.Background()
	req := CheckoutRequest{BuyerIdentity: "hum_test", BuyerEmail: "b@example.test", Environment: "uat",
		Origin: "https://uat.agtim.xyz", AmountUSD: "1.05"}

	resp, svcErr := h.svc.CreateCheckout(ctx, req)
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	if resp.Provider != "creem" || resp.Currency != "USD" || resp.AmountUSD != "1.05" || resp.AmountCNY != "7.04" || resp.CreditAmount != "210" {
		t.Fatalf("creem response = %+v", resp)
	}
	if !strings.HasPrefix(resp.CheckoutURL, "https://creem.test/checkout/") || !strings.HasPrefix(resp.TopupID, "topup_") {
		t.Fatalf("creem url/id = %+v", resp)
	}
	topup, _ := h.repo.GetTopup(ctx, resp.TopupID)
	if topup.Provider != "creem" || topup.PointsPerUSD != 200 || topup.USDToCNY != "6.70" || topup.AmountCNY != "7.04" || topup.Currency != "USD" {
		t.Fatalf("stored creem topup = %+v", topup)
	}
	call := h.providers[provider.NameCreem].topupCalls[0]
	if call.SuccessURL != "https://uat.agtim.xyz/me/credit" || call.Metadata["credit_amount"] != "210" ||
		call.Metadata["amount_usd"] != "1.05" || call.Metadata["buyer_identity"] != "hum_test" ||
		call.Metadata["environment"] != "uat" || call.Metadata["topup_id"] != resp.TopupID {
		t.Fatalf("creem checkout input = %+v", call)
	}

	// Switch ConfigMap provider: the very next checkout must use Waffo (no restart).
	h.setActive(t, "waffo")
	resp2, svcErr := h.svc.CreateCheckout(ctx, req)
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	if resp2.Provider != "waffo" || resp2.Currency != "USD" || !strings.HasPrefix(resp2.CheckoutURL, "https://waffo.test/checkout/") {
		t.Fatalf("waffo response = %+v", resp2)
	}

	// Then Alipay: CNY is charged, points stay USD*200, amount follows 6.70.
	h.setActive(t, "alipay")
	resp3, svcErr := h.svc.CreateCheckout(ctx, req)
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	if resp3.Provider != "alipay" || resp3.Currency != "CNY" || resp3.AmountCNY != "7.04" || resp3.CreditAmount != "210" {
		t.Fatalf("alipay response = %+v", resp3)
	}
	if resp3.CheckoutURL != "https://alipay.test/checkout/"+resp3.TopupID {
		t.Fatalf("alipay checkout url = %q", resp3.CheckoutURL)
	}
	if got := len(h.providers[provider.NameWaffo].topupCalls); got != 1 {
		t.Fatalf("waffo should have exactly one call, got %d", got)
	}
	if got := len(h.providers[provider.NameAlipay].topupCalls); got != 1 {
		t.Fatalf("alipay should have exactly one call, got %d", got)
	}

	health := h.svc.Health("test")
	if health.Provider != "alipay" || health.Strategy != "single" || health.Currency != "CNY" ||
		health.USDToCNY != "6.70" || health.PointsPerUSD != 200 || health.ProviderCurrency["alipay"] != "CNY" ||
		health.ProviderCurrency["creem"] != "USD" || health.ProviderCurrency["waffo"] != "USD" {
		t.Fatalf("health = %+v", health)
	}
}

func TestAlipaySubscriptionIsRejectedExplicitlyWithoutFallback(t *testing.T) {
	h := newHarness(t, "alipay")
	resp, svcErr := h.svc.CreateSubscription(context.Background(), CheckoutRequest{
		BuyerIdentity: "hum_test", Plan: "starter", Environment: "uat",
	})
	if svcErr == nil || svcErr.Status != 400 || svcErr.Code != "alipay_subscription_unsupported" {
		t.Fatalf("alipay subscription error = %+v resp=%+v", svcErr, resp)
	}
	if len(h.repo.topups) != 0 {
		t.Fatalf("alipay subscription must not create a topup")
	}
	if len(h.providers[provider.NameAlipay].subCalls) != 0 || len(h.providers[provider.NameCreem].subCalls) != 0 || len(h.providers[provider.NameWaffo].subCalls) != 0 {
		t.Fatalf("alipay subscription must never fall back to another provider")
	}
}

func TestSubscriptionUsesConfiguredProviderAndStoresPlan(t *testing.T) {
	h := newHarness(t, "creem")
	resp, svcErr := h.svc.CreateSubscription(context.Background(), CheckoutRequest{
		BuyerIdentity: "hum_test", BuyerEmail: "b@example.test", Plan: "Pro", Environment: "uat",
	})
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	if resp.Provider != "creem" || resp.CreditAmount != "12000" || resp.AmountUSD != "59.90" || resp.Currency != "USD" {
		t.Fatalf("subscription response = %+v", resp)
	}
	call := h.providers[provider.NameCreem].subCalls[0]
	if call.Plan != "pro" || call.AmountCents != 5990 || call.Metadata["subscription_id"] != resp.TopupID ||
		call.Metadata["credits"] != "12000" || call.Metadata["plan"] != "pro" {
		t.Fatalf("subscription input = %+v", call)
	}
	topup, _ := h.repo.GetTopup(context.Background(), resp.TopupID)
	if topup.Kind != store.KindSubscription || topup.Plan != "pro" || topup.CreditAmount != 12000 || topup.Status != store.StatusPending {
		t.Fatalf("stored subscription = %+v", topup)
	}
}

func TestCreateCheckoutValidationErrors(t *testing.T) {
	h := newHarness(t, "creem")
	if _, svcErr := h.svc.CreateCheckout(context.Background(), CheckoutRequest{AmountUSD: "1.00"}); svcErr == nil || svcErr.Status != 400 || svcErr.Code != "buyer_identity is required" {
		t.Fatalf("buyer identity error = %+v", svcErr)
	}
	_, svcErr := h.svc.CreateCheckout(context.Background(), CheckoutRequest{BuyerIdentity: "hum_1", AmountUSD: "1.234"})
	if svcErr == nil || svcErr.Status != 400 || svcErr.Code != "invalid_amount_usd" || svcErr.Reason != "precision" || svcErr.MaxUSD != 500 {
		t.Fatalf("invalid amount error = %+v", svcErr)
	}
	if _, svcErr := h.svc.CreateSubscription(context.Background(), CheckoutRequest{BuyerIdentity: "hum_1", Plan: "bogus"}); svcErr == nil || svcErr.Code != "invalid plan" {
		t.Fatalf("invalid plan = %+v", svcErr)
	}
}

func TestCheckoutRouterConfigErrorAndProviderUnavailable(t *testing.T) {
	h := newHarness(t, "stripe")
	if _, svcErr := h.svc.CreateCheckout(context.Background(), CheckoutRequest{BuyerIdentity: "hum_1", AmountUSD: "1.00"}); svcErr == nil || svcErr.Status != 503 || svcErr.Code != "payment_router_config_error" {
		t.Fatalf("router error = %+v", svcErr)
	}
	h.setActive(t, "alipay")
	// Remove the provider from the router to simulate missing credentials.
	delete(h.providers, provider.NameAlipay)
	byName := map[provider.Name]provider.Provider{}
	for name, p := range h.providers {
		byName[name] = p
	}
	h.svc.router = provider.NewRouter(byName, h.dir, "", provider.NameWaffo)
	if _, svcErr := h.svc.CreateCheckout(context.Background(), CheckoutRequest{BuyerIdentity: "hum_1", AmountUSD: "1.00"}); svcErr == nil || svcErr.Status != 503 || svcErr.Code != "payment_provider_unavailable" {
		t.Fatalf("unavailable error = %+v", svcErr)
	}
}

func TestWebhookIdempotencyGrantsOnceAndReplayIsNoop(t *testing.T) {
	h := newHarness(t, "creem")
	ctx := context.Background()
	resp, svcErr := h.svc.CreateCheckout(ctx, CheckoutRequest{BuyerIdentity: "hum_1", AmountUSD: "1.00", Environment: "uat"})
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	event := provider.WebhookEvent{
		Provider: provider.NameCreem, Type: provider.EventTopupCompleted, DedupeKey: "creem:evt_1",
		EventType: "checkout.completed", EventID: "evt_1", TopupID: resp.TopupID,
		OrderID: "ord_1", PaymentID: "pay_1", Reason: "creem:ord_1",
	}
	h.providers[provider.NameCreem].verify = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{OK: true, Event: event}
	}
	res := h.svc.HandleWebhook(ctx, provider.NameCreem, []byte("signed"), http.Header{})
	if res.Status != 200 || res.Error != "" {
		t.Fatalf("webhook result = %+v", res)
	}
	if h.credit.count() != 1 {
		t.Fatalf("credit calls = %d, want 1", h.credit.count())
	}
	grant := h.credit.calls[0]
	expectedExpiry := money.TopUpExpiresAt(h.now).UTC().Format(time.RFC3339)
	if grant.OwnerType != "user" || grant.OwnerID != "hum_1" || grant.Currency != "USD" || grant.Amount != "1.00" ||
		grant.GrantKind != "expiring" || grant.ExpiresAt != expectedExpiry || grant.Reason != "creem:ord_1" ||
		grant.IdempotencyKey != "creem:evt_1" || grant.OperatorID != "payment" {
		t.Fatalf("credit grant = %+v (expiry want %s)", grant, expectedExpiry)
	}
	topup, _ := h.repo.GetTopup(ctx, resp.TopupID)
	if topup.Status != store.StatusCompleted || topup.OrderID != "ord_1" || topup.PaymentID != "pay_1" || topup.CompletedAt == nil {
		t.Fatalf("completed topup = %+v", topup)
	}
	// Replay of the same provider event: 200, no second grant.
	res = h.svc.HandleWebhook(ctx, provider.NameCreem, []byte("signed"), http.Header{})
	if res.Status != 200 || h.credit.count() != 1 {
		t.Fatalf("replay result=%+v credit_calls=%d", res, h.credit.count())
	}
}

func TestWebhookProviderMismatchRejectedAndCreditFailureIsRetryable(t *testing.T) {
	h := newHarness(t, "creem")
	ctx := context.Background()
	resp, svcErr := h.svc.CreateCheckout(ctx, CheckoutRequest{BuyerIdentity: "hum_1", AmountUSD: "1.00", Environment: "uat"})
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	waffoEvent := provider.WebhookEvent{
		Provider: provider.NameWaffo, Type: provider.EventTopupCompleted, DedupeKey: "order.completed:evt_mismatch",
		EventType: "order.completed", EventID: "evt_mismatch", TopupID: resp.TopupID, Reason: "waffo:ord",
	}
	h.providers[provider.NameWaffo].verify = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{OK: true, Event: waffoEvent}
	}
	if res := h.svc.HandleWebhook(ctx, provider.NameWaffo, []byte("x"), http.Header{}); res.Status != 400 || res.Error != "provider_mismatch" {
		t.Fatalf("provider mismatch = %+v", res)
	}
	if h.credit.count() != 0 {
		t.Fatalf("provider mismatch must not grant")
	}
	if _, exists := h.repo.events["order.completed:evt_mismatch"]; exists {
		t.Fatalf("rejected event claim must be released for retry")
	}

	creemEvent := provider.WebhookEvent{
		Provider: provider.NameCreem, Type: provider.EventTopupCompleted, DedupeKey: "creem:evt_retry",
		EventType: "checkout.completed", EventID: "evt_retry", TopupID: resp.TopupID, Reason: "creem:ord_retry",
	}
	h.providers[provider.NameCreem].verify = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{OK: true, Event: creemEvent}
	}
	h.credit.failures = 1
	if res := h.svc.HandleWebhook(ctx, provider.NameCreem, []byte("x"), http.Header{}); res.Status != 503 || res.Error != "credit_grant_failed" {
		t.Fatalf("credit failure = %+v", res)
	}
	if topup, _ := h.repo.GetTopup(ctx, resp.TopupID); topup.Status != store.StatusPending {
		t.Fatalf("credit failure must leave topup pending: %+v", topup)
	}
	res := h.svc.HandleWebhook(ctx, provider.NameCreem, []byte("x"), http.Header{})
	if res.Status != 200 {
		t.Fatalf("retry result = %+v", res)
	}
	if h.credit.count() != 2 || h.credit.calls[0].IdempotencyKey != "creem:evt_retry" || h.credit.calls[1].IdempotencyKey != "creem:evt_retry" {
		t.Fatalf("retry must reuse the same idempotency key: %+v", h.credit.calls)
	}
	if topup, _ := h.repo.GetTopup(ctx, resp.TopupID); topup.Status != store.StatusCompleted {
		t.Fatalf("retry must complete topup: %+v", topup)
	}
}

func TestSubscriptionGrantWorksWithoutLocalTopupAndIsIdempotent(t *testing.T) {
	h := newHarness(t, "creem")
	ctx := context.Background()
	event := provider.WebhookEvent{
		Provider: provider.NameCreem, Type: provider.EventSubscriptionGrant, DedupeKey: "creem:evt_sub",
		EventType: "subscription.paid", EventID: "evt_sub", OwnerID: "hum_2", Points: "4000",
		Environment: provider.EnvUAT, ExpiresAt: "2026-05-01T00:00:00.000Z", Reason: "creem-sub:obj_1",
	}
	h.providers[provider.NameCreem].verify = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{OK: true, Event: event}
	}
	if res := h.svc.HandleWebhook(ctx, provider.NameCreem, []byte("x"), http.Header{}); res.Status != 200 {
		t.Fatalf("subscription webhook = %+v", res)
	}
	if h.credit.count() != 1 {
		t.Fatalf("grant calls = %d", h.credit.count())
	}
	g := h.credit.calls[0]
	if g.OwnerID != "hum_2" || g.Amount != "20.00" || g.Currency != "USD" || g.ExpiresAt != event.ExpiresAt ||
		g.IdempotencyKey != "creem:evt_sub" || g.Reason != "creem-sub:obj_1" {
		t.Fatalf("subscription grant = %+v", g)
	}
	if res := h.svc.HandleWebhook(ctx, provider.NameCreem, []byte("x"), http.Header{}); res.Status != 200 || h.credit.count() != 1 {
		t.Fatalf("subscription replay must be a noop: %+v calls=%d", res, h.credit.count())
	}
}

func TestAlipayWebhookAmountMustMatchStoredCNYAmount(t *testing.T) {
	h := newHarness(t, "alipay")
	ctx := context.Background()
	resp, svcErr := h.svc.CreateCheckout(ctx, CheckoutRequest{BuyerIdentity: "hum_3", AmountUSD: "1.00", Environment: "uat"})
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	event := provider.WebhookEvent{
		Provider: provider.NameAlipay, Type: provider.EventTopupCompleted, DedupeKey: "alipay:notify:n1",
		EventType: "alipay.notify.TRADE_SUCCESS", EventID: "trade_1", TopupID: resp.TopupID,
		OrderID: "trade_1", PaymentID: "trade_1", Reason: "alipay:trade_1", AmountCNY: "6.71", Currency: "CNY",
	}
	h.providers[provider.NameAlipay].verify = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{OK: true, Event: event}
	}
	if res := h.svc.HandleWebhook(ctx, provider.NameAlipay, []byte("x"), http.Header{}); res.Status != 400 || res.Error != "amount_mismatch" {
		t.Fatalf("amount mismatch = %+v", res)
	}
	if h.credit.count() != 0 {
		t.Fatalf("amount mismatch must not grant")
	}
	event.AmountCNY = "6.70"
	if res := h.svc.HandleWebhook(ctx, provider.NameAlipay, []byte("x"), http.Header{}); res.Status != 200 {
		t.Fatalf("matching amount = %+v", res)
	}
	if h.credit.count() != 1 || h.credit.calls[0].Amount != "1.00" || h.credit.calls[0].IdempotencyKey != "alipay:trade_1" {
		t.Fatalf("alipay credit grant = %+v", h.credit.calls)
	}
	if topup, _ := h.repo.GetTopup(ctx, resp.TopupID); topup.Status != store.StatusCompleted {
		t.Fatalf("alipay topup = %+v", topup)
	}
}

func TestSyncAlipayTopupUsesActiveQueryAndGrantsIdempotently(t *testing.T) {
	h := newHarness(t, "alipay")
	ctx := context.Background()
	resp, svcErr := h.svc.CreateCheckout(ctx, CheckoutRequest{BuyerIdentity: "hum_4", AmountUSD: "1.05", Environment: "uat"})
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	h.providers[provider.NameAlipay].queryOutcome = provider.AlipayQueryOutcome{
		Paid: true, TradeStatus: "TRADE_SUCCESS", TradeNo: "trade_query_1",
		Event: &provider.WebhookEvent{
			Provider: provider.NameAlipay, Type: provider.EventTopupCompleted, DedupeKey: "alipay:query:trade_query_1",
			EventType: "alipay.trade.query", EventID: "trade_query_1", TopupID: resp.TopupID,
			OrderID: "trade_query_1", PaymentID: "trade_query_1", Reason: "alipay:trade_query_1",
			AmountCNY: "7.04", Currency: "CNY",
		},
	}
	updated, svcErr := h.svc.SyncAlipayTopup(ctx, resp.TopupID)
	if svcErr != nil {
		t.Fatal(svcErr)
	}
	if updated.Status != store.StatusCompleted || h.credit.count() != 1 || h.credit.calls[0].Amount != "1.05" {
		t.Fatalf("sync topup = %+v credit=%+v", updated, h.credit.calls)
	}
	if _, svcErr := h.svc.SyncAlipayTopup(ctx, resp.TopupID); svcErr != nil {
		t.Fatal(svcErr)
	}
	if h.credit.count() != 1 {
		t.Fatalf("completed topup sync must not grant again: calls=%d", h.credit.count())
	}
}
