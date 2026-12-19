package provider

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type fakeProvider struct {
	name     Name
	currency string
}

func (f fakeProvider) Name() Name                 { return f.name }
func (f fakeProvider) Currency() string           { return f.currency }
func (f fakeProvider) SupportsSubscription() bool { return f.name != NameAlipay }
func (f fakeProvider) CreateTopupCheckout(context.Context, CheckoutInput) (CheckoutResult, error) {
	return CheckoutResult{CheckoutURL: string(f.name) + "://checkout"}, nil
}
func (f fakeProvider) CreateSubscriptionCheckout(context.Context, CheckoutInput) (CheckoutResult, error) {
	return CheckoutResult{CheckoutURL: string(f.name) + "://sub"}, nil
}
func (f fakeProvider) VerifyAndParseWebhook([]byte, http.Header) WebhookResult {
	return WebhookResult{}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func allFakeProviders() map[Name]Provider {
	return map[Name]Provider{
		NameCreem:  fakeProvider{name: NameCreem, currency: "USD"},
		NameWaffo:  fakeProvider{name: NameWaffo, currency: "USD"},
		NameAlipay: fakeProvider{name: NameAlipay, currency: "CNY"},
	}
}

func TestRouterReadsConfigMapFilesOnEveryResolve(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "provider", "creem\n")
	writeFile(t, dir, "strategy", "single\n")
	router := NewRouter(allFakeProviders(), dir, "waffo", NameWaffo)

	p, cfg, err := router.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if p.Name() != NameCreem || cfg.Provider != NameCreem || cfg.Strategy != "single" || cfg.Source != "configmap" {
		t.Fatalf("initial resolve = %s %+v", p.Name(), cfg)
	}

	// Switch the ConfigMap file: the very next resolve must use Alipay without restart.
	writeFile(t, dir, "provider", "Alipay")
	p, cfg, err = router.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if p.Name() != NameAlipay || cfg.Provider != NameAlipay || p.Currency() != "CNY" {
		t.Fatalf("post-switch resolve = %s %+v", p.Name(), cfg)
	}
	health := router.Inspect()
	if health.Provider != "alipay" || health.Strategy != "single" || !health.Available || health.Error != "" {
		t.Fatalf("inspect after switch = %+v", health)
	}
	if health.ProviderCurrency["alipay"] != "CNY" || health.ProviderCurrency["creem"] != "USD" {
		t.Fatalf("provider currency map = %+v", health.ProviderCurrency)
	}
}

func TestRouterFallsBackToEnvThenDefault(t *testing.T) {
	empty := t.TempDir()
	router := NewRouter(allFakeProviders(), empty, "waffo", NameWaffo)
	cfg, err := router.ReadConfig()
	if err != nil || cfg.Provider != NameWaffo || cfg.Source != "env" {
		t.Fatalf("env config = %+v err=%v", cfg, err)
	}
	router = NewRouter(allFakeProviders(), empty, "", NameWaffo)
	cfg, err = router.ReadConfig()
	if err != nil || cfg.Provider != NameWaffo || cfg.Source != "default" || cfg.Strategy != "single" {
		t.Fatalf("default config = %+v err=%v", cfg, err)
	}
}

func TestRouterRejectsUnknownProviderAndStrategy(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "provider", "stripe")
	router := NewRouter(allFakeProviders(), dir, "", NameWaffo)
	if _, _, err := router.Resolve(); err == nil {
		t.Fatal("unknown provider must fail")
	} else {
		var configErr *RouterConfigError
		if !errors.As(err, &configErr) {
			t.Fatalf("want RouterConfigError, got %T %v", err, err)
		}
	}
	inspection := router.Inspect()
	if inspection.Source != "invalid" || inspection.Available || inspection.Error == "" {
		t.Fatalf("inspect invalid = %+v", inspection)
	}

	writeFile(t, dir, "provider", "waffo")
	writeFile(t, dir, "strategy", "country")
	router = NewRouter(allFakeProviders(), dir, "", NameWaffo)
	if _, _, err := router.Resolve(); err == nil {
		t.Fatal("unsupported strategy must fail")
	}
}

func TestRouterFailsLoudWhenSelectedProviderHasNoCredentials(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "provider", "alipay")
	router := NewRouter(map[Name]Provider{
		NameCreem: fakeProvider{name: NameCreem, currency: "USD"},
		NameWaffo: fakeProvider{name: NameWaffo, currency: "USD"},
	}, dir, "", NameWaffo)
	_, _, err := router.Resolve()
	if err == nil {
		t.Fatal("selected provider without credentials must fail, never fallback")
	}
	var unavailable *ProviderUnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("want ProviderUnavailableError, got %T %v", err, err)
	}
}
