package main

import (
	"strings"
	"testing"
)

func TestRedactCredentialHeaderLines(t *testing.T) {
	raw := "[HTTP] 500 - GET /c/credit/balance\r\n" +
		"GET /c/credit/balance HTTP/1.1\r\n" +
		"Host: agtim.io\r\n" +
		"Authorization: Bearer eyJsecret.token.value\r\n" +
		"Cookie: agents_im_session=eyJsecret.jwt; agents_im_sso=1\r\n" +
		"Set-Cookie: agents_im_session=eyJsecret.jwt; Path=/; HttpOnly\r\n" +
		"X-Admin-Token: admin-secret-value\r\n" +
		"X-Internal-Token: internal-secret-value\r\n" +
		"X-Api-Key: api-key-value\r\n" +
		"Referer: https://agtim.io/profile\r\n"

	got := redactCredentialHeaderLines(raw)
	for _, leaked := range []string{
		"eyJsecret",
		"agents_im_session=",
		"admin-secret-value",
		"internal-secret-value",
		"api-key-value",
	} {
		if strings.Contains(got, leaked) {
			t.Fatalf("redacted log still contains %q: %s", leaked, got)
		}
	}
	for _, want := range []string{
		"Host: agtim.io",
		"Referer: https://agtim.io/profile",
		"Authorization: [REDACTED]",
		"Cookie: [REDACTED]",
		"Set-Cookie: [REDACTED]",
		"X-Admin-Token: [REDACTED]",
		"X-Internal-Token: [REDACTED]",
		"X-Api-Key: [REDACTED]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("redacted log missing %q: %s", want, got)
		}
	}
}

func TestRedactLogValueLeavesNonStringsAlone(t *testing.T) {
	value := map[string]string{"status": "ok"}
	if got := redactLogValue(value); got == nil {
		t.Fatal("non-string log value became nil")
	}
}
