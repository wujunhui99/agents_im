package observability

import "testing"

func TestRedactSensitive(t *testing.T) {
	cases := map[string]string{
		`fail - /auth.v1.Auth/Login - identifier:"bob"  password:"s3cret!"`: `fail - /auth.v1.Auth/Login - identifier:"bob"  password:"[REDACTED]"`,
		`{"password":"p@ss","identifier":"bob"}`:                             `{"password":"[REDACTED]","identifier":"bob"}`,
		`token=abc123&user=bob`:                                              `token=[REDACTED]&user=bob`,
		`no credentials here`:                                                `no credentials here`,
	}
	for in, want := range cases {
		if got := RedactSensitive(in); got != want {
			t.Fatalf("RedactSensitive(%q) = %q, want %q", in, got, want)
		}
	}
}
