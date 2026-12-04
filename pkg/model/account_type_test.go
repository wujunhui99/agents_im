package model

import "testing"

func TestAccountKindClassification(t *testing.T) {
	cases := []struct {
		db   int64
		kind AccountKind
	}{
		{AccountTypeDBAdmin, AccountKindHuman},
		{AccountTypeDBUser, AccountKindHuman},
		{AccountTypeDBTest, AccountKindHuman},
		{AccountTypeDBAgent, AccountKindAgent},
	}
	for _, tc := range cases {
		if got := AccountKindForDB(tc.db); got != tc.kind {
			t.Fatalf("AccountKindForDB(%d) = %q, want %q", tc.db, got, tc.kind)
		}
	}
}

func TestAccountTypeDBMapping(t *testing.T) {
	for _, accountType := range []AccountType{AccountTypeAdmin, AccountTypeUser, AccountTypeAgent, AccountTypeTest} {
		dbValue, ok := AccountTypeDBValue(accountType)
		if !ok {
			t.Fatalf("AccountTypeDBValue(%q) not ok", accountType)
		}
		if got := AccountTypeFromDB(dbValue); got != accountType {
			t.Fatalf("round trip %q -> %d -> %q", accountType, dbValue, got)
		}
	}
	if _, ok := AccountTypeDBValue(AccountType("unknown")); ok {
		t.Fatal("unknown account type must not map")
	}
}

func TestNormalizeAccountKind(t *testing.T) {
	for raw, want := range map[string]AccountKind{
		"human":   AccountKindHuman,
		"user":    AccountKindHuman,
		"admin":   AccountKindHuman,
		"test":    AccountKindHuman,
		"agent":   AccountKindAgent,
		" AGENT ": AccountKindAgent,
	} {
		got, ok := NormalizeAccountKind(raw)
		if !ok || got != want {
			t.Fatalf("NormalizeAccountKind(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	if _, ok := NormalizeAccountKind(""); ok {
		t.Fatal("empty kind must be rejected")
	}
}
