package observability

import "testing"

func TestRedactSensitive(t *testing.T) {
	cases := map[string]string{
		`fail - /auth.v1.Auth/Login - identifier:"bob"  password:"s3cret!"`: `fail - /auth.v1.Auth/Login - identifier:"bob"  password:"[REDACTED]"`,
		`{"password":"p@ss","identifier":"bob"}`:                            `{"password":"[REDACTED]","identifier":"bob"}`,
		`token=abc123&user=bob`:                                             `token=[REDACTED]&user=bob`,
		`no credentials here`:                                               `no credentials here`,
		`{"apiKey":"sk-secret-abcd","baseUrl":"https://api.deepseek.com"}`:  `{"apiKey":"[REDACTED]","baseUrl":"https://api.deepseek.com"}`,
		`api_key=sk-secret-abcd&model=deepseek-chat`:                        `api_key=[REDACTED]&model=deepseek-chat`,
	}
	for in, want := range cases {
		if got := RedactSensitive(in); got != want {
			t.Fatalf("RedactSensitive(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRedactSensitiveKeepsMixedCaseKeys pins that the contains-based fast path
// still hands case-insensitive keys to the regexes.
func TestRedactSensitiveKeepsMixedCaseKeys(t *testing.T) {
	cases := map[string]string{
		`PASSWORD:"s3cret"`:                    `PASSWORD:"[REDACTED]"`,
		`{"Access_Token":"abc","user":"bob"}`:  `{"Access_Token":"[REDACTED]","user":"bob"}`,
		`Authorization=Bearer abc`:             `Authorization=[REDACTED] abc`,
		`PWD=hunter2`:                          `PWD=[REDACTED]`,
		`credentials and tokens are words too`: `credentials and tokens are words too`,
	}
	for in, want := range cases {
		if got := RedactSensitive(in); got != want {
			t.Fatalf("RedactSensitive(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRedactSensitiveFastPathDoesNotAllocate proves the common log line never
// enters the regexp engine and never allocates: the result is the input string
// itself.
func TestRedactSensitiveFastPathDoesNotAllocate(t *testing.T) {
	line := `level=info msg="send message accepted" conversation_id=group:g1 seq=42 user_id=usr_a`
	if got := RedactSensitive(line); got != line {
		t.Fatalf("fast path changed the line: %q", got)
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = RedactSensitive(line) }); allocs != 0 {
		t.Fatalf("no-marker redaction allocated %.1f objects, want 0 (regexp must not run)", allocs)
	}
}

var benchmarkRedactSink string

func BenchmarkRedactSensitiveNoMarker(b *testing.B) {
	line := `level=info msg="send message accepted" conversation_id=group:g1 seq=42 user_id=usr_a`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchmarkRedactSink = RedactSensitive(line)
	}
}

// BenchmarkRedactSensitiveNoMarkerLegacy measures the pre-fast-path cost (both
// regexes always run) so the improvement is reproducible on any machine.
func BenchmarkRedactSensitiveNoMarkerLegacy(b *testing.B) {
	line := `level=info msg="send message accepted" conversation_id=group:g1 seq=42 user_id=usr_a`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := quotedValuePattern.ReplaceAllString(line, `${1}"[REDACTED]"`)
		benchmarkRedactSink = unquotedValuePattern.ReplaceAllString(out, `${1}[REDACTED]`)
	}
}

func BenchmarkRedactSensitiveWithMarker(b *testing.B) {
	line := `level=info msg="login" identifier="bob" password:"s3cret!" token=abc123`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchmarkRedactSink = RedactSensitive(line)
	}
}
