package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type featureFlagsBody struct {
	PaymentsEnabled  bool   `json:"payments_enabled"`
	PasskeyEnabled   bool   `json:"passkey_enabled"`
	AIHelperEnabled  bool   `json:"ai_helper_enabled"`
	AIHelperPublicID string `json:"ai_helper_public_id"`
	AIHelperName     string `json:"ai_helper_name"`
	Environment      string `json:"environment"`
}

func readFeatureFlags(t *testing.T) (featureFlagsBody, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	featureFlagsHandler(recorder, httptest.NewRequest(http.MethodGet, "/features", nil))
	if got := recorder.Code; got != http.StatusOK {
		t.Fatalf("status = %d, want %d", got, http.StatusOK)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var body featureFlagsBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	return body, recorder
}

func clearFeatureEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"FEATURES_PAYMENTS_ENABLED",
		"PASSKEY_ENABLED",
		"AI_HELPER_ENABLED",
		"AI_HELPER_PUBLIC_ID",
		"AI_HELPER_NAME",
		"AGENTS_IM_ENV",
	} {
		t.Setenv(key, "")
	}
}

func TestFeatureFlagsHandlerDefaultsAIHelperOff(t *testing.T) {
	clearFeatureEnv(t)

	body, _ := readFeatureFlags(t)
	if body.AIHelperEnabled || body.AIHelperPublicID != "" || body.AIHelperName != "" {
		t.Fatalf("ai helper defaults = %+v, want disabled with empty metadata", body)
	}
}

func TestFeatureFlagsHandlerRequiresSwitchAndPublicID(t *testing.T) {
	clearFeatureEnv(t)
	t.Setenv("AI_HELPER_ENABLED", "true")

	body, _ := readFeatureFlags(t)
	if body.AIHelperEnabled {
		t.Fatal("ai_helper_enabled = true without a public id, want false")
	}
}

func TestFeatureFlagsHandlerExposesConfiguredHelper(t *testing.T) {
	clearFeatureEnv(t)
	t.Setenv("AI_HELPER_ENABLED", "true")
	t.Setenv("AI_HELPER_PUBLIC_ID", "agt_38OJVllDgu5zU3i9QOmjYO")
	t.Setenv("AI_HELPER_NAME", "AI 助手")

	body, _ := readFeatureFlags(t)
	if !body.AIHelperEnabled {
		t.Fatal("ai_helper_enabled = false, want true")
	}
	if body.AIHelperPublicID != "agt_38OJVllDgu5zU3i9QOmjYO" {
		t.Fatalf("ai_helper_public_id = %q", body.AIHelperPublicID)
	}
	if body.AIHelperName != "AI 助手" {
		t.Fatalf("ai_helper_name = %q", body.AIHelperName)
	}
}
