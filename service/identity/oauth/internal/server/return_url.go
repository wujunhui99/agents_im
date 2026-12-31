package server

import (
	"errors"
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

// allowedReturnOrigins is the allowlist for OAuth return_to: the main web
// origin, the mail web origin, the configured completion-page origins and any
// explicit local-dev extras.
func (s *Server) allowedReturnOrigins() map[string]struct{} {
	origins := make(map[string]struct{})
	add := func(raw string) {
		if origin, ok := normalizeOrigin(raw); ok {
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

// socialCompleteURL returns the SPA completion page for the provider. With a
// validated return origin it uses that origin's fixed /auth/<provider>/complete
// path; otherwise it preserves the legacy configured CompleteURL.
func (s *Server) socialCompleteURL(provider, returnOrigin string) (*url.URL, error) {
	if returnOrigin != "" {
		parsed, err := url.Parse(strings.TrimRight(returnOrigin, "/") + "/auth/" + provider + "/complete")
		if err != nil || !parsed.IsAbs() || parsed.Host == "" {
			return nil, errors.New("complete url is invalid")
		}
		return parsed, nil
	}
	if provider == githubProvider {
		if s.github != nil && s.github.CompleteURL() != nil {
			return s.github.CompleteURL(), nil
		}
		parsed, err := url.Parse(strings.TrimSpace(s.cfg.GitHub.CompleteURL))
		if err != nil || !parsed.IsAbs() {
			return nil, errors.New("github complete url is invalid")
		}
		return parsed, nil
	}
	return s.googleCompleteURL()
}
