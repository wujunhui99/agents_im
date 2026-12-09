package observability

import (
	"os"
	"regexp"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"
)

// sensitiveValuePattern matches common credential field assignments inside a
// free-form log line, covering both proto text form (`password:"x"`), JSON
// (`"password":"x"`) and query/CLI forms (`token=x`).
const sensitiveKey = `"?[A-Za-z_]*(?:password|passwd|pwd|secret|token|authorization|credential|api[-_]?key)[A-Za-z_]*"?`

var (
	quotedValuePattern   = regexp.MustCompile(`(?i)("?` + sensitiveKey + `"?(?:\s*[:=]\s*))"[^"]*"`)
	unquotedValuePattern = regexp.MustCompile(`(?i)("?` + sensitiveKey + `"?(?:\s*[:=]\s*))[^\s,;"'}&?]+`)
)

// sensitiveMarkers are the literal substrings every credential key contains.
// They are a deliberately conservative superset of the regex alternatives, so
// this fast path can only skip the regex when nothing could possibly match.
var sensitiveMarkers = [...]string{
	"password", "passwd", "pwd", "secret", "token", "authorization", "credential",
	"apikey", "api_key", "api-key",
}

// hasSensitiveMarker reports whether line may contain a credential key. Log
// lines are overwhelmingly free of these substrings; checking them first avoids
// the regexp engine (regexp.tryBacktrack was ~4.5% of gateway CPU) while the
// patterns stay the single source of truth for the actual redaction.
func hasSensitiveMarker(line string) bool {
	for _, marker := range sensitiveMarkers {
		if strings.Contains(line, marker) {
			return true
		}
	}
	// The regexes are case-insensitive; cover mixed-case keys too. strings.ToLower
	// returns the input unchanged (no allocation) when it has no uppercase ASCII.
	lower := strings.ToLower(line)
	if lower == line {
		return false
	}
	for _, marker := range sensitiveMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// RedactSensitive replaces credential values embedded in a log line with
// [REDACTED]. It is intentionally value-shape agnostic: anything after a known
// credential key is masked, so new token formats need no change here.
func RedactSensitive(line string) string {
	if !hasSensitiveMarker(line) {
		return line
	}
	line = quotedValuePattern.ReplaceAllString(line, `${1}"[REDACTED]"`)
	return unquotedValuePattern.ReplaceAllString(line, `${1}[REDACTED]`)
}

type redactingWriter struct {
	inner logx.Writer
}

// NewRedactingWriter wraps a logx writer so every line is redacted before it
// is written (stdout, file or any collector).
func NewRedactingWriter(inner logx.Writer) logx.Writer {
	return &redactingWriter{inner: inner}
}

func redactValue(v any) any {
	if text, ok := v.(string); ok {
		return RedactSensitive(text)
	}
	return v
}

func (w *redactingWriter) Alert(v any) { w.inner.Alert(redactValue(v)) }

func (w *redactingWriter) Close() error { return w.inner.Close() }

func (w *redactingWriter) Debug(v any, fields ...logx.LogField) {
	w.inner.Debug(redactValue(v), fields...)
}

func (w *redactingWriter) Error(v any, fields ...logx.LogField) {
	w.inner.Error(redactValue(v), fields...)
}

func (w *redactingWriter) Info(v any, fields ...logx.LogField) {
	w.inner.Info(redactValue(v), fields...)
}

func (w *redactingWriter) Severe(v any) { w.inner.Severe(redactValue(v)) }

func (w *redactingWriter) Slow(v any, fields ...logx.LogField) {
	w.inner.Slow(redactValue(v), fields...)
}

func (w *redactingWriter) Stack(v any) { w.inner.Stack(redactValue(v)) }

func (w *redactingWriter) Stat(v any, fields ...logx.LogField) {
	w.inner.Stat(redactValue(v), fields...)
}

// InstallRedactingLogger installs a stdout logger that redacts credential
// values. Call it once, early in main(), before logging any request payload.
func InstallRedactingLogger() {
	logx.SetWriter(NewRedactingWriter(logx.NewWriter(os.Stdout)))
}
