package server

import (
	"net/url"
	"strings"
)

// normalizeOrigin parses an exact http(s) origin (optionally with a trailing
// slash). Paths, queries, fragments and userinfo are rejected so a return_to
// value can never smuggle an open redirect through the OAuth flow.
func normalizeOrigin(raw string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil {
		return "", false
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", false
	}
	if (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host), true
}

// urlOrigin extracts the exact scheme://host origin of an absolute http(s) URL
// (paths allowed). Used for origins derived from redirect/issuer URLs.
func urlOrigin(raw string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil {
		return "", false
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", false
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host), true
}

// allowedReturnOrigins is the allowlist for OAuth return_to: the main web
// origin, the mail web origin, the configured completion-page origins and any
// explicit local-dev extras.
func (s *Server) allowedReturnOrigins() map[string]struct{} {
	origins := make(map[string]struct{})
	add := func(raw string) {
		if origin, ok := normalizeOrigin(raw); ok {
			origins[origin] = struct{}{}
			return
		}
		// CompleteURL points at an SPA page (/c/auth/<provider>/complete);
		// its origin is the completion origin and must stay allowlisted.
		if origin, ok := urlOrigin(raw); ok {
			origins[origin] = struct{}{}
		}
	}
	add(s.cfg.WebBaseURL)
	add(s.cfg.MailWebBaseURL)
	add(s.cfg.Google.CompleteURL)
	add(s.cfg.GitHub.CompleteURL)
	for _, raw := range s.cfg.ExtraReturnOrigins {
		add(raw)
	}
	return origins
}

// allowedRequestOrigins is the allowlist for browser Origin/Referer checks on
// the social login start/exchange endpoints. It includes every return origin,
// the issuer origin and the configured provider redirect origins.
func (s *Server) allowedRequestOrigins() map[string]struct{} {
	origins := s.allowedReturnOrigins()
	add := func(raw string) {
		if origin, ok := urlOrigin(raw); ok {
			origins[origin] = struct{}{}
		}
	}
	add(s.cfg.IssuerURL)
	add(s.cfg.Google.RedirectURL)
	add(s.cfg.GitHub.RedirectURL)
	return origins
}

// resolveReturnOrigin validates return_to. Empty means the configured default
// completion page (main web). A non-empty value must be an allowlisted origin.
func (s *Server) resolveReturnOrigin(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	origin, ok := normalizeOrigin(raw)
	if !ok {
		return "", false
	}
	if _, allowed := s.allowedReturnOrigins()[origin]; !allowed {
		return "", false
	}
	return origin, true
}
