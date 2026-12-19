package provider

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	alipaySandboxGateway = "https://openapi-sandbox.dl.alipaydev.com/gateway.do"
	alipayCSTOffset      = 8 * 60 * 60
)

// AlipayOptions constructs the Alipay AI web-pay (alipay.trade.page.pay)
// provider. It is sandbox-only for this UAT rollout: a non-sandbox gateway is
// refused so UAT can never accidentally create a real Alipay payment.
type AlipayOptions struct {
	AppID           string
	SellerID        string
	SellerEmail     string
	AppPrivateKey   string
	AlipayPublicKey string
	GatewayURL      string
	NotifyURL       string
	ReturnURL       string
	Subject         string
	// PayPageBasePath is the browser-visible payment path prefix (default
	// "/payment-api"). The provider's checkout_url points at our POST form page
	// because Alipay's page-pay integration requires submitting an HTML form.
	PayPageBasePath string
	HTTPClient      *http.Client
	Now             func() time.Time
}

// Alipay implements one-time CNY webpay top-ups only. It deliberately does not
// implement subscriptions: page-pay is not a recurring contract.
type Alipay struct {
	appID           string
	sellerID        string
	sellerEmail     string
	appKey          *rsa.PrivateKey
	alipayPublicKey *rsa.PublicKey
	gatewayURL      string
	notifyURL       string
	returnURL       string
	subject         string
	payPageBasePath string
	client          *http.Client
	now             func() time.Time
}

// AlipayAPIError is a gateway/query error response.
type AlipayAPIError struct {
	Status  int
	Code    string
	SubCode string
	Message string
}

func (e *AlipayAPIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "Alipay API request failed"
}

// AlipayQueryOutcome is the normalized result of an alipay.trade.query call.
type AlipayQueryOutcome struct {
	Paid        bool
	TradeStatus string
	TradeNo     string
	Event       *WebhookEvent
}

// AlipayQuerier is implemented by Alipay for active order reconciliation.
type AlipayQuerier interface {
	QueryTopup(ctx context.Context, in CheckoutInput) (AlipayQueryOutcome, error)
}

// PaymentFormProvider is implemented by providers that must render an HTML
// form to submit the buyer (Alipay page-pay POST). The service stores the
// provider's checkout_url (our form page) and renders this HTML on GET.
type PaymentFormProvider interface {
	BuildTopupPaymentForm(in CheckoutInput) (string, error)
}

func resolveAlipayGateway(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		value = alipaySandboxGateway
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() != "openapi-sandbox.dl.alipaydev.com" {
		return "", NewConfigError("Alipay is restricted to the sandbox gateway (https://openapi-sandbox.dl.alipaydev.com/gateway.do); refusing a non-sandbox URL")
	}
	return value, nil
}

func NewAlipay(opts AlipayOptions) (*Alipay, error) {
	appID := strings.TrimSpace(opts.AppID)
	if appID == "" {
		return nil, NewConfigError("ALIPAY_APP_ID is required for the Alipay provider")
	}
	sellerID := strings.TrimSpace(opts.SellerID)
	sellerEmail := strings.TrimSpace(opts.SellerEmail)
	if sellerID == "" && sellerEmail == "" {
		return nil, NewConfigError("ALIPAY_SELLER_ID or ALIPAY_SELLER_EMAIL is required for the Alipay provider")
	}
	appKey, err := parseRSAPrivateKey(opts.AppPrivateKey)
	if err != nil {
		return nil, NewConfigError("ALIPAY_APP_PRIVATE_KEY is invalid: %s", err.Error())
	}
	alipayPublicKey, err := parseRSAPublicKey(opts.AlipayPublicKey)
	if err != nil {
		return nil, NewConfigError("ALIPAY_PUBLIC_KEY is invalid: %s", err.Error())
	}
	gateway, err := resolveAlipayGateway(opts.GatewayURL)
	if err != nil {
		return nil, err
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	basePath := strings.TrimRight(strings.TrimSpace(opts.PayPageBasePath), "/")
	if basePath == "" {
		basePath = "/payment-api"
	}
	return &Alipay{
		appID: appID, sellerID: sellerID, sellerEmail: sellerEmail, appKey: appKey,
		alipayPublicKey: alipayPublicKey, gatewayURL: gateway,
		notifyURL: strings.TrimSpace(opts.NotifyURL), returnURL: strings.TrimSpace(opts.ReturnURL),
		subject: strings.TrimSpace(opts.Subject), payPageBasePath: basePath,
		client: client, now: now,
	}, nil
}

func (a *Alipay) Name() Name                 { return NameAlipay }
func (a *Alipay) Currency() string           { return "CNY" }
func (a *Alipay) SupportsSubscription() bool { return false }

// CreateTopupCheckout returns the browser URL of our HTML form page. The
// signed Alipay form is rendered on GET (BuildTopupPaymentForm) because the
// page-pay integration requires POST submission.
func (a *Alipay) CreateTopupCheckout(_ context.Context, in CheckoutInput) (CheckoutResult, error) {
	if in.AmountCNY == "" {
		return CheckoutResult{}, NewConfigError("Alipay top-up amount_cny is required")
	}
	expiresAt := a.now().Add(time.Duration(in.ExpiresInSeconds) * time.Second).UTC().Format(time.RFC3339)
	return CheckoutResult{
		CheckoutURL: a.payPageBasePath + "/api/payments/alipay/pay/" + url.PathEscape(in.ID),
		ExpiresAt:   expiresAt,
		SessionID:   in.ID,
	}, nil
}

func (a *Alipay) CreateSubscriptionCheckout(_ context.Context, _ CheckoutInput) (CheckoutResult, error) {
	return CheckoutResult{}, &SubscriptionUnsupportedError{
		Message: "Alipay webpay supports one-time top-ups only; subscriptions require Creem or Waffo",
	}
}

func (a *Alipay) BuildTopupPaymentForm(in CheckoutInput) (string, error) {
	params, err := a.pagePayParams(in)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>Redirecting to Alipay</title></head><body>")
	b.WriteString("<form id=\"alipay-pay-form\" name=\"punchout_form\" method=\"post\" action=\"")
	b.WriteString(html.EscapeString(a.gatewayURL))
	b.WriteString("\">\n")
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if params[key] == "" {
			continue
		}
		b.WriteString("<input type=\"hidden\" name=\"")
		b.WriteString(html.EscapeString(key))
		b.WriteString("\" value=\"")
		b.WriteString(html.EscapeString(params[key]))
		b.WriteString("\">\n")
	}
	b.WriteString("<input type=\"submit\" value=\"Continue to Alipay\" style=\"display:none\">\n</form>\n")
	b.WriteString("<p>Redirecting to Alipay…</p><script>document.getElementById('alipay-pay-form').submit();</script></body></html>")
	return b.String(), nil
}

func (a *Alipay) pagePayParams(in CheckoutInput) (map[string]string, error) {
	biz := map[string]string{
		"out_trade_no": in.ID,
		"total_amount": in.AmountCNY,
		"subject":      a.subject,
		"product_code": "FAST_INSTANT_TRADE_PAY",
	}
	bizContent, err := json.Marshal(biz)
	if err != nil {
		return nil, err
	}
	params := a.commonParams("alipay.trade.page.pay", string(bizContent))
	if a.notifyURL != "" {
		params["notify_url"] = a.notifyURL
	}
	if a.returnURL != "" {
		params["return_url"] = a.returnURL
	}
	signature, err := alipaySignParams(params, a.appKey)
	if err != nil {
		return nil, err
	}
	params["sign"] = signature
	return params, nil
}

func (a *Alipay) commonParams(method, bizContent string) map[string]string {
	return map[string]string{
		"app_id":      a.appID,
		"method":      method,
		"format":      "JSON",
		"charset":     "utf-8",
		"sign_type":   "RSA2",
		"timestamp":   a.now().In(time.FixedZone("CST", alipayCSTOffset)).Format("2006-01-02 15:04:05"),
		"version":     "1.0",
		"biz_content": bizContent,
	}
}

// VerifyAndParseWebhook handles Alipay's application/x-www-form-urlencoded
// asynchronous notification. The caller has already validated the local order
// (amount, provider and ownership) when it applies the returned event.
func (a *Alipay) VerifyAndParseWebhook(rawBody []byte, _ http.Header) WebhookResult {
	values, err := url.ParseQuery(string(rawBody))
	if err != nil {
		return WebhookResult{Status: 400, Error: "invalid_form"}
	}
	params := make(map[string]string, len(values))
	for key := range values {
		params[key] = values.Get(key)
	}
	if params["sign"] == "" {
		return WebhookResult{Status: 401, Error: "missing_signature"}
	}
	if signType := strings.ToUpper(strings.TrimSpace(params["sign_type"])); signType != "" && signType != "RSA2" {
		return WebhookResult{Status: 401, Error: "unsupported_sign_type"}
	}
	if !alipayVerifyParams(params, a.alipayPublicKey) {
		return WebhookResult{Status: 401, Error: "invalid_signature"}
	}
	if params["app_id"] != a.appID {
		return WebhookResult{Status: 400, Error: "app_id_mismatch"}
	}
	if !a.sellerMatches(params["seller_id"], params["seller_email"]) {
		return WebhookResult{Status: 400, Error: "seller_mismatch"}
	}
	tradeNo := strings.TrimSpace(params["trade_no"])
	outTradeNo := strings.TrimSpace(params["out_trade_no"])
	notifyID := strings.TrimSpace(params["notify_id"])
	tradeStatus := strings.TrimSpace(params["trade_status"])
	eventID := tradeNo
	if eventID == "" {
		eventID = outTradeNo
	}
	if eventID == "" {
		eventID = notifyID
	}
	if eventID == "" {
		return WebhookResult{Status: 400, Error: "missing_trade_no"}
	}
	dedupeKey := "alipay:notify:" + notifyID
	if notifyID == "" {
		dedupeKey = "alipay:notify:" + outTradeNo + ":" + tradeNo + ":" + tradeStatus
	}
	eventType := "alipay.notify." + tradeStatus
	if !isPaidTradeNotification(params) {
		return WebhookResult{OK: true, Event: WebhookEvent{
			Provider: NameAlipay, Type: EventIgnored, DedupeKey: dedupeKey,
			EventType: eventType, EventID: eventID, TopupID: outTradeNo,
			OrderID: tradeNo, PaymentID: tradeNo,
		}}
	}
	if outTradeNo == "" || tradeNo == "" {
		return WebhookResult{Status: 400, Error: "missing_order_id"}
	}
	amount, ok := NormalizeCNYAmount(params["total_amount"])
	if !ok {
		return WebhookResult{Status: 400, Error: "invalid_amount"}
	}
	return WebhookResult{OK: true, Event: WebhookEvent{
		Provider: NameAlipay, Type: EventTopupCompleted, DedupeKey: dedupeKey,
		EventType: eventType, EventID: eventID, TopupID: outTradeNo,
		OrderID: tradeNo, PaymentID: tradeNo, Reason: "alipay:" + tradeNo,
		AmountCNY: amount, Currency: "CNY",
	}}
}

func (a *Alipay) sellerMatches(sellerID, sellerEmail string) bool {
	if a.sellerID != "" && strings.TrimSpace(sellerID) == a.sellerID {
		return true
	}
	if a.sellerEmail != "" && strings.TrimSpace(sellerEmail) == a.sellerEmail {
		return true
	}
	return false
}

func isPaidTradeNotification(params map[string]string) bool {
	status := strings.TrimSpace(params["trade_status"])
	if status != "TRADE_SUCCESS" && status != "TRADE_FINISHED" {
		return false
	}
	for _, marker := range []string{"out_biz_no", "gmt_refund", "refund_fee"} {
		if strings.TrimSpace(params[marker]) != "" {
			return false
		}
	}
	return true
}

// QueryTopup implements active reconciliation through alipay.trade.query.
// The returned event is only present for a verified paid trade.
func (a *Alipay) QueryTopup(ctx context.Context, in CheckoutInput) (AlipayQueryOutcome, error) {
	biz, err := json.Marshal(map[string]string{"out_trade_no": in.ID})
	if err != nil {
		return AlipayQueryOutcome{}, err
	}
	params := a.commonParams("alipay.trade.query", string(biz))
	signature, err := alipaySignParams(params, a.appKey)
	if err != nil {
		return AlipayQueryOutcome{}, err
	}
	params["sign"] = signature
	form := url.Values{}
	for key, value := range params {
		if value != "" {
			form.Set(key, value)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.gatewayURL, strings.NewReader(form.Encode()))
	if err != nil {
		return AlipayQueryOutcome{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	resp, err := a.client.Do(req)
	if err != nil {
		return AlipayQueryOutcome{}, fmt.Errorf("alipay query request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return AlipayQueryOutcome{}, fmt.Errorf("read alipay query response: %w", err)
	}
	return a.parseQueryResponse(raw, in)
}

func (a *Alipay) parseQueryResponse(raw []byte, in CheckoutInput) (AlipayQueryOutcome, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return AlipayQueryOutcome{}, fmt.Errorf("alipay query response is not valid JSON: %w", err)
	}
	nodeKey := "alipay_trade_query_response"
	nodeRaw, ok := top[nodeKey]
	if !ok {
		if errRaw, exists := top["error_response"]; exists {
			return AlipayQueryOutcome{}, decodeAlipayError(errRaw, "alipay.trade.query")
		}
		return AlipayQueryOutcome{}, fmt.Errorf("alipay query response is missing %s", nodeKey)
	}
	signRaw, hasSign := top["sign"]
	if !hasSign || len(signRaw) == 0 {
		return AlipayQueryOutcome{}, fmt.Errorf("alipay query response is missing sign")
	}
	var signature string
	if err := json.Unmarshal(signRaw, &signature); err != nil {
		return AlipayQueryOutcome{}, fmt.Errorf("alipay query response has invalid sign")
	}
	if err := alipayVerifyRawNode(nodeRaw, signature, a.alipayPublicKey); err != nil {
		return AlipayQueryOutcome{}, fmt.Errorf("alipay query response signature verification failed: %w", err)
	}
	var node struct {
		Code        string `json:"code"`
		Msg         string `json:"msg"`
		SubCode     string `json:"sub_code"`
		SubMsg      string `json:"sub_msg"`
		TradeStatus string `json:"trade_status"`
		TradeNo     string `json:"trade_no"`
		OutTradeNo  string `json:"out_trade_no"`
		TotalAmount string `json:"total_amount"`
	}
	if err := json.Unmarshal(nodeRaw, &node); err != nil {
		return AlipayQueryOutcome{}, fmt.Errorf("decode alipay query response: %w", err)
	}
	if node.Code != "10000" {
		message := node.SubMsg
		if message == "" {
			message = node.Msg
		}
		return AlipayQueryOutcome{}, &AlipayAPIError{Status: http.StatusBadGateway, Code: node.Code, SubCode: node.SubCode, Message: message}
	}
	if node.OutTradeNo != "" && node.OutTradeNo != in.ID {
		return AlipayQueryOutcome{}, fmt.Errorf("alipay query out_trade_no mismatch")
	}
	if node.TradeStatus == "TRADE_SUCCESS" || node.TradeStatus == "TRADE_FINISHED" {
		amount, ok := NormalizeCNYAmount(node.TotalAmount)
		if !ok {
			return AlipayQueryOutcome{}, fmt.Errorf("alipay query response has invalid total_amount")
		}
		if in.AmountCNY != "" && amount != in.AmountCNY {
			return AlipayQueryOutcome{}, fmt.Errorf("alipay query amount mismatch")
		}
		if node.TradeNo == "" {
			return AlipayQueryOutcome{}, fmt.Errorf("alipay query response is missing trade_no")
		}
		event := &WebhookEvent{
			Provider: NameAlipay, Type: EventTopupCompleted,
			DedupeKey: "alipay:query:" + node.TradeNo, EventType: "alipay.trade.query",
			EventID: node.TradeNo, TopupID: in.ID, OrderID: node.TradeNo, PaymentID: node.TradeNo,
			Reason: "alipay:" + node.TradeNo, AmountCNY: amount, Currency: "CNY",
		}
		return AlipayQueryOutcome{Paid: true, TradeStatus: node.TradeStatus, TradeNo: node.TradeNo, Event: event}, nil
	}
	return AlipayQueryOutcome{Paid: false, TradeStatus: node.TradeStatus, TradeNo: node.TradeNo}, nil
}

func decodeAlipayError(raw json.RawMessage, method string) error {
	var node struct {
		Code    string `json:"code"`
		Msg     string `json:"msg"`
		SubCode string `json:"sub_code"`
		SubMsg  string `json:"sub_msg"`
	}
	_ = json.Unmarshal(raw, &node)
	message := node.SubMsg
	if message == "" {
		message = node.Msg
	}
	if message == "" {
		message = method + " failed"
	}
	return &AlipayAPIError{Status: http.StatusBadGateway, Code: node.Code, SubCode: node.SubCode, Message: message}
}

// alipayCanonicalString joins non-empty params in key order, excluding sign and
// sign_type, exactly as Alipay's RSA2 signature contract requires.
func alipayCanonicalString(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		if key == "sign" || key == "sign_type" {
			continue
		}
		if params[key] == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+params[key])
	}
	return strings.Join(parts, "&")
}

func alipaySignParams(params map[string]string, key *rsa.PrivateKey) (string, error) {
	digest := sha256.Sum256([]byte(alipayCanonicalString(params)))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(signature), nil
}

func alipayVerifyParams(params map[string]string, key *rsa.PublicKey) bool {
	signature := strings.TrimSpace(params["sign"])
	if signature == "" {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	digest := sha256.Sum256([]byte(alipayCanonicalString(params)))
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], decoded) == nil
}

func alipayVerifyRawNode(raw []byte, signature string, key *rsa.PublicKey) error {
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signature))
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(raw)
	digest := sha256.Sum256(trimmed)
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], decoded)
}

// NormalizeCNYAmount validates a yuan amount and renders it with exactly two
// decimal places using integer string handling (never floats).
func NormalizeCNYAmount(raw string) (string, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", false
	}
	parts := strings.SplitN(text, ".", 2)
	whole := parts[0]
	if whole == "" {
		return "", false
	}
	for _, r := range whole {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
		if len(fraction) > 2 {
			return "", false
		}
		for _, r := range fraction {
			if r < '0' || r > '9' {
				return "", false
			}
		}
	}
	for len(fraction) < 2 {
		fraction += "0"
	}
	wholeInt, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || wholeInt < 0 {
		return "", false
	}
	return strconv.FormatInt(wholeInt, 10) + "." + fraction, true
}
