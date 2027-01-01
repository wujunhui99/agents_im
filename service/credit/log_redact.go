package main

import (
	"os"
	"regexp"

	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/observability"
)

// credentialHeaderLinePattern matches a whole HTTP header line carrying a
// credential. go-zero's request log dumps full requests on 5xx; without this
// pass the shared redactor only masks the first token of "Authorization:
// Bearer <jwt>" and does not recognize Cookie at all.
var credentialHeaderLinePattern = regexp.MustCompile(
	`(?im)^([ \t]*)((?:proxy-)?authorization|cookie|set-cookie|x-admin-token|x-internal-token|x-api-key)([ \t]*:[ \t]*).*$`,
)

func redactCredentialHeaderLines(text string) string {
	return credentialHeaderLinePattern.ReplaceAllString(text, "${1}${2}${3}[REDACTED]")
}

func redactLogValue(v any) any {
	if text, ok := v.(string); ok {
		return redactCredentialHeaderLines(text)
	}
	return v
}

// credentialHeaderRedactingWriter applies whole-header-line redaction before
// the shared redacting logger, so the request dump never reaches stdout with
// Authorization or cookie values intact.
type credentialHeaderRedactingWriter struct {
	inner logx.Writer
}

func (w *credentialHeaderRedactingWriter) Alert(v any) { w.inner.Alert(redactLogValue(v)) }

func (w *credentialHeaderRedactingWriter) Close() error { return w.inner.Close() }

func (w *credentialHeaderRedactingWriter) Debug(v any, fields ...logx.LogField) {
	w.inner.Debug(redactLogValue(v), fields...)
}

func (w *credentialHeaderRedactingWriter) Error(v any, fields ...logx.LogField) {
	w.inner.Error(redactLogValue(v), fields...)
}

func (w *credentialHeaderRedactingWriter) Info(v any, fields ...logx.LogField) {
	w.inner.Info(redactLogValue(v), fields...)
}

func (w *credentialHeaderRedactingWriter) Severe(v any) { w.inner.Severe(redactLogValue(v)) }

func (w *credentialHeaderRedactingWriter) Slow(v any, fields ...logx.LogField) {
	w.inner.Slow(redactLogValue(v), fields...)
}

func (w *credentialHeaderRedactingWriter) Stack(v any) { w.inner.Stack(redactLogValue(v)) }

func (w *credentialHeaderRedactingWriter) Stat(v any, fields ...logx.LogField) {
	w.inner.Stat(redactLogValue(v), fields...)
}

func installRedactingLogger() {
	logx.SetWriter(&credentialHeaderRedactingWriter{
		inner: observability.NewRedactingWriter(logx.NewWriter(os.Stdout)),
	})
}
