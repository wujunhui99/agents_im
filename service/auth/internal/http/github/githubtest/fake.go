// Package githubtest provides a minimal in-process GitHub OAuth server for
// tests: authorization redirect, access-token exchange, user profile and email
// list. It is imported only by tests but lives outside _test.go so both the
// github provider tests and the oauth server flow tests can share it.
package githubtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// Email is one GitHub email address entry.
type Email struct {
	Email    string
	Primary  bool
	Verified bool
}

// Server is a fake GitHub OAuth provider and REST API.
type Server struct {
	*httptest.Server

	ClientID     string
	ClientSecret string
	RedirectURL  string
	// Code is the only accepted authorization code.
	Code string
	// AccessToken is the only accepted bearer token.
	AccessToken string
	// UserID/Login/Name/AvatarURL are returned by GET /user.
	UserID    int64
	Login     string
	Name      string
	AvatarURL string
	// Emails are returned by GET /user/emails.
	Emails []Email
	// TokenStatus, UserStatus and EmailsStatus, when non-zero and not 200,
	// make the corresponding endpoint fail.
	TokenStatus  int
	UserStatus   int
	EmailsStatus int
	// EnforceSingleUse makes the token endpoint reject a replayed authorization
	// code (GitHub does this; default off so one fake can serve several logins).
	EnforceSingleUse bool

	mu        sync.Mutex
	codeUsed  bool
	exchanges int
}

// New starts a fake GitHub server with one verified primary email.
func New() *Server {
	s := &Server{
		ClientID:     "github-client-id",
		ClientSecret: "github-client-secret",
		Code:         "github-authorization-code",
		AccessToken:  "gho_test_access_token",
		UserID:       424242,
		Login:        "octocat",
		Name:         "The Octocat",
		AvatarURL:    "https://avatars.githubusercontent.com/u/424242?v=4",
		Emails: []Email{
			{Email: "octocat@example.test", Primary: true, Verified: true},
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login/oauth/authorize", s.handleAuthorize)
	mux.HandleFunc("POST /login/oauth/access_token", s.handleToken)
	mux.HandleFunc("GET /user", s.handleUser)
	mux.HandleFunc("GET /user/emails", s.handleEmails)
	s.Server = httptest.NewServer(mux)
	return s
}

// AuthorizeURL is the fake authorization endpoint.
func (s *Server) AuthorizeURL() string { return s.URL + "/login/oauth/authorize" }

// TokenURL is the fake access-token endpoint.
func (s *Server) TokenURL() string { return s.URL + "/login/oauth/access_token" }

// APIBaseURL is the fake REST API base.
func (s *Server) APIBaseURL() string { return s.URL }

// Exchanges reports how many times the token endpoint was called successfully.
func (s *Server) Exchanges() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exchanges
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if query.Get("client_id") != s.ClientID {
		http.Error(w, "bad client_id", http.StatusBadRequest)
		return
	}
	if query.Get("redirect_uri") != s.RedirectURL {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	if query.Get("scope") != "user:email" {
		http.Error(w, "bad scope", http.StatusBadRequest)
		return
	}
	if query.Get("allow_signup") != "true" {
		http.Error(w, "bad allow_signup", http.StatusBadRequest)
		return
	}
	state := query.Get("state")
	if state == "" {
		http.Error(w, "missing state", http.StatusBadRequest)
		return
	}
	target, err := url.Parse(s.RedirectURL)
	if err != nil {
		http.Error(w, "bad redirect", http.StatusInternalServerError)
		return
	}
	redirect := target.Query()
	redirect.Set("code", s.Code)
	redirect.Set("state", state)
	target.RawQuery = redirect.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	if status := s.TokenStatus; status != 0 && status != http.StatusOK {
		writeJSON(w, status, map[string]string{"error": "server_error"})
		return
	}
	// GitHub returns token errors as HTTP 200 with an `error` field.
	if r.PostForm.Get("client_id") != s.ClientID || r.PostForm.Get("client_secret") != s.ClientSecret {
		writeJSON(w, http.StatusOK, map[string]string{
			"error":             "incorrect_client_credentials",
			"error_description": "The client_id and/or client_secret passed are incorrect.",
		})
		return
	}
	if r.PostForm.Get("redirect_uri") != s.RedirectURL {
		writeJSON(w, http.StatusOK, map[string]string{"error": "redirect_uri_mismatch"})
		return
	}
	if r.PostForm.Get("code") != s.Code {
		writeJSON(w, http.StatusOK, map[string]string{"error": "bad_verification_code"})
		return
	}
	s.mu.Lock()
	if s.EnforceSingleUse && s.codeUsed {
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]string{"error": "bad_verification_code"})
		return
	}
	s.codeUsed = true
	s.exchanges++
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": s.AccessToken,
		"token_type":   "bearer",
		"scope":        "user:email",
	})
}

func (s *Server) handleUser(w http.ResponseWriter, r *http.Request) {
	if status := s.UserStatus; status != 0 && status != http.StatusOK {
		writeJSON(w, status, map[string]string{"message": "server error"})
		return
	}
	if !s.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         s.UserID,
		"login":      s.Login,
		"name":       s.Name,
		"avatar_url": s.AvatarURL,
		"type":       "User",
	})
}

func (s *Server) handleEmails(w http.ResponseWriter, r *http.Request) {
	if status := s.EmailsStatus; status != 0 && status != http.StatusOK {
		writeJSON(w, status, map[string]string{"message": "server error"})
		return
	}
	if !s.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	emails := make([]map[string]any, 0, len(s.Emails))
	for _, email := range s.Emails {
		emails = append(emails, map[string]any{
			"email":    email.Email,
			"primary":  email.Primary,
			"verified": email.Verified,
			"visibility": func() string {
				if email.Primary {
					return "public"
				}
				return "private"
			}(),
		})
	}
	writeJSON(w, http.StatusOK, emails)
}

func (s *Server) authorized(r *http.Request) bool {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	return header == "Bearer "+s.AccessToken && strings.TrimSpace(r.Header.Get("User-Agent")) != ""
}

// FormatUserID is a helper for tests that compare the OAuth subject.
func (s *Server) FormatUserID() string { return strconv.FormatInt(s.UserID, 10) }

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		_, _ = fmt.Fprint(w, `{"error":"encode_failed"}`)
	}
}
