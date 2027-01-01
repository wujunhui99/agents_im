package server

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

// authorizeParams is the validated /c/auth/oauth/authorize request.
type authorizeParams struct {
	ClientID            string
	ClientName          string
	RedirectURI         string
	ResponseType        string
	Scope               string
	Resource            string
	MailOnly            bool
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
}

// errNoHumanSession reports a missing/invalid browser session. It is not an
// OAuth error: /c/auth/oauth/authorize sends the browser to the web login page instead.
var errNoHumanSession = errors.New("oauth: no human session")

// agentChoiceCreate is the authorize-form value that asks to create a new
// owned Agent instead of selecting one of the current owner's Agents.
const agentChoiceCreate = "__new__"

// consentScope is one scope row on the authorization page: the registered code
// and its human-readable label.
type consentScope struct {
	Code  string
	Label string
}

// handleAuthorizeGet renders the human consent page. The human is identified by
// the HttpOnly session cookie set by human login routes (for example
// /auth/login/with-email-code, Google/GitHub exchange and Passkey login); no
// password form is rendered.
func (s *Server) handleAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	params, client, oauthErr := s.parseAuthorize(r)
	if oauthErr != nil {
		writeAuthorizePageError(w, oauthErr.Status, oauthErr.Description)
		return
	}
	human, err := s.humanSession(r)
	if err != nil {
		if errors.Is(err, errNoHumanSession) {
			s.redirectToLogin(w, r)
			return
		}
		s.logger.Printf("oauth: resolve human session: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
		return
	}
	if ok, err := s.clientOwner(r, client, human); err != nil {
		s.logger.Printf("oauth: resolve client owner: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
		return
	} else if !ok {
		writeAuthorizePageError(w, http.StatusForbidden, "此 MCP 客户端属于其他 Agent 账号，当前登录的人类账号无法授权。")
		return
	}
	if params.MailOnly {
		// Agent Mail-only OAuth authenticates the human account directly: no
		// Agent lookup, quota count or provisioning is involved.
		s.renderAuthorizePage(w, http.StatusOK, authorizePageData{
			Params:       params,
			ClientName:   displayClientName(client),
			HumanEmail:   human.Email,
			Scopes:       scopeViews(params.Scope),
			ConsentToken: s.newConsentToken(params, human.AccountID),
		})
		return
	}
	if client.Source == store.ClientSourceAgent {
		// Legacy pre-provisioned clients keep their global oauth_clients.account_id
		// binding (already guarded by the same-email clientOwner check above).
		var agent *store.Account
		if client.AccountID != "" {
			agent, err = s.store.FindAccount(r.Context(), client.AccountID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.logger.Printf("oauth: find bound agent for client: %v", err)
				writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
				return
			}
		}
		if agent == nil {
			// Preserve the old same-email fallback for legacy clients without a
			// global account_id; never list or create an Agent for this path.
			agent, err = s.store.FindAgentByEmail(r.Context(), normalizeEmail(human.Email))
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.logger.Printf("oauth: find legacy agent by email: %v", err)
				writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
				return
			}
		}
		if agent == nil || !agent.IsAgent() {
			writeAuthorizePageError(w, http.StatusInternalServerError, "该 MCP 客户端没有可用的绑定 Agent")
			return
		}
		suspended, suspendErr := s.store.IsAgentSuspended(r.Context(), agent.AccountID)
		if suspendErr != nil {
			s.logger.Printf("oauth: check agent suspension: %v", suspendErr)
			writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
			return
		}
		data := authorizePageData{
			Params:           params,
			ClientName:       displayClientName(client),
			HumanEmail:       human.Email,
			FixedAgent:       true,
			AgentPublicID:    agent.PublicID,
			AgentDisplayName: agent.DisplayName,
			Scopes:           scopeViews(params.Scope),
			ConsentToken:     s.newConsentToken(params, human.AccountID),
		}
		if suspended {
			data.Error = "AGENT_SUSPENDED：该 Agent 已因超出当前套餐的 Agent 名额被暂停，升级套餐或恢复权益后将自动解除暂停。"
		}
		s.renderAuthorizePage(w, http.StatusOK, data)
		return
	}

	// DCR/CIMD clients: the human explicitly chooses one of their own Agents
	// (or creates a new one) on every authorization. The previous client
	// binding is never used to preselect an Agent.
	agents, err := s.store.ListOwnedAgents(r.Context(), human.AccountID)
	if err != nil {
		s.logger.Printf("oauth: list owned agents: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
		return
	}
	quotaLimit, quotaErr := s.store.EffectiveAgentLimit(r.Context(), human.AccountID, s.cfg.AgentOwnerFreeQuota, s.now().UTC())
	if quotaErr != nil {
		s.logger.Printf("oauth: resolve effective agent quota: %v", quotaErr)
		writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
		return
	}
	options := make([]agentOption, 0, len(agents))
	for _, owned := range agents {
		options = append(options, agentOption{
			PublicID:    owned.PublicID,
			DisplayName: owned.DisplayName,
			Suspended:   owned.Suspended,
		})
	}
	quotaUsed := len(agents)
	s.renderAuthorizePage(w, http.StatusOK, authorizePageData{
		Params:        params,
		ClientName:    displayClientName(client),
		HumanEmail:    human.Email,
		AgentOptions:  options,
		QuotaUsed:     quotaUsed,
		QuotaLimit:    quotaLimit,
		QuotaExceeded: quotaUsed >= quotaLimit,
		Scopes:        scopeViews(params.Scope),
		ConsentToken:  s.newConsentToken(params, human.AccountID),
	})
}

// handleAuthorizePost consumes the one-time consent token, honors the human's
// explicit Agent choice (or the legacy pre-provisioned binding), records consent
// and issues the one-time PKCE code.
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
	human, err := s.humanSession(r)
	if err != nil {
		if errors.Is(err, errNoHumanSession) {
			s.redirectToLoginWithParams(w, r, params)
			return
		}
		s.logger.Printf("oauth: resolve human session: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
		return
	}
	// CSRF: the form token is bound to this human, client, redirect_uri, scope,
	// PKCE challenge and state, and expires after 10 minutes. A missing, forged
	// or stale token never reaches the approve branch (and never redirects).
	if err := s.verifyConsentToken(r.PostForm.Get("consent_token"), params, human.AccountID); err != nil {
		writeAuthorizePageError(w, http.StatusBadRequest, "授权请求已过期或校验失败，请返回 MCP 客户端重新发起授权。")
		return
	}
	if r.PostForm.Get("consent") != "approve" {
		redirectAuthorizeError(w, r, params, "access_denied")
		return
	}
	if ok, err := s.clientOwner(r, client, human); err != nil {
		s.logger.Printf("oauth: resolve client owner: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "the authorization server is unavailable")
		return
	} else if !ok {
		writeAuthorizePageError(w, http.StatusForbidden, "此 MCP 客户端属于其他 Agent 账号，当前登录的人类账号无法授权。")
		return
	}
	if params.MailOnly {
		// Human OAuth grant for the Agent Mail-only MCP surface: issue the code
		// and record consent under the human account without creating/provisioning
		// any Agent, profile, owner or client-binding row.
		code, err := s.newAuthorizationCode()
		if err != nil {
			s.logger.Printf("oauth: generate authorization code: %v", err)
			writeAuthorizePageError(w, http.StatusInternalServerError, "failed to issue the authorization code")
			return
		}
		now := s.now().UTC()
		if err := s.store.SaveHumanAuthorizationGrant(r.Context(), *human,
			store.AuthorizationCode{
				CodeHash:      hashOpaqueToken(code),
				ClientID:      client.ClientID,
				RedirectURI:   params.RedirectURI,
				CodeChallenge: params.CodeChallenge,
				Scope:         params.Scope,
				ExpiresAt:     now.Add(time.Duration(s.cfg.AuthCodeTTL) * time.Second),
			},
			store.Consent{
				ClientID: client.ClientID,
				Scope:    params.Scope,
			}); err != nil {
			s.logger.Printf("oauth: save human mail authorization grant: %v", err)
			writeAuthorizePageError(w, http.StatusInternalServerError, "failed to issue the authorization code")
			return
		}
		redirectAuthorizationCode(w, r, params, code)
		return
	}

	var selection store.AgentSelection
	var provision store.AgentProvision
	if client.Source != store.ClientSourceAgent {
		// Full MCP (DCR/CIMD) requires an explicit choice on every consent:
		// either an Agent owned by this human or "create a new Agent" within
		// the remaining quota. A missing or invalid choice never provisions.
		choice := strings.TrimSpace(r.PostForm.Get("agent_id"))
		switch choice {
		case "":
			writeAuthorizePageError(w, http.StatusBadRequest, "请选择要授权的 Agent。")
			return
		case agentChoiceCreate:
			selection.CreateNew = true
			provision, err = newAgentProvision(human.Email, client.ClientName)
			if err != nil {
				s.logger.Printf("oauth: mint agent ids: %v", err)
				writeAuthorizePageError(w, http.StatusInternalServerError, "failed to provision the agent account")
				return
			}
		default:
			if !strings.HasPrefix(choice, "agt_") || !publicid.IsPublicID(choice) {
				writeAuthorizePageError(w, http.StatusBadRequest, "请选择你拥有的 Agent。")
				return
			}
			selection.AgentPublicID = choice
		}
	}
	code, err := s.newAuthorizationCode()
	if err != nil {
		s.logger.Printf("oauth: generate authorization code: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "failed to issue the authorization code")
		return
	}
	now := s.now().UTC()
	agent, err := s.store.EnsureAgentAndSaveGrant(r.Context(), *human, client.ClientID, s.cfg.AgentOwnerFreeQuota, now, selection, provision,
		store.AuthorizationCode{
			CodeHash:      hashOpaqueToken(code),
			ClientID:      client.ClientID,
			RedirectURI:   params.RedirectURI,
			CodeChallenge: params.CodeChallenge,
			Scope:         params.Scope,
			ExpiresAt:     now.Add(time.Duration(s.cfg.AuthCodeTTL) * time.Second),
		},
		store.Consent{
			ClientID: client.ClientID,
			Scope:    params.Scope,
		})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrAgentQuotaExceeded):
			redirectAuthorizeErrorDescription(w, r, params, "access_denied", "AGENT_QUOTA_EXCEEDED")
			return
		case errors.Is(err, store.ErrAgentSuspended):
			redirectAuthorizeErrorDescription(w, r, params, "access_denied", "AGENT_SUSPENDED")
			return
		case errors.Is(err, store.ErrAgentNotOwned), errors.Is(err, store.ErrAgentSelectionRequired):
			writeAuthorizePageError(w, http.StatusBadRequest, "请选择你拥有的 Agent。")
			return
		}
		s.logger.Printf("oauth: save authorization grant: %v", err)
		writeAuthorizePageError(w, http.StatusInternalServerError, "failed to issue the authorization code")
		return
	}

	if client.Source == store.ClientSourceAgent && client.AccountID != "" && agent.AccountID != client.AccountID {
		writeAuthorizePageError(w, http.StatusForbidden, "此 MCP 客户端属于其他 Agent 账号，当前登录的人类账号无法授权。")
		return
	}

	redirectAuthorizationCode(w, r, params, code)
}

// redirectAuthorizationCode sends the browser back to the validated client
// redirect_uri with the one-time authorization code and optional state.
func redirectAuthorizationCode(w http.ResponseWriter, r *http.Request, params authorizeParams, code string) {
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

// humanSession resolves the human account from the human-login session cookie.
// Validation is HS256 + exp (token.Validate), typ must be human (an empty typ is
// a legacy human token), and the subject must project to a hum_ public id.
//
// Login JWTs keep sub = internal account id (session/WS semantics) and carry the
// hum_ public id in uid; tokens issued without uid fall back to sub.
func (s *Server) humanSession(r *http.Request) (*store.Account, error) {
	raw := auth.SessionTokenFromRequest(r)
	if raw == "" {
		return nil, errNoHumanSession
	}
	claims, err := s.tokens.Validate(raw)
	if err != nil {
		return nil, errNoHumanSession
	}
	if claims.Kind() != "human" {
		return nil, errNoHumanSession
	}
	publicID := strings.TrimSpace(claims.PublicUserID)
	if !strings.HasPrefix(publicID, "hum_") {
		publicID = strings.TrimSpace(claims.UserID)
	}
	if !strings.HasPrefix(publicID, "hum_") || !publicid.IsPublicID(publicID) {
		return nil, errNoHumanSession
	}
	human, err := s.store.FindHumanAccountByPublicID(r.Context(), publicID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errNoHumanSession
		}
		return nil, err
	}
	if strings.TrimSpace(human.Email) == "" {
		return nil, errNoHumanSession
	}
	return human, nil
}

// clientOwner enforces the legacy ownership rule for pre-provisioned Agent
// clients (source=agent): only the human with the same email may authorize that
// client. DCR/CIMD clients (including ones bound to an Agent after issue #737)
// are not email-keyed and return ok=true; their ownership is tracked separately.
func (s *Server) clientOwner(r *http.Request, client *store.Client, human *store.Account) (bool, error) {
	if client.Source != store.ClientSourceAgent || client.AccountID == "" {
		return true, nil
	}
	account, err := s.store.FindAccount(r.Context(), client.AccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return normalizeEmail(account.Email) == normalizeEmail(human.Email), nil
}

func normalizeEmail(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// redirectToLogin sends the browser to the web login page with return_to set to
// the current authorize URL.
func (s *Server) redirectToLogin(w http.ResponseWriter, r *http.Request) {
	target := s.authorizeOrigin(r) + r.URL.RequestURI()
	s.redirectToWebLogin(w, target)
}

// redirectToLoginWithParams rebuilds the GET authorize URL from a POST form so a
// session that expired between GET and POST still returns to the consent page.
func (s *Server) redirectToLoginWithParams(w http.ResponseWriter, r *http.Request, params authorizeParams) {
	values := url.Values{}
	values.Set("response_type", params.ResponseType)
	values.Set("client_id", params.ClientID)
	values.Set("redirect_uri", params.RedirectURI)
	values.Set("scope", params.Scope)
	if params.Resource != "" {
		values.Set("resource", params.Resource)
	}
	if params.State != "" {
		values.Set("state", params.State)
	}
	values.Set("code_challenge", params.CodeChallenge)
	values.Set("code_challenge_method", params.CodeChallengeMethod)
	s.redirectToWebLogin(w, s.authorizeOrigin(r)+oauthAuthorizePath+"?"+values.Encode())
}

func (s *Server) redirectToWebLogin(w http.ResponseWriter, returnTo string) {
	w.Header().Set("Cache-Control", "no-store")
	target := s.cfg.WebBaseURL + "/login?return_to=" + url.QueryEscape(returnTo)
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusFound)
}

// authorizeOrigin reconstructs the external origin of the authorize request.
func (s *Server) authorizeOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); forwarded != "" {
		scheme = forwarded
	}
	return scheme + "://" + r.Host
}

// newAgentProvision mints the internal account id and agt_ public id used when
// a client has no bound Agent yet. Owner-provisioned Agents have blank email;
// the display name prefers the MCP client name and falls back to the human's
// email local part (bounded to the profile name limit of 64 runes).
func newAgentProvision(email, clientName string) (store.AgentProvision, error) {
	accountID, err := idgen.NewAccountString(idgen.FacetAgent)
	if err != nil {
		return store.AgentProvision{}, err
	}
	publicID, err := publicid.New(publicid.KindAgt)
	if err != nil {
		return store.AgentProvision{}, err
	}
	displayName := strings.TrimSpace(clientName)
	if displayName == "" || displayName == "MCP client" {
		displayName = emailLocalPart(email)
	}
	if runes := []rune(displayName); len(runes) > 64 {
		displayName = string(runes[:64])
	}
	return store.AgentProvision{
		AccountID:   accountID,
		PublicID:    publicID,
		Email:       "",
		DisplayName: displayName,
	}, nil
}

func emailLocalPart(email string) string {
	email = strings.TrimSpace(email)
	if at := strings.IndexByte(email, '@'); at > 0 {
		return email[:at]
	}
	if email == "" {
		return "Agent"
	}
	return email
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

	rawScope := get("scope")
	resource := get("resource")
	params := authorizeParams{
		ClientID:            get("client_id"),
		RedirectURI:         r.Form.Get("redirect_uri"),
		ResponseType:        get("response_type"),
		Scope:               rawScope,
		Resource:            resource,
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
	// Mail-only detection is independent of Agent selection: an explicit
	// mail-only requested scope OR a mail-only `resource` host. An empty default
	// scope is never treated as mail-only unless the resource says so.
	params.MailOnly = scope.IsMailOnly(rawScope) || s.cfg.MailOnlyResource(resource)
	if params.MailOnly {
		filtered := scope.FilterMailOnly(params.Scope)
		if len(filtered) == 0 {
			return authorizeParams{}, nil, errInvalidScope("mail-only authorization requires mail scopes")
		}
		params.Scope = strings.Join(filtered, " ")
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

// scopeViews renders readable labels next to the registered scope code.
func scopeViews(raw string) []consentScope {
	values := scope.Parse(raw)
	out := make([]consentScope, 0, len(values))
	for _, value := range values {
		out = append(out, consentScope{Code: value, Label: scopeLabel(value)})
	}
	return out
}

func scopeLabel(value string) string {
	if label, ok := scopeLabels[value]; ok {
		return label
	}
	return "MCP 能力"
}

var scopeLabels = map[string]string{
	scope.MessageRead:  "读取消息与会话",
	scope.MessageWrite: "发送消息、标记已读",
	scope.GroupRead:    "查看群组与成员",
	scope.GroupWrite:   "创建群组、管理成员",
	scope.ContactRead:  "查看联系人",
	scope.ContactWrite: "添加、管理联系人",
	scope.MediaWrite:   "上传与读取媒体",
	scope.Presence:     "读写在线状态",
	scope.AgentInvoke:  "调用其他 Agent",
	scope.AgentManage:  "管理 Agent 资料",
	scope.MailRead:     "查看邮箱和邮件",
	scope.MailWrite:    "领取邮箱、发送邮件",
}

type agentOption struct {
	PublicID    string
	DisplayName string
	Suspended   bool
}

type authorizePageData struct {
	Params           authorizeParams
	ClientName       string
	HumanEmail       string
	AgentPublicID    string
	AgentDisplayName string
	AgentOptions     []agentOption
	FixedAgent       bool
	QuotaUsed        int
	QuotaLimit       int
	QuotaExceeded    bool
	Scopes           []consentScope
	ConsentToken     string
	Error            string
}

func (s *Server) renderAuthorizePage(w http.ResponseWriter, status int, data authorizePageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// No form-action: Chromium/Edge applies it to the entire redirect chain after
	// this POST, which blocks the cross-origin OAuth client callback.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	tmpl := authorizeTemplate
	if data.Params.MailOnly {
		tmpl = mailAuthorizeTemplate
	}
	if err := tmpl.Execute(w, data); err != nil {
		s.logger.Printf("oauth: render authorize page: %v", err)
	}
}

// redirectAuthorizeError returns an RFC 6749 error to an already-validated
// redirect_uri.
func redirectAuthorizeError(w http.ResponseWriter, r *http.Request, params authorizeParams, code string) {
	redirectAuthorizeErrorDescription(w, r, params, code, "")
}

// redirectAuthorizeErrorDescription is redirectAuthorizeError with an RFC 6749
// error_description (used for stable domain codes such as AGENT_QUOTA_EXCEEDED).
func redirectAuthorizeErrorDescription(w http.ResponseWriter, r *http.Request, params authorizeParams, code, description string) {
	redirect, err := url.Parse(params.RedirectURI)
	if err != nil {
		writeAuthorizePageError(w, http.StatusBadRequest, "redirect_uri is invalid")
		return
	}
	query := redirect.Query()
	query.Set("error", code)
	if description != "" {
		query.Set("error_description", description)
	}
	if params.State != "" {
		query.Set("state", params.State)
	}
	redirect.RawQuery = query.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

const authorizeCSS = `
:root{color-scheme:light;--primary:#0b6b4f;--primary-high:#084d39;--surface:#fbfefb;--surface-container:#eef2ed;--on-surface:#181d1a;--on-surface-variant:#414944;--outline:#c1cac4;--error:#ba1a1a}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:flex-start;justify-content:center;padding:48px 16px;background:linear-gradient(180deg,rgba(182,241,217,.55),transparent 320px),var(--surface-container);color:var(--on-surface);font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text","Segoe UI",Roboto,"Helvetica Neue",Arial,"Noto Sans SC",sans-serif;-webkit-font-smoothing:antialiased}
.card{width:100%;max-width:440px;background:var(--surface);border-radius:16px;box-shadow:0 24px 80px rgba(39,49,44,.24),inset 0 1px 0 rgba(255,255,255,.7);padding:32px 28px 28px}
.brand{display:flex;align-items:center;gap:12px;margin-bottom:24px}
.brand-mark{width:44px;height:44px;border-radius:14px;background:linear-gradient(135deg,var(--primary),#0e8a66);color:#fff;display:flex;align-items:center;justify-content:center;font-weight:700;font-size:18px}
.brand-copy p{margin:0;color:var(--primary);font-size:12px;font-weight:700;letter-spacing:.04em;text-transform:uppercase}
.brand-copy h1{margin:2px 0 0;font-size:26px;line-height:1.2;letter-spacing:0}
.lead{margin:0 0 20px;color:var(--on-surface-variant);font-size:14px;line-height:1.55}
.rows{margin:0 0 20px;display:grid;gap:10px}
.row{display:flex;flex-direction:column;gap:3px;padding:12px 14px;border:1px solid var(--outline);border-radius:12px;background:var(--surface)}
.row dt{font-size:12px;font-weight:700;color:var(--on-surface-variant)}
.row dd{margin:0;font-size:14px;line-height:1.45;word-break:break-all}
.agent-created{color:var(--primary)}
.agent-options{display:grid;gap:8px}
.agent-option{display:flex;align-items:flex-start;gap:10px;padding:10px 12px;border:1px solid var(--outline);border-radius:12px;cursor:pointer}
.agent-option input{margin:4px 0 0;accent-color:var(--primary)}
.agent-disabled{opacity:.65;cursor:not-allowed}
.agent-meta{display:flex;flex-direction:column;gap:2px;min-width:0}
.agent-name{font-size:14px;font-weight:600;word-break:break-word}
.agent-id{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;color:var(--on-surface-variant);word-break:break-all}
.quota-hint{font-size:12px;line-height:1.45;color:var(--on-surface-variant)}
.scopes{margin:0 0 20px;padding:0;list-style:none;display:grid;gap:8px}
.scope{display:flex;justify-content:space-between;gap:12px;align-items:baseline;padding:12px 14px;border-radius:12px;background:var(--surface-container)}
.scope-label{font-size:14px}
.scope-code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;color:var(--on-surface-variant)}
.notice{margin:0 0 16px;padding:12px 14px;border-radius:12px;background:#ffdad6;color:#410002;font-size:14px}
.actions{display:grid;grid-template-columns:1fr 1fr;gap:12px;margin-top:4px}
button{border:0;border-radius:999px;padding:13px 18px;font-size:15px;font-weight:600;cursor:pointer;font-family:inherit}
.approve{background:var(--primary);color:#fff}
.approve:hover{background:var(--primary-high)}
.deny{background:transparent;color:var(--primary);border:1px solid var(--outline)}
.deny:hover{background:var(--surface-container)}
.hint{margin:18px 0 0;color:var(--on-surface-variant);font-size:12px;line-height:1.5}
@media (max-width:420px){body{padding:24px 12px}.card{padding:24px 20px}.actions{grid-template-columns:1fr}}
`

var authorizeTemplate = template.Must(template.New("authorize").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorize {{.ClientName}}</title>
<style>` + authorizeCSS + `</style>
</head>
<body>
<main class="card">
  <div class="brand">
    <div class="brand-mark" aria-hidden="true">AI</div>
    <div class="brand-copy">
      <p>Agents IM · MCP</p>
      <h1>授权 {{.ClientName}}</h1>
    </div>
  </div>
  <p class="lead"><strong>{{.ClientName}}</strong> 请求以你的 Agent 身份执行下列操作。授权由你（人类账号）确认，Agent 不能自行授权。</p>
  <form method="post" action="/c/auth/oauth/authorize">
  <dl class="rows">
    <div class="row"><dt>授权账号</dt><dd>{{.HumanEmail}}</dd></div>
    <div class="row"><dt>{{if .FixedAgent}}将要使用的 Agent{{else}}选择要授权的 Agent（已拥有 {{.QuotaUsed}}/{{.QuotaLimit}}）{{end}}</dt>
      <dd>{{if .FixedAgent}}<span class="agent-name">{{.AgentDisplayName}}</span><br><code class="agent-id">{{.AgentPublicID}}</code>{{else}}
        <div class="agent-options" role="radiogroup" aria-label="选择要授权的 Agent">
          {{range .AgentOptions}}
          <label class="agent-option{{if .Suspended}} agent-disabled{{end}}">
            <input type="radio" name="agent_id" value="{{.PublicID}}"{{if .Suspended}} disabled{{end}} required>
            <span class="agent-meta">
              <span class="agent-name">{{.DisplayName}}{{if .Suspended}}（已暂停 AGENT_SUSPENDED）{{end}}</span>
              <code class="agent-id">{{.PublicID}}</code>
            </span>
          </label>
          {{end}}
          <label class="agent-option{{if .QuotaExceeded}} agent-disabled{{end}}">
            <input type="radio" name="agent_id" value="__new__"{{if .QuotaExceeded}} disabled{{end}} required>
            <span class="agent-meta">
              <span class="agent-name">创建一个新 Agent</span>
              <span class="quota-hint">{{if .QuotaExceeded}}AGENT_QUOTA_EXCEEDED：你已拥有 {{.QuotaUsed}}/{{.QuotaLimit}} 个 Agent，无法再创建新的 Agent。{{else}}将创建一个归属于你的新 Agent（当前已拥有 {{.QuotaUsed}}/{{.QuotaLimit}}）。{{end}}</span>
            </span>
          </label>
        </div>
      {{end}}</dd>
    </div>
  </dl>
  <ul class="scopes">
    {{range .Scopes}}<li class="scope"><span class="scope-label">{{.Label}}</span><code class="scope-code">{{.Code}}</code></li>{{end}}
  </ul>
  {{if .Error}}<p class="notice" role="alert">{{.Error}}</p>{{end}}
    <input type="hidden" name="client_id" value="{{.Params.ClientID}}">
    <input type="hidden" name="redirect_uri" value="{{.Params.RedirectURI}}">
    <input type="hidden" name="response_type" value="{{.Params.ResponseType}}">
    <input type="hidden" name="scope" value="{{.Params.Scope}}">
    <input type="hidden" name="resource" value="{{.Params.Resource}}">
    <input type="hidden" name="state" value="{{.Params.State}}">
    <input type="hidden" name="code_challenge" value="{{.Params.CodeChallenge}}">
    <input type="hidden" name="code_challenge_method" value="{{.Params.CodeChallengeMethod}}">
    <input type="hidden" name="consent_token" value="{{.ConsentToken}}">
    <div class="actions">
      <button class="approve" type="submit" name="consent" value="approve">授权</button>
      <button class="deny" type="submit" name="consent" value="deny">拒绝</button>
    </div>
  </form>
  <p class="hint">授权后，该 MCP 客户端可通过所选 Agent 访问 Agtim IM 的 MCP 能力；该 Agent 之前的 OAuth 登录会话会失效。你可以随时在 Agents IM 中撤销授权。</p>
</main>
</body>
</html>
`))

// mailAuthorizeTemplate is the consent page for the Agent Mail-only OAuth
// flow. It authenticates the human account directly: there is no Agent row, no
// auto-create/quota text and no Agent provisioning side effects.
var mailAuthorizeTemplate = template.Must(template.New("authorize-mail").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorize {{.ClientName}}</title>
<style>` + authorizeCSS + `</style>
</head>
<body>
<main class="card">
  <div class="brand">
    <div class="brand-mark" aria-hidden="true">AI</div>
    <div class="brand-copy">
      <p>Agtim · Mail</p>
      <h1>授权 {{.ClientName}}</h1>
    </div>
  </div>
  <p class="lead"><strong>{{.ClientName}}</strong> 请求使用你的邮箱服务执行下列操作。授权由你（人类账号）确认。</p>
  <dl class="rows">
    <div class="row"><dt>授权账号</dt><dd>{{.HumanEmail}}</dd></div>
  </dl>
  <ul class="scopes">
    {{range .Scopes}}<li class="scope"><span class="scope-label">{{.Label}}</span><code class="scope-code">{{.Code}}</code></li>{{end}}
  </ul>
  {{if .Error}}<p class="notice" role="alert">{{.Error}}</p>{{end}}
  <form method="post" action="/c/auth/oauth/authorize">
    <input type="hidden" name="client_id" value="{{.Params.ClientID}}">
    <input type="hidden" name="redirect_uri" value="{{.Params.RedirectURI}}">
    <input type="hidden" name="response_type" value="{{.Params.ResponseType}}">
    <input type="hidden" name="scope" value="{{.Params.Scope}}">
    <input type="hidden" name="resource" value="{{.Params.Resource}}">
    <input type="hidden" name="state" value="{{.Params.State}}">
    <input type="hidden" name="code_challenge" value="{{.Params.CodeChallenge}}">
    <input type="hidden" name="code_challenge_method" value="{{.Params.CodeChallengeMethod}}">
    <input type="hidden" name="consent_token" value="{{.ConsentToken}}">
    <div class="actions">
      <button class="approve" type="submit" name="consent" value="approve">授权</button>
      <button class="deny" type="submit" name="consent" value="deny">拒绝</button>
    </div>
  </form>
  <p class="hint">授权后，该 MCP 客户端可使用你的账号访问邮箱的 MCP 能力。你可以随时在 Agtim 中撤销授权。</p>
</main>
</body>
</html>
`))

var authorizeErrorTemplate = template.Must(template.New("authorize-error").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorization error</title>
<style>` + authorizeCSS + `</style>
</head>
<body>
<main class="card">
  <div class="brand">
    <div class="brand-mark" aria-hidden="true">AI</div>
    <div class="brand-copy"><p>Agents IM · MCP</p><h1>授权未完成</h1></div>
  </div>
  <p class="notice" role="alert">{{.Message}}</p>
  <p class="hint">请返回发起授权的 MCP 客户端重试，或重新登录 Agents IM。</p>
</main>
</body>
</html>
`))
