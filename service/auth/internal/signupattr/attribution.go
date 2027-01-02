// Package signupattr carries sanitized first-touch UTM attribution for new
// human signups. It stores only campaign parameters and a stripped referrer:
// never emails, IP addresses, cookies, or free-form user data.
package signupattr

import (
	"context"
	"net/url"
	"strings"

	"google.golang.org/grpc/metadata"
)

const (
	// OriginAgtim is the signup origin for the main web app.
	OriginAgtim = "agtim.io"
	// OriginMailAgtim is the signup origin for the Agent Mail web app.
	OriginMailAgtim = "mail.agtim.io"

	maxTokenLen    = 64
	maxReferrerLen = 255

	// Internal gRPC metadata keys used between the auth HTTP BFF and the auth
	// RPC service in the same process. All keys are lowercase as gRPC requires.
	mdOrigin   = "x-signup-origin"
	mdSource   = "x-signup-utm-source"
	mdMedium   = "x-signup-utm-medium"
	mdCampaign = "x-signup-utm-campaign"
	mdContent  = "x-signup-utm-content"
	mdTerm     = "x-signup-utm-term"
	mdReferrer = "x-signup-referrer"
)

// Attribution is the first-touch acquisition record of one human account.
// Empty values mean unknown / not supplied.
type Attribution struct {
	SignupOrigin string `json:"signup_origin,omitempty"`
	UTMSource    string `json:"utm_source,omitempty"`
	UTMMedium    string `json:"utm_medium,omitempty"`
	UTMCampaign  string `json:"utm_campaign,omitempty"`
	UTMContent   string `json:"utm_content,omitempty"`
	UTMTerm      string `json:"utm_term,omitempty"`
	Referrer     string `json:"referrer,omitempty"`
}

// Empty reports whether the record carries no attribution at all.
func (a Attribution) Empty() bool {
	return a.SignupOrigin == "" && a.UTMSource == "" && a.UTMMedium == "" &&
		a.UTMCampaign == "" && a.UTMContent == "" && a.UTMTerm == "" && a.Referrer == ""
}

// Normalize returns a sanitized copy: UTM tokens are lowercased, limited to
// [a-z0-9._-] and truncated; signup_origin is allowlisted to the two known web
// origins; the referrer keeps only scheme, host and path.
func (a Attribution) Normalize() Attribution {
	return Attribution{
		SignupOrigin: NormalizeOrigin(a.SignupOrigin),
		UTMSource:    sanitizeToken(a.UTMSource),
		UTMMedium:    sanitizeToken(a.UTMMedium),
		UTMCampaign:  sanitizeToken(a.UTMCampaign),
		UTMContent:   sanitizeToken(a.UTMContent),
		UTMTerm:      sanitizeToken(a.UTMTerm),
		Referrer:     SanitizeReferrer(a.Referrer),
	}
}

// NormalizeOrigin accepts the two explicit signup origins (optionally as a URL
// or a www alias) and returns "" for anything else. Unknown must stay unknown:
// never guess an origin from an arbitrary host.
func NormalizeOrigin(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return ""
	}
	host := strings.TrimSuffix(value, "/")
	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil {
			return ""
		}
		host = strings.ToLower(parsed.Hostname())
	}
	switch host {
	case "agtim.io", "www.agtim.io":
		return OriginAgtim
	case "mail.agtim.io":
		return OriginMailAgtim
	default:
		return ""
	}
}

// OriginForURL maps an absolute return_to URL to its signup origin. An empty
// URL returns "" so callers can apply their own default.
func OriginForURL(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return NormalizeOrigin(parsed.Hostname())
}

// SanitizeReferrer strips userinfo, query, fragment and any non-http(s)
// scheme. This prevents analytics from storing search queries, tokens or other
// personal data that third-party referrer URLs often contain.
func SanitizeReferrer(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return ""
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if parsed.Port() != "" {
		host += ":" + parsed.Port()
	}
	if host == "" {
		return ""
	}
	path := parsed.EscapedPath()
	if path == "/" {
		path = ""
	}
	out := scheme + "://" + host + path
	if len(out) > maxReferrerLen {
		out = out[:maxReferrerLen]
	}
	return out
}

// sanitizeToken lowercases a UTM value and keeps only [a-z0-9._-]. Runs of
// disallowed characters become one "-" so "Hacker News" becomes "hacker-news".
func sanitizeToken(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return ""
	}
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if r == '-' {
			if !lastDash {
				b.WriteRune(r)
			}
			lastDash = true
			continue
		}
		if r == '.' || r == '_' {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-._")
	if len(out) > maxTokenLen {
		out = strings.TrimRight(out[:maxTokenLen], "-._")
	}
	return out
}

// FromQuery reads attribution parameters from a URL query (social login start
// and registration links). Values are sanitized; origin is not trusted from
// query here and is set by the caller from a validated return_to/default host.
func FromQuery(values url.Values) Attribution {
	return Attribution{
		UTMSource:   values.Get("utm_source"),
		UTMMedium:   values.Get("utm_medium"),
		UTMCampaign: values.Get("utm_campaign"),
		UTMContent:  values.Get("utm_content"),
		UTMTerm:     values.Get("utm_term"),
		Referrer:    values.Get("referrer"),
	}.Normalize()
}

type contextKey struct{}

// WithContext stores attribution in a local context for in-process signup
// flows (social OAuth account creation).
func WithContext(ctx context.Context, a Attribution) context.Context {
	a = a.Normalize()
	if a.Empty() {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, a)
}

// WithOutgoingMetadata attaches sanitized attribution to outgoing gRPC
// metadata. The auth HTTP BFF uses it before calling the auth RPC service.
func WithOutgoingMetadata(ctx context.Context, a Attribution) context.Context {
	a = a.Normalize()
	if a.Empty() {
		return ctx
	}
	pairs := []string{
		mdOrigin, a.SignupOrigin,
		mdSource, a.UTMSource,
		mdMedium, a.UTMMedium,
		mdCampaign, a.UTMCampaign,
		mdContent, a.UTMContent,
		mdTerm, a.UTMTerm,
		mdReferrer, a.Referrer,
	}
	return metadata.AppendToOutgoingContext(ctx, pairs...)
}

// FromContext returns attribution carried by a local context value or by
// incoming gRPC metadata. The returned record is sanitized.
func FromContext(ctx context.Context) (Attribution, bool) {
	if ctx == nil {
		return Attribution{}, false
	}
	if value, ok := ctx.Value(contextKey{}).(Attribution); ok {
		value = value.Normalize()
		return value, !value.Empty()
	}
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return Attribution{}, false
	}
	first := func(key string) string {
		values := md.Get(key)
		if len(values) == 0 {
			return ""
		}
		return values[0]
	}
	a := Attribution{
		SignupOrigin: first(mdOrigin),
		UTMSource:    first(mdSource),
		UTMMedium:    first(mdMedium),
		UTMCampaign:  first(mdCampaign),
		UTMContent:   first(mdContent),
		UTMTerm:      first(mdTerm),
		Referrer:     first(mdReferrer),
	}.Normalize()
	if a.Empty() {
		return Attribution{}, false
	}
	return a, true
}
