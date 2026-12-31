package config

import "testing"

func reviewLoginGatewayEnv(enabled, email string) func(string) string {
	values := map[string]string{envReviewLoginEnabled: enabled, envReviewLoginEmail: email}
	return func(key string) string { return values[key] }
}

func TestGatewayReviewLoginConfigDefaultOff(t *testing.T) {
	cfg, err := LoadReviewLoginConfigFromEnv(func(string) string { return "" })
	if err != nil {
		t.Fatalf("default config: %v", err)
	}
	if cfg.Enabled || cfg.Allows("reviewer@example.test") {
		t.Fatalf("review login must be disabled by default: %+v", cfg)
	}
}

func TestGatewayReviewLoginConfigDisabledIgnoresInvalidEmail(t *testing.T) {
	cfg, err := LoadReviewLoginConfigFromEnv(reviewLoginGatewayEnv("false", "not-an-email"))
	if err != nil || cfg.Enabled {
		t.Fatalf("disabled config = (%+v, %v), want disabled without error", cfg, err)
	}
}

func TestGatewayReviewLoginConfigEnabledAllowsOnlyConfiguredEmail(t *testing.T) {
	cfg, err := LoadReviewLoginConfigFromEnv(reviewLoginGatewayEnv("true", " Reviewer@Example.Test "))
	if err != nil {
		t.Fatalf("enabled config: %v", err)
	}
	if !cfg.Enabled || cfg.Email != "reviewer@example.test" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !cfg.Allows("Reviewer@example.test") || !cfg.Allows(" reviewer@example.test ") {
		t.Fatal("configured email should be allowed")
	}
	if cfg.Allows("other@example.test") || cfg.Allows("reviewer@example.test.evil") {
		t.Fatal("only the exact configured email may be allowed")
	}
}

func TestGatewayReviewLoginConfigRejectsInvalidEnabledConfig(t *testing.T) {
	for _, env := range []func(string) string{
		reviewLoginGatewayEnv("yes-please", "reviewer@example.test"),
		reviewLoginGatewayEnv("true", ""),
		reviewLoginGatewayEnv("true", "not-an-email"),
		reviewLoginGatewayEnv("true", "Reviewer <reviewer@example.test>"),
	} {
		cfg, err := LoadReviewLoginConfigFromEnv(env)
		if err == nil || cfg.Enabled {
			t.Fatalf("invalid config = (%+v, %v), want error and disabled", cfg, err)
		}
	}
}
