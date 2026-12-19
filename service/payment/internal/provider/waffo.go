package provider

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Waffo built-in webhook public keys from @waffo/pancake-ts 0.6.0 (public
// material, not secrets). A deployment can override them via
// WAFFO_WEBHOOK_PUBLIC_KEY.
const waffoTestWebhookPublicKey = `-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAxnmRY6yMMA3lVqmAU6ZG
b1sjL/+r/z6E+ZjkXaDAKiqOhk9rpazni0bNsGXwmftTPk9jy2wn+j6JHODD/WH/
SCnSfvKkLIjy4Hk7BuCgB174C0ydan7J+KgXLkOwgCAxxB68t2tezldwo74ZpXgn
F49opzMvQ9prEwIAWOE+kV9iK6gx/AckSMtHIHpUesoPDkldpmFHlB2qpf1vsFTZ
5kD6DmGl+2GIVK01aChy2lk8pLv0yUMu18v44sLkO5M44TkGPJD9qG09wrvVG2wp
OTVCn1n5pP8P+HRLcgzbUB3OlZVfdFurn6EZwtyL4ZD9kdkQ4EZE/9inKcp3c1h4
xwIDAQAB
-----END PUBLIC KEY-----`

const waffoProdWebhookPublicKey = `-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAz+xApdTIb4ua+DgZKQ54
iBsD82ybyhGCLRETONW4Jgbb3A8DUM1LqBk6r/CmTOCHqLalTQHNigvP3R5zkDNX
iRJz6gA4MJ/+8K0+mnEE2RISQzN+Qu65TNd6svb+INm/kMaftY4uIXr6y6kchtTJ
dwnQhcKdAL2v7h7IFnkVelQsKxDdb2PqX8xX/qwd01iXvMcpCCaXovUwZsxH2QN5
ZKBTseJivbhUeyJCco4fdUyxOMHe2ybCVhyvim2uxAl1nkvL5L8RCWMCAV55LLo0
9OhmLahz/DYNu13YLVP6dvIT09ZFBYU6Owj1NxdinTynlJCFS9VYwBgmftosSE1U
dwIDAQAB
-----END PUBLIC KEY-----`

// WaffoOptions constructs the Waffo Pancake provider.
type WaffoOptions struct {
	MerchantID       string
	PrivateKey       string
	StoreID          string
	ProductID        string
	StarterProductID string
	ProProductID     string
	WebhookEnv       string // test | prod
	WebhookPublicKey string
	BaseURL          string
	HTTPClient       *http.Client
	Now              func() time.Time
}

// Waffo implements the Waffo Pancake HTTP protocol directly (RSA-SHA256
// request signing, checkout sessions, authenticated subscription sessions,
// webhook verification) without a Node sidecar.
type Waffo struct {
	merchantID    string
	privateKey    *rsa.PrivateKey
	storeID       string
	productID     string
	starterID     string
	proID         string
	webhookEnv    string
	webhookPubKey *rsa.PublicKey
	baseURL       string
	client        *http.Client
	now           func() time.Time
}

// WaffoAPIError is a non-2xx / errors-envelope Waffo API response.
type WaffoAPIError struct {
	Status  int
	Message string
}

func (e *WaffoAPIError) Error() string { return e.Message }

func NewWaffo(opts WaffoOptions) (*Waffo, error) {
	merchantID := strings.TrimSpace(opts.MerchantID)
	if merchantID == "" {
		return nil, NewConfigError("WAFFO_MERCHANT_ID is required for the Waffo provider")
	}
	key, err := parseRSAPrivateKey(opts.PrivateKey)
	if err != nil {
		return nil, NewConfigError("WAFFO_PRIVATE_KEY is invalid: %s", err.Error())
	}
	env := strings.ToLower(strings.TrimSpace(opts.WebhookEnv))
	if env != "prod" {
		env = "test"
	}
	pubRaw := strings.TrimSpace(opts.WebhookPublicKey)
	if pubRaw == "" {
		if env == "prod" {
			pubRaw = waffoProdWebhookPublicKey
		} else {
			pubRaw = waffoTestWebhookPublicKey
		}
	}
	pub, err := parseRSAPublicKey(pubRaw)
	if err != nil {
		return nil, NewConfigError("WAFFO_WEBHOOK_PUBLIC_KEY is invalid: %s", err.Error())
	}
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = "https://api.waffo.ai"
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Waffo{
		merchantID: merchantID, privateKey: key, storeID: strings.TrimSpace(opts.StoreID),
		productID: strings.TrimSpace(opts.ProductID), starterID: strings.TrimSpace(opts.StarterProductID),
		proID: strings.TrimSpace(opts.ProProductID), webhookEnv: env, webhookPubKey: pub,
		baseURL: base, client: client, now: now,
	}, nil
}

func (w *Waffo) Name() Name                 { return NameWaffo }
func (w *Waffo) Currency() string           { return "USD" }
func (w *Waffo) SupportsSubscription() bool { return true }

type waffoPriceSnapshot struct {
	Amount      string `json:"amount"`
	TaxCategory string `json:"taxCategory"`
}

type waffoCreateSessionRequest struct {
	ProductID        string              `json:"productId"`
	Currency         string              `json:"currency"`
	PriceSnapshot    *waffoPriceSnapshot `json:"priceSnapshot,omitempty"`
	BuyerEmail       string              `json:"buyerEmail,omitempty"`
	BuyerIdentity    string              `json:"buyerIdentity,omitempty"`
	Metadata         map[string]string   `json:"metadata,omitempty"`
	SuccessURL       string              `json:"successUrl,omitempty"`
	ExpiresInSeconds int                 `json:"expiresInSeconds,omitempty"`
}

type waffoIssueTokenRequest struct {
	ProductID     string `json:"productId"`
	BuyerIdentity string `json:"buyerIdentity"`
}

type waffoSessionResponse struct {
	SessionID   string `json:"sessionId"`
	CheckoutURL string `json:"checkoutUrl"`
	ExpiresAt   string `json:"expiresAt"`
	Token       string `json:"token"`
}

func (w *Waffo) CreateTopupCheckout(ctx context.Context, in CheckoutInput) (CheckoutResult, error) {
	if w.productID == "" {
		return CheckoutResult{}, NewConfigError("WAFFO_PRODUCT_ID is not configured")
	}
	body := waffoCreateSessionRequest{
		ProductID:        w.productID,
		Currency:         "USD",
		PriceSnapshot:    &waffoPriceSnapshot{Amount: in.AmountUSD, TaxCategory: "digital_goods"},
		BuyerEmail:       in.BuyerEmail,
		Metadata:         in.Metadata,
		SuccessURL:       in.SuccessURL,
		ExpiresInSeconds: in.ExpiresInSeconds,
	}
	var session waffoSessionResponse
	if err := w.post(ctx, "/v1/actions/checkout/create-session", body, &session); err != nil {
		return CheckoutResult{}, err
	}
	return CheckoutResult{CheckoutURL: session.CheckoutURL, ExpiresAt: session.ExpiresAt, SessionID: session.SessionID}, nil
}

func (w *Waffo) CreateSubscriptionCheckout(ctx context.Context, in CheckoutInput) (CheckoutResult, error) {
	if in.Plan == "" {
		return CheckoutResult{}, NewConfigError("subscription plan is required")
	}
	productID := ""
	switch in.Plan {
	case "starter":
		productID = w.starterID
	case "pro":
		productID = w.proID
	}
	if productID == "" {
		return CheckoutResult{}, NewConfigError("Waffo subscription product id is not configured for plan %s", in.Plan)
	}
	var tokenResponse waffoSessionResponse
	if err := w.post(ctx, "/v1/actions/auth/issue-session-token", waffoIssueTokenRequest{
		ProductID: productID, BuyerIdentity: in.BuyerIdentity,
	}, &tokenResponse); err != nil {
		return CheckoutResult{}, err
	}
	if tokenResponse.Token == "" {
		return CheckoutResult{}, &WaffoAPIError{Status: 502, Message: "Waffo issue-session-token response did not include token"}
	}
	sessionBody := waffoCreateSessionRequest{
		ProductID:        productID,
		Currency:         "USD",
		BuyerEmail:       in.BuyerEmail,
		Metadata:         in.Metadata,
		SuccessURL:       in.SuccessURL,
		ExpiresInSeconds: in.ExpiresInSeconds,
	}
	var session waffoSessionResponse
	if err := w.post(ctx, "/v1/actions/checkout/create-session", sessionBody, &session); err != nil {
		return CheckoutResult{}, err
	}
	return CheckoutResult{
		CheckoutURL: session.CheckoutURL + "#token=" + tokenResponse.Token,
		ExpiresAt:   session.ExpiresAt,
		SessionID:   session.SessionID,
	}, nil
}

// post signs and sends one Waffo API request. The body string used for the
// signature and idempotency key is exactly the bytes sent on the wire.
func (w *Waffo) post(ctx context.Context, path string, body any, out any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	timestampSec := w.now().Unix()
	timestamp := strconv.FormatInt(timestampSec, 10)
	signature, err := waffoSignRequest("POST", path, timestamp, encoded, w.privateKey)
	if err != nil {
		return fmt.Errorf("sign waffo request: %w", err)
	}
	windowed := fmt.Sprintf("%s:%s:%s:%d", w.merchantID, path, string(encoded), timestampSec/60)
	idempotencyInput := sha256.Sum256([]byte(windowed))
	idempotencyKey := hex.EncodeToString(idempotencyInput[:])

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Merchant-Id", w.merchantID)
	req.Header.Set("X-Timestamp", timestamp)
	req.Header.Set("X-Signature", signature)
	req.Header.Set("X-Idempotency-Key", idempotencyKey)
	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("waffo request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read waffo response: %w", err)
	}
	var envelope struct {
		Data   json.RawMessage   `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return &WaffoAPIError{Status: resp.StatusCode, Message: fmt.Sprintf("Waffo API returned invalid JSON (HTTP %d)", resp.StatusCode)}
	}
	if len(envelope.Errors) > 0 {
		message := "Unknown error"
		var first struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(envelope.Errors[0], &first) == nil && strings.TrimSpace(first.Message) != "" {
			message = strings.TrimSpace(first.Message)
		}
		return &WaffoAPIError{Status: resp.StatusCode, Message: message}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &WaffoAPIError{Status: resp.StatusCode, Message: fmt.Sprintf("Waffo API request failed with HTTP %d", resp.StatusCode)}
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return &WaffoAPIError{Status: 502, Message: "Waffo API response did not include data"}
	}
	if out != nil {
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			return fmt.Errorf("decode waffo response data: %w", err)
		}
	}
	return nil
}

func (w *Waffo) VerifyAndParseWebhook(rawBody []byte, headers http.Header) WebhookResult {
	signature := headerValue(headers, "x-waffo-signature")
	if signature == "" {
		return WebhookResult{Status: 401, Error: "missing_signature"}
	}
	if !w.verifyWaffoSignature(rawBody, signature) {
		return WebhookResult{Status: 401, Error: "invalid_signature"}
	}
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.UseNumber()
	var event struct {
		EventType string         `json:"eventType"`
		EventID   string         `json:"eventId"`
		StoreID   string         `json:"storeId"`
		Mode      string         `json:"mode"`
		Data      map[string]any `json:"data"`
	}
	if err := dec.Decode(&event); err != nil {
		return WebhookResult{Status: 400, Error: "invalid_json"}
	}
	if event.StoreID != w.storeID || event.Mode != w.webhookEnv {
		return WebhookResult{Status: 403, Error: "store_or_mode_mismatch"}
	}
	eventType := strings.TrimSpace(event.EventType)
	eventID := strings.TrimSpace(event.EventID)
	if eventType == "" || eventID == "" {
		return WebhookResult{Status: 400, Error: "invalid_event"}
	}
	dedupeKey := eventType + ":" + eventID
	data := event.Data

	switch eventType {
	case "order.completed":
		metadata := asRecord(data["orderMetadata"])
		topupID := asString(metadata["topup_id"])
		if topupID == "" {
			topupID = asString(data["orderMerchantExternalId"])
		}
		if topupID == "" {
			return WebhookResult{Status: 400, Error: "missing_topup_id"}
		}
		orderID := asString(data["orderId"])
		paymentID := asString(data["paymentId"])
		reasonOrder := orderID
		if reasonOrder == "" {
			reasonOrder = eventID
		}
		return WebhookResult{OK: true, Event: WebhookEvent{
			Provider: NameWaffo, Type: EventTopupCompleted, DedupeKey: dedupeKey,
			EventType: eventType, EventID: eventID, TopupID: topupID,
			OrderID: orderID, PaymentID: paymentID, Reason: "waffo:" + reasonOrder,
		}}
	case "subscription.activated", "subscription.payment_succeeded":
		metadata := asRecord(data["orderMetadata"])
		productMetadata := asRecord(data["productMetadata"])
		ownerID := asString(data["merchantProvidedBuyerIdentity"])
		if ownerID == "" {
			ownerID = asString(metadata["buyer_identity"])
		}
		points := asString(metadata["credits"])
		if points == "" {
			points = asString(productMetadata["credits"])
		}
		periodEnd := asString(data["currentPeriodEnd"])
		if ownerID == "" {
			return WebhookResult{Status: 400, Error: "missing_buyer_identity"}
		}
		if !digitsOnly(points) {
			return WebhookResult{Status: 400, Error: "missing_credits"}
		}
		if periodEnd == "" {
			return WebhookResult{Status: 400, Error: "missing_current_period_end"}
		}
		expiresAt, ok := waffoEndOfPeriod(periodEnd)
		if !ok {
			return WebhookResult{Status: 400, Error: "invalid_current_period_end"}
		}
		orderID := asString(data["orderId"])
		paymentID := asString(data["paymentId"])
		environment := NormalizeEnvironment(asString(metadata["environment"]))
		reasonOrder := orderID
		if reasonOrder == "" {
			reasonOrder = eventID
		}
		return WebhookResult{OK: true, Event: WebhookEvent{
			Provider: NameWaffo, Type: EventSubscriptionGrant, DedupeKey: dedupeKey,
			EventType: eventType, EventID: eventID, TopupID: asString(metadata["subscription_id"]),
			OrderID: orderID, PaymentID: paymentID, OwnerID: ownerID, Points: points,
			Environment: environment, ExpiresAt: expiresAt, Reason: "waffo-sub:" + reasonOrder,
		}}
	default:
		return WebhookResult{OK: true, Event: WebhookEvent{
			Provider: NameWaffo, Type: EventIgnored, DedupeKey: dedupeKey,
			EventType: eventType, EventID: eventID,
		}}
	}
}

func (w *Waffo) verifyWaffoSignature(payload []byte, signatureHeader string) bool {
	t, v1 := "", ""
	for _, pair := range strings.Split(signatureHeader, ",") {
		key, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "t":
			t = strings.TrimSpace(value)
		case "v1":
			v1 = strings.TrimSpace(value)
		}
	}
	if t == "" || v1 == "" {
		return false
	}
	timestampMillis, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return false
	}
	nowMillis := w.now().UnixMilli()
	diff := nowMillis - timestampMillis
	if diff < 0 {
		diff = -diff
	}
	if diff > 5*60*1000 {
		return false
	}
	sigBytes, err := base64.StdEncoding.DecodeString(v1)
	if err != nil {
		return false
	}
	input := t + "." + string(payload)
	digest := sha256.Sum256([]byte(input))
	if err := rsa.VerifyPKCS1v15(w.webhookPubKey, crypto.SHA256, digest[:], sigBytes); err != nil {
		return false
	}
	return true
}

// waffoEndOfPeriod mirrors the existing Node helper: a date-only period end
// (e.g. "2026-05-01") maps to 23:59:59.999Z. Full RFC3339 timestamps are also
// accepted for forward compatibility.
func waffoEndOfPeriod(raw string) (string, bool) {
	text := strings.TrimSpace(raw)
	if len(text) == 10 && text[4] == '-' && text[7] == '-' {
		parsed, err := time.Parse("2006-01-02", text)
		if err != nil {
			return "", false
		}
		return formatISOMillis(parsed.Add(24*time.Hour - time.Millisecond)), true
	}
	if parsed, ok := parseFlexibleTime(text); ok {
		return formatISOMillis(parsed), true
	}
	return "", false
}

func waffoSignRequest(method, path, timestamp string, body []byte, key *rsa.PrivateKey) (string, error) {
	bodyHash := sha256.Sum256(body)
	canonical := method + "\n" + path + "\n" + timestamp + "\n" + base64.StdEncoding.EncodeToString(bodyHash[:])
	digest := sha256.Sum256([]byte(canonical))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

func normalizePEM(raw, kind string) ([]byte, error) {
	text := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, `\n`, "\n"), "\r\n", "\n"))
	if text == "" {
		return nil, fmt.Errorf("key is empty")
	}
	if strings.Contains(text, "-----BEGIN") {
		return []byte(text), nil
	}
	base64Data := strings.Join(strings.Fields(text), "")
	header := "PRIVATE KEY"
	if kind == "public" {
		header = "PUBLIC KEY"
	}
	wrapped := "-----BEGIN " + header + "-----\n" + base64Data + "\n-----END " + header + "-----"
	return []byte(wrapped), nil
}

func parseRSAPrivateKey(raw string) (*rsa.PrivateKey, error) {
	pemBytes, err := normalizePEM(raw, "private")
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("not valid PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("could not parse RSA private key")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("not an RSA private key")
	}
	return key, nil
}

func parseRSAPublicKey(raw string) (*rsa.PublicKey, error) {
	pemBytes, err := normalizePEM(raw, "public")
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("not valid PEM")
	}
	if key, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("could not parse RSA public key")
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("not an RSA public key")
	}
	return key, nil
}
