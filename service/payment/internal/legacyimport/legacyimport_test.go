package legacyimport

import (
	"encoding/json"
	"testing"
)

func TestSplitLegacyEventKeyPreservesHistoricShapes(t *testing.T) {
	cases := []struct {
		key      string
		provider string
		event    string
		id       string
	}{
		{"order.completed:evt_123", "waffo", "order.completed", "evt_123"},
		{"subscription.payment_succeeded:evt_456", "waffo", "subscription.payment_succeeded", "evt_456"},
		{"creem:evt_789", "creem", "legacy.creem", "evt_789"},
		{"alipay:notify:n_1", "alipay", "legacy.alipay", "notify:n_1"},
	}
	for _, tc := range cases {
		provider, event, id := splitLegacyEventKey(tc.key)
		if provider != tc.provider || event != tc.event || id != tc.id {
			t.Fatalf("splitLegacyEventKey(%q) = %q %q %q", tc.key, provider, event, id)
		}
	}
}

func TestParseLegacyCreditAmountAcceptsStringAndNumber(t *testing.T) {
	for _, raw := range []string{`"210"`, `210`, `"210.0"`} {
		got, err := parseCreditAmount(json.RawMessage(raw))
		if err != nil || got != 210 {
			t.Fatalf("parseCreditAmount(%s) = %d err=%v", raw, got, err)
		}
	}
	if _, err := parseCreditAmount(json.RawMessage(`"bad"`)); err == nil {
		t.Fatal("invalid creditAmount must fail")
	}
}
