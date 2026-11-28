package observability

import (
	"os"
	"regexp"

	"github.com/zeromicro/go-zero/core/logx"
)

// sensitiveValuePattern matches common credential field assignments inside a
// free-form log line, covering both proto text form (`password:"x"`), JSON
// (`"password":"x"`) and query/CLI forms (`token=x`).
const sensitiveKey = `"?[A-Za-z_]*(?:password|passwd|pwd|secret|token|authorization|credential)[A-Za-z_]*"?`

var (
	quotedValuePattern   = regexp.MustCompile(`(?i)("?` + sensitiveKey + `"?(?:\s*[:=]\s*))"[^"]*"`)
	unquotedValuePattern = regexp.MustCompile(`(?i)("?` + sensitiveKey + `"?(?:\s*[:=]\s*))[^\s,;"'}&?]+`)
)

// RedactSensitive replaces credential values embedded in a log line with
// [REDACTED]. It is intentionally value-shape agnostic: anything after a known
// credential key is masked, so new token formats need no change here.
func RedactSensitive(line string) string {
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
