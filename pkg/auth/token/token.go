package token

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
)

type Claims struct {
	// UserID is the internal account id (JWT sub). It stays internal so session
	// and conversation semantics do not change; it is never rendered by an API.
	UserID string
	// PublicUserID is the external hum_... id carried by the `uid` claim. Tokens
	// issued before issue #704 have no uid; callers fall back to UserID.
	PublicUserID string
	// Email 是账号唯一标识。旧 token 可能没有该 claim（只有已废弃的 identifier），
	// 鉴权不依赖它，缺失时为空串。
	Email string
	// AccountType is the logical account kind carried by the `typ` claim:
	// "human" or "agent". Tokens issued before issue #704 have no typ and are
	// treated as human.
	AccountType string
	// AuthProvider records how the human token was obtained: "google" for the
	// Google OIDC flow, empty for email/password (legacy tokens also read empty,
	// which callers treat as password).
	AuthProvider string
	JTI          string
	Device       string
	LoginIP      string
	IssuedAt     time.Time
	ExpiresAt    time.Time

	// OAuth 2.1 access-token claims (issue #704 P1). For agent MCP tokens the
	// subject is the agt_ public id and these fields bind the token to one
	// client, one resource audience and one scope set.
	ClientID string
	Audience string
	Scope    string
	Issuer   string

	// ActSubject is the human on whose behalf an agent token was issued
	// (RFC 8693 `act.sub`, a hum_ public id). It is audit/attribution only and
	// never widens or narrows the token's permissions. Empty when the token has
	// no acting human (legacy agent tokens / client_credentials).
	ActSubject string
}

// AccountTypeServiceAgent is the `typ` claim carried by an internal Agent
// service token. It is deliberately distinct from "agent" (which is a
// user-facing Agent login token): a service token is only accepted by internal
// service-to-service surfaces, is minted from the shared JWT secret, has no
// session (jti) revocation and never belongs to a publicly logged-in account.
const AccountTypeServiceAgent = "service_agent"

// Kind returns the logical account kind, defaulting legacy tokens (no typ) to
// human. A service_agent token is an Agent for every ownership/ACL decision.
func (c Claims) Kind() string {
	switch strings.TrimSpace(c.AccountType) {
	case "":
		return string(sharemodel.AccountKindHuman)
	case AccountTypeServiceAgent:
		return string(sharemodel.AccountKindAgent)
	default:
		return c.AccountType
	}
}

// IsServiceAgent reports whether the token is an internal Agent service token.
func (c Claims) IsServiceAgent() bool {
	return strings.TrimSpace(c.AccountType) == AccountTypeServiceAgent
}

type Manager interface {
	Issue(userID string, email string, device string, loginIP string) (string, Claims, error)
	IssueWithPublicID(userID, publicUserID, email, device, loginIP string) (string, Claims, error)
	// IssueForAccount mints a token for a typed account (human/agent); the type
	// is carried in the `typ` claim.
	IssueForAccount(userID, publicUserID, email, accountType, device, loginIP string) (string, Claims, error)
	// IssueForAccountWithProvider is IssueForAccount plus the optional
	// `auth_provider` claim ("google" for OIDC logins); empty means password.
	IssueForAccountWithProvider(userID, publicUserID, email, accountType, authProvider, device, loginIP string) (string, Claims, error)
	Parse(raw string) (Claims, error)
	Validate(raw string) (Claims, error)
}

// OAuthAccessTokenParams describes one OAuth 2.1 access token. Subject is the
// external agt_... public id (never the internal account_id), which keeps the
// MCP gateway free of internal identifiers.
type OAuthAccessTokenParams struct {
	Subject  string
	ClientID string
	Audience string
	Scope    string
	Issuer   string
	Email    string
	// ActSubject is the hum_ public id of the authorizing human. Optional; when
	// empty the token carries no `act` claim (legacy behaviour).
	ActSubject string
	TTL        time.Duration
	Device     string
	LoginIP    string
}

type HMACTokenManager struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

func NewHMACTokenManager(secret string, ttl time.Duration) *HMACTokenManager {
	if strings.TrimSpace(secret) == "" {
		secret = "dev-auth-secret-change-me"
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}

	return &HMACTokenManager{
		secret: []byte(secret),
		ttl:    ttl,
		now:    time.Now,
	}
}

func (m *HMACTokenManager) Issue(userID string, email string, device string, loginIP string) (string, Claims, error) {
	// Pre-#704 callers did not have a public id; issue without uid so consumers
	// exercise the explicit "no uid" fallback. Issue always means a human token.
	return m.issue(userID, "", email, string(sharemodel.AccountKindHuman), "", device, loginIP)
}

// IssueWithPublicID signs a token whose sub is the internal account id and
// whose `uid` claim is the external hum_... id. Session keys and conversation
// ids keep using sub; API surfaces read uid.
func (m *HMACTokenManager) IssueWithPublicID(userID, publicUserID, email, device, loginIP string) (string, Claims, error) {
	if strings.TrimSpace(publicUserID) == "" {
		// A row created before migration 031 may still lack a public id; fall back
		// to the internal id so the token always names an account.
		publicUserID = userID
	}
	return m.issue(userID, publicUserID, email, string(sharemodel.AccountKindHuman), "", device, loginIP)
}

// IssueForAccount signs a token whose `typ` claim is the logical account kind.
// Only human/agent are issuable; an empty or unknown kind is rejected.
func (m *HMACTokenManager) IssueForAccount(userID, publicUserID, email, accountType, device, loginIP string) (string, Claims, error) {
	return m.IssueForAccountWithProvider(userID, publicUserID, email, accountType, "", device, loginIP)
}

// IssueForAccountWithProvider also stamps the optional auth_provider claim. It is
// left empty for email/password logins so legacy tokens (no claim) and new
// password tokens parse identically.
func (m *HMACTokenManager) IssueForAccountWithProvider(userID, publicUserID, email, accountType, authProvider, device, loginIP string) (string, Claims, error) {
	kind := sharemodel.AccountKind(strings.TrimSpace(accountType))
	if kind != sharemodel.AccountKindHuman && kind != sharemodel.AccountKindAgent {
		return "", Claims{}, apperror.InvalidArgument("account_type must be human or agent")
	}
	if strings.TrimSpace(publicUserID) == "" {
		publicUserID = userID
	}
	return m.issue(userID, publicUserID, email, string(kind), authProvider, device, loginIP)
}

// IssueOAuthAccessToken signs an OAuth 2.1 access token for an Agent. It uses
// the same HS256 infrastructure as human/agent login tokens, but the subject is
// the agt_ public id and the token carries client_id / aud / scope so the MCP
// gateway can enforce audience and per-tool scope without a database lookup.
func (m *HMACTokenManager) IssueOAuthAccessToken(params OAuthAccessTokenParams) (string, Claims, error) {
	subject := strings.TrimSpace(params.Subject)
	clientID := strings.TrimSpace(params.ClientID)
	audience := strings.TrimSpace(params.Audience)
	if subject == "" {
		return "", Claims{}, apperror.InvalidArgument("subject is required")
	}
	if clientID == "" {
		return "", Claims{}, apperror.InvalidArgument("client_id is required")
	}
	if audience == "" {
		return "", Claims{}, apperror.InvalidArgument("audience is required")
	}
	ttl := params.TTL
	if ttl <= 0 {
		ttl = m.ttl
	}
	issuedAt := m.now().UTC()
	claims := Claims{
		UserID:       subject,
		PublicUserID: subject,
		Email:        strings.TrimSpace(params.Email),
		AccountType:  string(sharemodel.AccountKindAgent),
		JTI:          uuid.NewString(),
		Device:       strings.TrimSpace(params.Device),
		LoginIP:      strings.TrimSpace(params.LoginIP),
		IssuedAt:     issuedAt,
		ExpiresAt:    issuedAt.Add(ttl),
		ClientID:     clientID,
		Audience:     audience,
		Scope:        strings.TrimSpace(params.Scope),
		Issuer:       strings.TrimSpace(params.Issuer),
		ActSubject:   strings.TrimSpace(params.ActSubject),
	}

	headerSegment, err := encodeJSON(tokenHeader{Algorithm: "HS256", Type: "JWT"})
	if err != nil {
		return "", Claims{}, err
	}
	var act *actorClaim
	if claims.ActSubject != "" {
		act = &actorClaim{Subject: claims.ActSubject}
	}
	payloadSegment, err := encodeJSON(tokenPayload{

		Subject:      claims.UserID,
		UserID:       claims.UserID,
		UID:          claims.PublicUserID,
		Email:        claims.Email,
		AccountType:  claims.AccountType,
		Typ:          claims.AccountType,
		AuthProvider: claims.AuthProvider,
		JTI:          claims.JTI,
		SessionID:    claims.JTI,
		Device:       claims.Device,
		LoginIP:      claims.LoginIP,
		IssuedAt:     claims.IssuedAt.Unix(),
		ExpiresAt:    claims.ExpiresAt.Unix(),
		ClientID:     claims.ClientID,
		Audience:     claims.Audience,
		Scope:        claims.Scope,
		Issuer:       claims.Issuer,
		Act:          act,
	})
	if err != nil {
		return "", Claims{}, err
	}

	signingInput := headerSegment + "." + payloadSegment
	signature := sign(signingInput, m.secret)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), claims, nil
}

func (m *HMACTokenManager) issue(userID, publicUserID, email, accountType, authProvider, device, loginIP string) (string, Claims, error) {
	userID = strings.TrimSpace(userID)
	publicUserID = strings.TrimSpace(publicUserID)
	email = strings.TrimSpace(email)
	if userID == "" {
		return "", Claims{}, apperror.InvalidArgument("user_id is required")
	}

	issuedAt := m.now().UTC()
	claims := Claims{
		UserID:       userID,
		PublicUserID: publicUserID,
		Email:        email,
		AccountType:  accountType,
		AuthProvider: strings.TrimSpace(authProvider),
		JTI:          uuid.NewString(),
		Device:       strings.TrimSpace(device),
		LoginIP:      strings.TrimSpace(loginIP),
		IssuedAt:     issuedAt,
		ExpiresAt:    issuedAt.Add(m.ttl),
	}

	return m.signClaims(claims)
}

// IssueServiceAgent mints an internal Agent service token: sub/uid are the
// Agent's internal account id and agt_ public id, `typ` is service_agent, and
// the token carries an internal audience/scope. It is never issued by a public
// login endpoint; only operator tooling (cmd/agent-seed) and the internal
// runtime mint it from the shared JWT secret.
func (m *HMACTokenManager) IssueServiceAgent(subject, publicID, email string, ttl time.Duration) (string, Claims, error) {
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return "", Claims{}, apperror.InvalidArgument("subject is required")
	}
	if strings.TrimSpace(publicID) == "" {
		publicID = subject
	}
	if ttl <= 0 {
		ttl = m.ttl
	}
	issuedAt := m.now().UTC()
	claims := Claims{
		UserID:       subject,
		PublicUserID: publicID,
		Email:        strings.TrimSpace(email),
		AccountType:  AccountTypeServiceAgent,
		JTI:          uuid.NewString(),
		IssuedAt:     issuedAt,
		ExpiresAt:    issuedAt.Add(ttl),
		Audience:     "agents-im-internal",
		Scope:        "agent.runtime",
		Issuer:       "agents-im",
	}
	return m.signClaims(claims)
}

// signClaims encodes and signs one claims set using the manager's HS256 secret.
func (m *HMACTokenManager) signClaims(claims Claims) (string, Claims, error) {
	headerSegment, err := encodeJSON(tokenHeader{Algorithm: "HS256", Type: "JWT"})
	if err != nil {
		return "", Claims{}, err
	}
	var act *actorClaim
	if claims.ActSubject != "" {
		act = &actorClaim{Subject: claims.ActSubject}
	}
	payloadSegment, err := encodeJSON(tokenPayload{
		Subject:      claims.UserID,
		UserID:       claims.UserID,
		UID:          claims.PublicUserID,
		Email:        claims.Email,
		AccountType:  claims.AccountType,
		Typ:          claims.AccountType,
		AuthProvider: claims.AuthProvider,
		JTI:          claims.JTI,
		SessionID:    claims.JTI,
		Device:       claims.Device,
		LoginIP:      claims.LoginIP,
		IssuedAt:     claims.IssuedAt.Unix(),
		ExpiresAt:    claims.ExpiresAt.Unix(),
		ClientID:     claims.ClientID,
		Audience:     claims.Audience,
		Scope:        claims.Scope,
		Issuer:       claims.Issuer,
		Act:          act,
	})
	if err != nil {
		return "", Claims{}, err
	}

	signingInput := headerSegment + "." + payloadSegment
	signature := sign(signingInput, m.secret)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), claims, nil
}

func (m *HMACTokenManager) Parse(raw string) (Claims, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Claims{}, apperror.Unauthenticated("token is required")
	}

	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return Claims{}, apperror.Unauthenticated("token format is invalid")
	}

	var header tokenHeader
	if err := decodeJSON(parts[0], &header); err != nil {
		return Claims{}, apperror.Unauthenticated("token header is invalid")
	}
	if header.Algorithm != "HS256" || header.Type != "JWT" {
		return Claims{}, apperror.Unauthenticated("token header is invalid")
	}

	signingInput := parts[0] + "." + parts[1]
	expected := sign(signingInput, m.secret)
	actual, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, apperror.Unauthenticated("token signature is invalid")
	}
	if !hmac.Equal(actual, expected) {
		return Claims{}, apperror.Unauthenticated("token signature is invalid")
	}

	var payload tokenPayload
	if err := decodeJSON(parts[1], &payload); err != nil {
		return Claims{}, apperror.Unauthenticated("token payload is invalid")
	}
	// 只强制 sub + exp：旧 token（只带已废弃的 identifier claim）在过期前继续可用。
	if strings.TrimSpace(payload.Subject) == "" || payload.ExpiresAt <= 0 {
		return Claims{}, apperror.Unauthenticated("token payload is invalid")
	}

	accountType := strings.TrimSpace(payload.Typ)
	if accountType == "" {
		// Legacy tokens (pre-#704) have no typ and are human tokens.
		accountType = string(sharemodel.AccountKindHuman)
	}
	actSubject := ""
	if payload.Act != nil {
		actSubject = strings.TrimSpace(payload.Act.Subject)
	}
	return Claims{
		UserID:       payload.Subject,
		PublicUserID: payload.UID,
		Email:        payload.Email,
		AccountType:  accountType,
		AuthProvider: payload.AuthProvider,
		JTI:          payload.JTI,
		Device:       payload.Device,
		LoginIP:      payload.LoginIP,
		IssuedAt:     time.Unix(payload.IssuedAt, 0).UTC(),
		ExpiresAt:    time.Unix(payload.ExpiresAt, 0).UTC(),
		ClientID:     payload.ClientID,
		Audience:     payload.Audience,
		Scope:        payload.Scope,
		Issuer:       payload.Issuer,
		ActSubject:   actSubject,
	}, nil
}

func (m *HMACTokenManager) Validate(raw string) (Claims, error) {
	claims, err := m.Parse(raw)
	if err != nil {
		return Claims{}, err
	}

	if !m.now().UTC().Before(claims.ExpiresAt) {
		return Claims{}, apperror.Unauthenticated("token expired")
	}

	return claims, nil
}

type tokenHeader struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
}

type tokenPayload struct {
	// sub and jti are the standard JWT claims. go-zero's jwt middleware strips the
	// registered claims (sub/jti/iat/exp/...) from the request context, so each
	// value the DeviceAuth middleware / handlers need is mirrored under a
	// non-registered key (user_id / session_id / device_type) that go-zero copies.
	Subject string `json:"sub"`
	UserID  string `json:"user_id"`
	// UID is the external hum_... public id. Optional for tokens issued before
	// issue #704; consumers fall back to user_id/sub when it is absent.
	UID string `json:"uid,omitempty"`
	// Email 是账号唯一标识；旧 token 的 identifier claim 不再写入也不再读取。
	Email string `json:"email,omitempty"`
	// Typ / AccountType 是逻辑账号类型（human/agent）。Typ 是契约要求的 `typ`
	// claim，AccountType 是同一值的可读镜像，供网关 context 使用。
	// 旧 token 没有这两个 claim，解析时按 human 处理。
	Typ          string `json:"typ,omitempty"`
	AccountType  string `json:"account_type,omitempty"`
	AuthProvider string `json:"auth_provider,omitempty"`
	JTI          string `json:"jti"`
	SessionID    string `json:"session_id"`
	Device       string `json:"device_type,omitempty"`
	LoginIP      string `json:"login_ip,omitempty"`
	IssuedAt     int64  `json:"iat"`
	ExpiresAt    int64  `json:"exp"`
	// OAuth 2.1 access-token claims (agents only); omitted on login tokens.
	ClientID string `json:"client_id,omitempty"`
	Audience string `json:"aud,omitempty"`
	Scope    string `json:"scope,omitempty"`
	Issuer   string `json:"iss,omitempty"`
	// Act is the RFC 8693 actor claim: the human on whose behalf an agent token
	// acts. Absent on legacy/self-authorized agent tokens.
	Act *actorClaim `json:"act,omitempty"`
}

// actorClaim is the RFC 8693 `act` claim; only `sub` is used today.
type actorClaim struct {
	Subject string `json:"sub"`
}

func encodeJSON(value interface{}) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", apperror.Internal("token serialization failed")
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeJSON(segment string, dst interface{}) error {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func sign(signingInput string, secret []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(signingInput))
	return mac.Sum(nil)
}
