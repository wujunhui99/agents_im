// Package payment orchestrates the HTTP edge, provider router, PostgreSQL
// ledger and the CreditService gRPC client. Provider implementations never
// grant credits themselves; this package applies normalized webhook events
// idempotently.
package payment

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/payment/internal/money"
	"github.com/wujunhui99/agents_im/service/payment/internal/provider"
	"github.com/wujunhui99/agents_im/service/payment/internal/store"
)

// CreditGrant is the payment-side credit grant request. The gRPC adapter maps
// it to CreditService.Grant.
type CreditGrant struct {
	OwnerType      string
	OwnerID        string
	Currency       string
	Amount         string
	GrantKind      string
	ExpiresAt      string
	Reason         string
	IdempotencyKey string
	OperatorID     string
}

// CreditGranter is the payment -> credit boundary (gRPC in production).
type CreditGranter interface {
	Grant(ctx context.Context, in CreditGrant) error
}

// Error is an HTTP-mappable error with the same error codes as the Node BFF
// where those codes are part of the browser contract.
type Error struct {
	Status  int
	Code    string
	Message string
	Reason  string
	MinUSD  int64
	MaxUSD  int64
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// CheckoutRequest is shared by the HTTP and gRPC edges.
type CheckoutRequest struct {
	BuyerIdentity string
	BuyerEmail    string
	Environment   string
	Origin        string
	AmountUSD     any
	CreditAmount  any
	Plan          string
}

// CheckoutResponse keeps the legacy response fields and adds the currency
// information used by the three-provider UAT.
type CheckoutResponse struct {
	TopupID      string `json:"topup_id"`
	CheckoutURL  string `json:"checkout_url"`
	ExpiresAt    string `json:"expires_at,omitempty"`
	AmountUSD    string `json:"amount_usd,omitempty"`
	AmountCNY    string `json:"amount_cny,omitempty"`
	CreditAmount string `json:"credit_amount,omitempty"`
	Currency     string `json:"currency,omitempty"`
	Provider     string `json:"provider"`
}

// Options wires the service.
type Options struct {
	Repo                   store.Repository
	Router                 *provider.Router
	Credit                 CreditGranter
	PointsPerUSD           int64
	MaxTopupUSD            int64
	USDToCNY               money.Rate
	CheckoutExpiresSeconds int
	SuccessURLUAT          string
	SuccessURLProd         string
	Now                    func() time.Time
	Logger                 *slog.Logger
}

// Service owns the payment BFF use cases.
type Service struct {
	repo        store.Repository
	router      *provider.Router
	credit      CreditGranter
	points      int64
	maxUSD      int64
	rate        money.Rate
	expires     int
	successUAT  string
	successProd string
	now         func() time.Time
	logger      *slog.Logger
}

func NewService(opts Options) *Service {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	maxUSD := opts.MaxTopupUSD
	if maxUSD <= 0 {
		maxUSD = money.DefaultMaxTopUpUSD
	}
	points := opts.PointsPerUSD
	if points <= 0 {
		points = money.DefaultPointsPerUSD
	}
	expires := opts.CheckoutExpiresSeconds
	if expires <= 0 {
		expires = 7200
	}
	return &Service{
		repo: opts.Repo, router: opts.Router, credit: opts.Credit, points: points,
		maxUSD: maxUSD, rate: opts.USDToCNY, expires: expires,
		successUAT: opts.SuccessURLUAT, successProd: opts.SuccessURLProd,
		now: now, logger: logger,
	}
}

func (s *Service) successURLFor(origin string, environment provider.Environment) string {
	o := strings.TrimSpace(origin)
	if o == "https://uat.agtim.xyz" {
		return s.successUAT
	}
	if o == "https://agtim.xyz" {
		return s.successProd
	}
	if environment == provider.EnvUAT {
		return s.successUAT
	}
	return s.successProd
}

func mapProviderError(err error) *Error {
	var routerErr *provider.RouterConfigError
	if errors.As(err, &routerErr) {
		return &Error{Status: http.StatusServiceUnavailable, Code: "payment_router_config_error", Message: routerErr.Message}
	}
	var unavailableErr *provider.ProviderUnavailableError
	if errors.As(err, &unavailableErr) {
		return &Error{Status: http.StatusServiceUnavailable, Code: "payment_provider_unavailable", Message: unavailableErr.Message}
	}
	var configErr *provider.ConfigError
	if errors.As(err, &configErr) {
		return &Error{Status: http.StatusServiceUnavailable, Code: "payment_provider_config_error", Message: configErr.Message}
	}
	var unsupported *provider.SubscriptionUnsupportedError
	if errors.As(err, &unsupported) {
		return &Error{Status: http.StatusBadRequest, Code: "alipay_subscription_unsupported", Message: unsupported.Message}
	}
	return &Error{Status: http.StatusBadGateway, Code: "checkout_failed"}
}

// CreateCheckout validates the USD amount, resolves the next provider from the
// ConfigMap-backed static router, creates the provider checkout and stores the
// pending top-up in PostgreSQL.
func (s *Service) CreateCheckout(ctx context.Context, req CheckoutRequest) (*CheckoutResponse, *Error) {
	buyerIdentity := strings.TrimSpace(req.BuyerIdentity)
	buyerEmail := strings.TrimSpace(req.BuyerEmail)
	if buyerIdentity == "" {
		return nil, &Error{Status: http.StatusBadRequest, Code: "buyer_identity is required"}
	}
	environment := provider.NormalizeEnvironment(req.Environment)
	amount, reason, ok := money.ResolveTopUp(req.AmountUSD, req.CreditAmount, money.TopUpMinUSDCents, s.maxUSD*100, s.points)
	if !ok {
		return nil, &Error{
			Status: http.StatusBadRequest, Code: "invalid_amount_usd", Reason: string(reason),
			MinUSD: money.TopUpMinUSDCents / 100, MaxUSD: s.maxUSD,
		}
	}
	p, _, err := s.router.Resolve()
	if err != nil {
		return nil, mapProviderError(err)
	}
	cnyCents, err := s.rate.CNYFromUSDCents(amount.Cents)
	if err != nil {
		return nil, &Error{Status: http.StatusServiceUnavailable, Code: "payment_router_config_error", Message: "invalid usd_to_cny configuration: " + err.Error()}
	}
	id := "topup_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	creditAmount := strconv.FormatInt(amount.Points, 10)
	metadata := map[string]string{
		"referenceId":    buyerIdentity,
		"topup_id":       id,
		"buyer_identity": buyerIdentity,
		"credit_amount":  creditAmount,
		"amount_usd":     amount.AmountUSD,
		"environment":    string(environment),
	}
	input := provider.CheckoutInput{
		ID: id, BuyerIdentity: buyerIdentity, BuyerEmail: buyerEmail, Environment: environment,
		SuccessURL: s.successURLFor(req.Origin, environment), ExpiresInSeconds: s.expires,
		Metadata: metadata, AmountUSD: amount.AmountUSD, AmountCents: amount.Cents,
		AmountCNY: money.FormatCents(cnyCents), CNYCents: cnyCents, Currency: p.Currency(),
		CreditAmount: creditAmount,
	}
	result, err := p.CreateTopupCheckout(ctx, input)
	if err != nil {
		return nil, mapProviderError(err)
	}
	topup := &store.Topup{
		ID: id, Kind: store.KindTopup, Plan: "", BuyerIdentity: buyerIdentity, BuyerEmail: buyerEmail,
		AmountUSD: amount.AmountUSD, AmountCNY: money.FormatCents(cnyCents), Currency: p.Currency(),
		PointsPerUSD: s.points, USDToCNY: s.rate.String(), CreditAmount: amount.Points,
		Environment: string(environment), Status: store.StatusPending,
		CheckoutURL: result.CheckoutURL, ExpiresAt: parseOptionalTime(result.ExpiresAt),
		Provider: string(p.Name()), ProviderSessionID: result.SessionID, ProviderMetadata: metadata,
		CreatedAt: s.now().UTC(),
	}
	if err := s.repo.InsertTopup(ctx, topup); err != nil {
		s.logger.Error("payment persist topup failed", "error", err)
		return nil, &Error{Status: http.StatusInternalServerError, Code: "checkout_failed"}
	}
	return &CheckoutResponse{
		TopupID: id, CheckoutURL: result.CheckoutURL, ExpiresAt: result.ExpiresAt,
		AmountUSD: amount.AmountUSD, AmountCNY: topup.AmountCNY, CreditAmount: creditAmount,
		Currency: p.Currency(), Provider: string(p.Name()),
	}, nil
}

// CreateSubscription validates the plan and creates a recurring subscription
// checkout. Alipay webpay is one-time only, so selecting it returns an explicit
// error and never silently falls back to another provider.
func (s *Service) CreateSubscription(ctx context.Context, req CheckoutRequest) (*CheckoutResponse, *Error) {
	buyerIdentity := strings.TrimSpace(req.BuyerIdentity)
	buyerEmail := strings.TrimSpace(req.BuyerEmail)
	if buyerIdentity == "" {
		return nil, &Error{Status: http.StatusBadRequest, Code: "buyer_identity is required"}
	}
	plan, ok := money.ResolveSubscriptionPlan(req.Plan)
	if !ok {
		return nil, &Error{Status: http.StatusBadRequest, Code: "invalid plan"}
	}
	environment := provider.NormalizeEnvironment(req.Environment)
	p, _, err := s.router.Resolve()
	if err != nil {
		return nil, mapProviderError(err)
	}
	if !p.SupportsSubscription() {
		return nil, &Error{
			Status:  http.StatusBadRequest,
			Code:    "alipay_subscription_unsupported",
			Message: "Alipay webpay supports one-time top-ups only; subscriptions require Creem or Waffo",
		}
	}
	cnyCents, err := s.rate.CNYFromUSDCents(plan.PriceUSDCents)
	if err != nil {
		return nil, &Error{Status: http.StatusServiceUnavailable, Code: "payment_router_config_error", Message: "invalid usd_to_cny configuration: " + err.Error()}
	}
	id := "sub_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	creditAmount := strconv.FormatInt(plan.Credits, 10)
	metadata := map[string]string{
		"referenceId":     buyerIdentity,
		"topup_id":        id,
		"subscription_id": id,
		"buyer_identity":  buyerIdentity,
		"plan":            plan.ID,
		"credits":         creditAmount,
		"credit_amount":   creditAmount,
		"amount_usd":      plan.PriceUSD,
		"environment":     string(environment),
	}
	input := provider.CheckoutInput{
		ID: id, BuyerIdentity: buyerIdentity, BuyerEmail: buyerEmail, Environment: environment,
		SuccessURL: s.successURLFor(req.Origin, environment), ExpiresInSeconds: s.expires,
		Metadata: metadata, AmountUSD: plan.PriceUSD, AmountCents: plan.PriceUSDCents,
		AmountCNY: money.FormatCents(cnyCents), CNYCents: cnyCents, Currency: p.Currency(),
		CreditAmount: creditAmount, Plan: plan.ID,
	}
	result, err := p.CreateSubscriptionCheckout(ctx, input)
	if err != nil {
		return nil, mapProviderError(err)
	}
	topup := &store.Topup{
		ID: id, Kind: store.KindSubscription, Plan: plan.ID, BuyerIdentity: buyerIdentity, BuyerEmail: buyerEmail,
		AmountUSD: plan.PriceUSD, AmountCNY: money.FormatCents(cnyCents), Currency: p.Currency(),
		PointsPerUSD: s.points, USDToCNY: s.rate.String(), CreditAmount: plan.Credits,
		Environment: string(environment), Status: store.StatusPending,
		CheckoutURL: result.CheckoutURL, ExpiresAt: parseOptionalTime(result.ExpiresAt),
		Provider: string(p.Name()), ProviderSessionID: result.SessionID, ProviderMetadata: metadata,
		CreatedAt: s.now().UTC(),
	}
	if err := s.repo.InsertTopup(ctx, topup); err != nil {
		s.logger.Error("payment persist subscription failed", "error", err)
		return nil, &Error{Status: http.StatusInternalServerError, Code: "checkout_failed"}
	}
	return &CheckoutResponse{
		TopupID: id, CheckoutURL: result.CheckoutURL, ExpiresAt: result.ExpiresAt,
		AmountUSD: plan.PriceUSD, AmountCNY: topup.AmountCNY, CreditAmount: creditAmount,
		Currency: p.Currency(), Provider: string(p.Name()),
	}, nil
}

// GetTopup returns one stored top-up.
func (s *Service) GetTopup(ctx context.Context, id string) (*store.Topup, *Error) {
	topup, err := s.repo.GetTopup(ctx, strings.TrimSpace(id))
	if err != nil {
		var notFound *store.ErrNotFound
		if errors.As(err, &notFound) {
			return nil, &Error{Status: http.StatusNotFound, Code: "not_found"}
		}
		s.logger.Error("payment get topup failed", "error", err)
		return nil, &Error{Status: http.StatusServiceUnavailable, Code: "store_unavailable"}
	}
	return topup, nil
}

// HealthInfo is the non-secret health/config view required by /healthz.
type HealthInfo struct {
	OK                 bool              `json:"ok"`
	Service            string            `json:"service"`
	Provider           string            `json:"provider"`
	Strategy           string            `json:"strategy"`
	ConfigSource       string            `json:"config_source"`
	ProviderAvailable  bool              `json:"provider_available"`
	RouterError        string            `json:"router_error,omitempty"`
	USDToCNY           string            `json:"usd_to_cny"`
	PointsPerUSD       int64             `json:"points_per_usd"`
	Currency           string            `json:"currency"`
	ProviderCurrency   map[string]string `json:"provider_currency"`
	AvailableProviders []string          `json:"available_providers"`
	Providers          map[string]bool   `json:"providers"`
	WebhookEnv         string            `json:"env"`
}

// Provider returns a configured provider by name (used by the Alipay form
// page). Webhook endpoints rely on the same lookup inside HandleWebhook.
func (s *Service) Provider(name provider.Name) (provider.Provider, bool) {
	return s.router.Provider(name)
}

// Health builds the /healthz response from the fresh router files and config.
func (s *Service) Health(webhookEnv string) HealthInfo {
	inspection := s.router.Inspect()
	currency := map[string]string{
		string(provider.NameCreem): "USD", string(provider.NameWaffo): "USD", string(provider.NameAlipay): "CNY",
	}[inspection.Provider]
	providers := map[string]bool{}
	for _, name := range []provider.Name{provider.NameCreem, provider.NameWaffo, provider.NameAlipay} {
		providers[string(name)] = false
	}
	for _, name := range inspection.AvailableNames {
		providers[name] = true
	}
	currencies := map[string]string{
		string(provider.NameCreem):  "USD",
		string(provider.NameWaffo):  "USD",
		string(provider.NameAlipay): "CNY",
	}
	return HealthInfo{
		OK: true, Service: "payment-go", Provider: inspection.Provider, Strategy: inspection.Strategy,
		ConfigSource: inspection.Source, ProviderAvailable: inspection.Available,
		RouterError: inspection.Error, USDToCNY: s.rate.String(), PointsPerUSD: s.points,
		Currency: currency, ProviderCurrency: currencies,
		AvailableProviders: inspection.AvailableNames, Providers: providers, WebhookEnv: webhookEnv,
	}
}

// WebhookResult is the internal outcome of processing one webhook.
type WebhookResult struct {
	Status int
	Error  string
}

// HandleWebhook verifies with the endpoint's own provider (never the active
// router) and then applies the normalized event idempotently.
func (s *Service) HandleWebhook(ctx context.Context, providerName provider.Name, rawBody []byte, headers http.Header) WebhookResult {
	p, ok := s.router.Provider(providerName)
	if !ok {
		return WebhookResult{Status: http.StatusServiceUnavailable, Error: "provider_not_configured"}
	}
	parsed := p.VerifyAndParseWebhook(rawBody, headers)
	if !parsed.OK {
		return WebhookResult{Status: parsed.Status, Error: parsed.Error}
	}
	s.logger.Info("payment webhook", "provider", string(providerName), "event_type", parsed.Event.EventType)
	return s.applyEvent(ctx, parsed.Event)
}

func (s *Service) applyEvent(ctx context.Context, event provider.WebhookEvent) WebhookResult {
	now := s.now().UTC()
	claim, err := s.repo.ClaimEvent(ctx, event.DedupeKey, string(event.Provider), event.EventType, event.EventID, now)
	if err != nil {
		s.logger.Error("payment claim webhook event failed", "error", err)
		return WebhookResult{Status: http.StatusServiceUnavailable, Error: "webhook_store_error"}
	}
	switch claim {
	case store.ClaimAlreadyProcessed:
		return WebhookResult{Status: http.StatusOK}
	case store.ClaimInProgress:
		return WebhookResult{Status: http.StatusServiceUnavailable, Error: "webhook_in_progress"}
	}
	owned := true
	release := func() {
		if owned {
			_ = s.repo.ReleaseEventClaim(context.WithoutCancel(ctx), event.DedupeKey)
		}
	}
	finish := func(topup *store.FinalizeTopup) WebhookResult {
		if err := s.repo.FinishEvent(ctx, event.DedupeKey, topup); err != nil {
			s.logger.Error("payment finish webhook event failed", "error", err)
			release()
			return WebhookResult{Status: http.StatusServiceUnavailable, Error: "webhook_store_error"}
		}
		owned = false
		return WebhookResult{Status: http.StatusOK}
	}
	markProcessed := func() WebhookResult {
		if err := s.repo.MarkEventProcessed(ctx, event.DedupeKey); err != nil {
			s.logger.Error("payment mark webhook event failed", "error", err)
			release()
			return WebhookResult{Status: http.StatusServiceUnavailable, Error: "webhook_store_error"}
		}
		owned = false
		return WebhookResult{Status: http.StatusOK}
	}

	switch event.Type {
	case provider.EventIgnored:
		return markProcessed()
	case provider.EventTopupCompleted:
		topup, err := s.repo.GetTopup(ctx, event.TopupID)
		if err != nil {
			var notFound *store.ErrNotFound
			if errors.As(err, &notFound) {
				release()
				return WebhookResult{Status: http.StatusNotFound, Error: "topup_not_found"}
			}
			s.logger.Error("payment webhook topup lookup failed", "error", err)
			release()
			return WebhookResult{Status: http.StatusServiceUnavailable, Error: "webhook_store_error"}
		}
		if topup.Provider != string(event.Provider) {
			release()
			return WebhookResult{Status: http.StatusBadRequest, Error: "provider_mismatch"}
		}
		if event.Provider == provider.NameAlipay {
			if event.Currency != "" && topup.Currency != event.Currency {
				release()
				return WebhookResult{Status: http.StatusBadRequest, Error: "currency_mismatch"}
			}
			if event.AmountCNY == "" || topup.AmountCNY != event.AmountCNY {
				release()
				return WebhookResult{Status: http.StatusBadRequest, Error: "amount_mismatch"}
			}
		}
		if topup.Kind == store.KindSubscription {
			return markProcessed()
		}
		if topup.Status == store.StatusCompleted {
			return markProcessed()
		}
		amount, err := money.PointsToUSD(topup.CreditAmount, topup.PointsPerUSD)
		if err != nil {
			release()
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_credit_amount"}
		}
		expiresAt := money.TopUpExpiresAt(s.now())
		grantErr := s.credit.Grant(ctx, CreditGrant{
			OwnerType: "user", OwnerID: topup.BuyerIdentity, Currency: "USD", Amount: amount,
			GrantKind: "expiring", ExpiresAt: expiresAt.UTC().Format(time.RFC3339),
			Reason: event.Reason, IdempotencyKey: string(event.Provider) + ":" + event.EventID,
			OperatorID: "payment",
		})
		if grantErr != nil {
			s.logger.Error("payment credit grant failed", "error", grantErr, "provider", string(event.Provider))
			release()
			return WebhookResult{Status: http.StatusServiceUnavailable, Error: "credit_grant_failed"}
		}
		return finish(&store.FinalizeTopup{
			TopupID: topup.ID, OrderID: event.OrderID, PaymentID: event.PaymentID, CompletedAt: s.now().UTC(),
		})
	case provider.EventSubscriptionGrant:
		var topup *store.Topup
		if event.TopupID != "" {
			found, err := s.repo.GetTopup(ctx, event.TopupID)
			if err == nil {
				topup = found
			} else {
				var notFound *store.ErrNotFound
				if !errors.As(err, &notFound) {
					s.logger.Error("payment subscription topup lookup failed", "error", err)
					release()
					return WebhookResult{Status: http.StatusServiceUnavailable, Error: "webhook_store_error"}
				}
			}
		}
		if topup != nil && topup.Provider != string(event.Provider) {
			release()
			return WebhookResult{Status: http.StatusBadRequest, Error: "provider_mismatch"}
		}
		points, err := strconv.ParseInt(event.Points, 10, 64)
		if err != nil || points < 0 {
			release()
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_credits"}
		}
		if _, err := time.Parse(time.RFC3339, event.ExpiresAt); err != nil {
			release()
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_current_period_end"}
		}
		pointsPerUSD := s.points
		if topup != nil && topup.PointsPerUSD > 0 {
			pointsPerUSD = topup.PointsPerUSD
		}
		amount, err := money.PointsToUSD(points, pointsPerUSD)
		if err != nil {
			release()
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_credits"}
		}
		grantErr := s.credit.Grant(ctx, CreditGrant{
			OwnerType: "user", OwnerID: event.OwnerID, Currency: "USD", Amount: amount,
			GrantKind: "expiring", ExpiresAt: event.ExpiresAt, Reason: event.Reason,
			IdempotencyKey: string(event.Provider) + ":" + event.EventID, OperatorID: "payment",
		})
		if grantErr != nil {
			s.logger.Error("payment subscription credit grant failed", "error", grantErr, "provider", string(event.Provider))
			release()
			return WebhookResult{Status: http.StatusServiceUnavailable, Error: "credit_grant_failed"}
		}
		if topup != nil {
			return finish(&store.FinalizeTopup{
				TopupID: topup.ID, OrderID: event.OrderID, PaymentID: event.PaymentID, CompletedAt: s.now().UTC(),
			})
		}
		return finish(nil)
	}
	release()
	return WebhookResult{Status: http.StatusOK}
}

// SyncAlipayTopup actively queries Alipay for one pending top-up and applies a
// verified paid result through the same idempotent event path as notifications.
func (s *Service) SyncAlipayTopup(ctx context.Context, id string) (*store.Topup, *Error) {
	topup, svcErr := s.GetTopup(ctx, id)
	if svcErr != nil {
		return nil, svcErr
	}
	if topup.Provider != string(provider.NameAlipay) {
		return nil, &Error{Status: http.StatusBadRequest, Code: "not_alipay_topup"}
	}
	if topup.Status == store.StatusCompleted {
		return topup, nil
	}
	p, ok := s.router.Provider(provider.NameAlipay)
	if !ok {
		return nil, &Error{Status: http.StatusServiceUnavailable, Code: "payment_provider_unavailable"}
	}
	querier, ok := p.(provider.AlipayQuerier)
	if !ok {
		return nil, &Error{Status: http.StatusServiceUnavailable, Code: "payment_provider_config_error"}
	}
	outcome, err := querier.QueryTopup(ctx, provider.CheckoutInput{
		ID: topup.ID, BuyerIdentity: topup.BuyerIdentity, BuyerEmail: topup.BuyerEmail,
		Environment: provider.Environment(topup.Environment), AmountUSD: topup.AmountUSD,
		AmountCNY: topup.AmountCNY, Currency: topup.Currency, CreditAmount: strconv.FormatInt(topup.CreditAmount, 10),
	})
	if err != nil {
		s.logger.Warn("payment alipay query failed", "error", err, "topup_id", topup.ID)
		return nil, &Error{Status: http.StatusBadGateway, Code: "alipay_query_failed"}
	}
	if outcome.Paid && outcome.Event != nil {
		result := s.applyEvent(ctx, *outcome.Event)
		if result.Status != http.StatusOK {
			return nil, &Error{Status: result.Status, Code: result.Error}
		}
	}
	updated, svcErr := s.GetTopup(ctx, id)
	if svcErr != nil {
		return nil, svcErr
	}
	return updated, nil
}

// RunAlipayReconciler polls pending Alipay top-ups. It is best-effort; the
// asynchronous notification endpoint remains the primary confirmation path.
func (s *Service) RunAlipayReconciler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			topups, err := s.repo.ListPendingAlipayTopups(ctx, 20)
			if err != nil {
				s.logger.Warn("payment alipay reconcile list failed", "error", err)
				continue
			}
			for _, t := range topups {
				if _, svcErr := s.SyncAlipayTopup(ctx, t.ID); svcErr != nil {
					s.logger.Warn("payment alipay reconcile failed", "error", svcErr, "topup_id", t.ID)
				}
			}
		}
	}
}

func parseOptionalTime(raw string) *time.Time {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil
	}
	parsed, ok := parseTime(text)
	if !ok {
		return nil
	}
	t := parsed.UTC()
	return &t
}

func parseTime(raw string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

// String is a small helper for the gRPC adapter to format timestamps.
func FormatTimestamp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
