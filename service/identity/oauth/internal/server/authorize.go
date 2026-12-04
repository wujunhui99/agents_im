package server

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

// authorizeParams is the validated /oauth/authorize request.
type authorizeParams struct {
	ClientID            string
	ClientName          string
	RedirectURI         string
	ResponseType        string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
}

// handleAuthorizeGet renders the minimal Agent login + scope consent screen.
func (s *Server) handleAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	params, client, oauthErr := s.parseAuthorize(r)
	if oauthErr != nil {
		writeAuthorizePageError(w, oauthErr.Status, oauthErr.Description)
		return
	}
	s.renderAuthorizePage(w, http.StatusOK, authorizePageData{
		Params:     params,
		ClientName: displayClientName(client),
		Scopes:     strings.Fields(params.Scope),
	})
}

// handleAuthorizePost verifies the Agent's password, records consent and issues
// the one-time PKCE code.
func (s *Server) handleAuthorizePost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		writeAuthorizePageError(w, http.StatusBadRequest, "malformed form body")
		return
	}
	params, client, oauthErr := s.parseAuthorize(r)
	if oauthErr != nil {
		writeAuthorizePageError(w, oauthErr.Status, oauthErr.Description)
		return
	}
	data := authorizePageData{Params: params, ClientName: displayClientName(client), Scopes: strings.Fields(params.Scope)}

	if r.PostForm.Get("consent") != "approve" {
		redirectAuthorizeError(w, r, params, "access_denied")
		return
	}

	email := strings.TrimSpace(r.PostForm.Get("email"))
	password := r.PostForm.Get("password")
	if email == "" || password == "" {
		data.Error = "Email and password are required."
		s.renderAuthorizePage(w, http.StatusUnauthorized, data)
		return
	}
	login, err := s.store.FindAgentLogin(r.Context(), email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			data.Error = "Invalid email or password."
			s.renderAuthorizePage(w, http.StatusUnauthorized, data)
			return
		}
		s.logger.Printf("oauth: authorize login lookup: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(login.PasswordHash), []byte(password)) != nil {
		data.Error = "Invalid email or password."
		s.renderAuthorizePage(w, http.StatusUnauthorized, data)
		return
	}
	if !login.EmailVerified {
		data.Error = "This agent's email is not verified yet."
		s.renderAuthorizePage(w, http.StatusForbidden, data)
		return
	}
	if client.AccountID != "" && login.AccountID != client.AccountID {
		// A pre-provisioned Agent client may only be authorized by its owner;
		// a shared browser session from another agent must not mint a code for
		// it. DCR/CIMD clients have no owner (account_id is empty): any Agent
		// that logs in can authorize them, and the granted identity is recorded
		// on the code/token rows.
		data.Error = "This client belongs to a different agent account."
		s.renderAuthorizePage(w, http.StatusForbidden, data)
		return
	}
	if strings.TrimSpace(login.PublicID) == "" {
		data.Error = "This agent has no public id."
		s.renderAuthorizePage(w, http.StatusForbidden, data)
		return
	}

	code, err := s.newAuthorizationCode()
	if err != nil {
		s.logger.Printf("oauth: generate authorization code: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "failed to issue the authorization code")
		return
	}
	now := s.now().UTC()
	if err := s.store.SaveAuthorizationCode(r.Context(), store.AuthorizationCode{
		CodeHash:      hashOpaqueToken(code),
		ClientID:      client.ClientID,
		AccountID:     login.AccountID,
		RedirectURI:   params.RedirectURI,
		CodeChallenge: params.CodeChallenge,
		Scope:         params.Scope,
		ExpiresAt:     now.Add(time.Duration(s.cfg.AuthCodeTTL) * time.Second),
	}); err != nil {
		s.logger.Printf("oauth: save authorization code: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "failed to issue the authorization code")
		return
	}
	if err := s.store.UpsertConsent(r.Context(), login.AccountID, client.ClientID, params.Scope); err != nil {
		// Consent is advisory in P1: the code is already minted and the Agent
		// explicitly approved in this request. Log and continue.
		s.logger.Printf("oauth: upsert consent: %v", err)
	}

	redirect, err := url.Parse(params.RedirectURI)
	if err != nil {
		writeAuthorizePageError(w, http.StatusBadRequest, "redirect_uri is invalid")
		return
	}
	query := redirect.Query()
	query.Set("code", code)
	if params.State != "" {
		query.Set("state", params.State)
	}
	redirect.RawQuery = query.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

// parseAuthorize validates every authorize parameter. redirect_uri is only ever
// used after this function succeeds and an exact whitelist match is proven.
func (s *Server) parseAuthorize(r *http.Request) (authorizeParams, *store.Client, *oauthError) {
	if r.Form == nil {
		if err := r.ParseForm(); err != nil {
			return authorizeParams{}, nil, errInvalidRequest("malformed request")
		}
	}
	get := func(key string) string { return strings.TrimSpace(r.Form.Get(key)) }

	params := authorizeParams{
		ClientID:            get("client_id"),
		RedirectURI:         r.Form.Get("redirect_uri"),
		ResponseType:        get("response_type"),
		Scope:               get("scope"),
		State:               r.Form.Get("state"),
		CodeChallenge:       get("code_challenge"),
		CodeChallengeMethod: get("code_challenge_method"),
	}
	if params.ClientID == "" {
		return authorizeParams{}, nil, errInvalidRequest("client_id is required")
	}
	client, err := s.loadClient(r.Context(), params.ClientID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.logger.Printf("oauth: resolve authorize client: %v", err)
			return authorizeParams{}, nil, errInvalidRequest("client metadata document is invalid or unavailable")
		}
		return authorizeParams{}, nil, errInvalidRequest("unknown client_id")
	}
	if client.Revoked {
		return authorizeParams{}, nil, errUnauthorizedClient("client is revoked")
	}
	if !client.HasGrant("authorization_code") {
		return authorizeParams{}, nil, errUnauthorizedClient("client is not allowed to use authorization_code")
	}
	if params.RedirectURI == "" {
		return authorizeParams{}, nil, errInvalidRequest("redirect_uri is required")
	}
	if !client.HasRedirectURI(params.RedirectURI) || !validRedirectURI(params.RedirectURI) {
		return authorizeParams{}, nil, errInvalidRequest("redirect_uri is not registered for this client")
	}
	if params.ResponseType != "code" {
		return authorizeParams{}, nil, errInvalidRequest("response_type must be code")
	}
	if params.CodeChallenge == "" {
		return authorizeParams{}, nil, errInvalidRequest("PKCE code_challenge is required")
	}
	if params.CodeChallengeMethod != "" && params.CodeChallengeMethod != pkceMethodS256 {
		return authorizeParams{}, nil, errInvalidRequest("code_challenge_method must be S256")
	}
	if !validCodeChallenge(params.CodeChallenge) {
		return authorizeParams{}, nil, errInvalidRequest("code_challenge must be a base64url S256 challenge")
	}

	if params.Scope == "" {
		params.Scope = client.Scopes
	}
	requested := scope.Parse(params.Scope)
	if len(requested) == 0 {
		return authorizeParams{}, nil, errInvalidScope("requested scope is not a registered MCP scope")
	}
	params.Scope = strings.Join(requested, " ")
	if !scope.IsSubset(params.Scope, client.Scopes) {
		return authorizeParams{}, nil, errInvalidScope("requested scope exceeds the client's allowed scopes")
	}
	return params, client, nil
}

// displayClientName is the human label shown on the consent page. Dynamic
// clients may omit client_name.
func displayClientName(client *store.Client) string {
	if client == nil {
		return "MCP client"
	}
	if name := strings.TrimSpace(client.ClientName); name != "" {
		return name
	}
	return "MCP client"
}

type authorizePageData struct {
	Params     authorizeParams
	ClientName string
	Scopes     []string
	Error      string
}

func (s *Server) renderAuthorizePage(w http.ResponseWriter, status int, data authorizePageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'")
	w.WriteHeader(status)
	if err := authorizeTemplate.Execute(w, data); err != nil {
		s.logger.Printf("oauth: render authorize page: %v", err)
	}
}

// redirectAuthorizeError returns an RFC 6749 error to an already-validated
// redirect_uri.
func redirectAuthorizeError(w http.ResponseWriter, r *http.Request, params authorizeParams, code string) {
	redirect, err := url.Parse(params.RedirectURI)
	if err != nil {
		writeAuthorizePageError(w, http.StatusBadRequest, "redirect_uri is invalid")
		return
	}
	query := redirect.Query()
	query.Set("error", code)
	if params.State != "" {
		query.Set("state", params.State)
	}
	redirect.RawQuery = query.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

var authorizeTemplate = template.Must(template.New("authorize").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorize {{.ClientName}}</title>
<style>
body{font-family:system-ui,sans-serif;max-width:32rem;margin:3rem auto;padding:0 1rem;color:#111}
h1{font-size:1.4rem}
ul{background:#f5f5f5;padding:1rem 1rem 1rem 2rem;border-radius:.5rem}
label{display:block;margin:.75rem 0 .25rem}
input[type=email],input[type=password]{width:100%;padding:.5rem;box-sizing:border-box}
.notice{color:#b00020}
button{margin-top:1rem;padding:.6rem 1.1rem}
small{color:#555}
</style>
</head>
<body>
<h1>Authorize {{.ClientName}}</h1>
<p><strong>{{.ClientName}}</strong> is asking to act as your agent with these scopes:</p>
<ul>{{range .Scopes}}<li><code>{{.}}</code></li>{{end}}</ul>
{{if .Error}}<p class="notice">{{.Error}}</p>{{end}}
<form method="post" action="/oauth/authorize">
  <input type="hidden" name="client_id" value="{{.Params.ClientID}}">
  <input type="hidden" name="redirect_uri" value="{{.Params.RedirectURI}}">
  <input type="hidden" name="response_type" value="{{.Params.ResponseType}}">
  <input type="hidden" name="scope" value="{{.Params.Scope}}">
  <input type="hidden" name="state" value="{{.Params.State}}">
  <input type="hidden" name="code_challenge" value="{{.Params.CodeChallenge}}">
  <input type="hidden" name="code_challenge_method" value="{{.Params.CodeChallengeMethod}}">
  <label for="email">Agent email</label>
  <input id="email" name="email" type="email" autocomplete="username" required>
  <label for="password">Password</label>
  <input id="password" name="password" type="password" autocomplete="current-password" required>
  <label><input type="checkbox" name="consent" value="approve" required> I approve these scopes</label>
  <button type="submit">Authorize</button>
</form>
<p><small>Only the agent that owns this client can authorize it.</small></p>
</body>
</html>
`))
