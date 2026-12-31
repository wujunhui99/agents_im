// Package passkey 实现 auth 域自有的 WebAuthn / Passkey 能力：服务端 challenge
// ceremony、公钥凭证持久化、签名计数校验与账号资格检查。
//
// 边界：
//   - RP ID / Origin 全部来自配置；验证由 github.com/go-webauthn/webauthn 完成，
//     不自行实现验签。
//   - 登录只按 credential_id -> account 解析，客户端传来的邮箱/账号不参与决策；
//     账号不存在、禁用或未激活时统一返回 ErrIneligible。
//   - 不保存私钥、challenge、assertion 原文、生物特征；日志不打印这些内容。
//   - JWT / 活跃会话仍由 auth logic 的 issueToken 签发，本包不新建会话体系。
package passkey

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"

	commonconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
)

const (
	// 输入上限：WebAuthn attestation/assertion 正常 < 10KB；给公共证书链留余量。
	maxCredentialJSONBytes = 64 * 1024
	maxPasskeyNameRunes    = 120
	userHandleBytes        = 32
	defaultCredentialName  = "Passkey"

	rateLimitPasskeyBeginLimit  = 30
	rateLimitPasskeyFinishLimit = 30
	rateLimitRegistrationLimit  = 20
	rateLimitWindow             = time.Minute
)

var (
	// ErrDisabled 表示 PASSKEY_ENABLED=false。
	ErrDisabled = errors.New("passkey login is disabled")
	// ErrIneligibleAccount 覆盖账号不存在/禁用/未激活/非人类账号；对外统一失败。
	ErrIneligibleAccount = errors.New("passkey account is not eligible")
	// ErrVerification 覆盖 WebAuthn 验签失败；对外统一失败，不暴露 credential 是否存在。
	ErrVerification = errors.New("passkey verification failed")
	// ErrCloneDetected 表示签名计数回退，按克隆风险拒绝登录。
	ErrCloneDetected = errors.New("passkey signature counter regression")
	// ErrCredentialNotFound 表示凭证不存在/已撤销/不属于当前账号。
	ErrCredentialNotFound = errors.New("passkey credential not found")
	// ErrLastCredential 表示删除后会失去最后一种登录方式。
	ErrLastCredential = errors.New("cannot revoke the last passkey without another login method")
	// ErrRateLimited 表示 begin/finish 超过限流窗口。
	ErrRateLimited = errors.New("passkey ceremony rate limit exceeded")
	// ErrInvalidInput 表示客户端提交的 ceremony/credential/name 不合法。
	ErrInvalidInput = errors.New("invalid passkey request")
)

// Service 是 Passkey 能力的应用服务，不依赖 go-zero logic 层。
type Service struct {
	cfg      config.PasskeyConfig
	wa       *webauthn.WebAuthn
	store    CeremonyStore
	limiter  Limiter
	creds    model.PasskeyCredentialsModel
	accounts model.AccountLoginStateModel
}

// Options 是 begin 返回给 BFF 的 WebAuthn options。
type Options struct {
	CeremonyID    string
	PublicKeyJSON string
	ExpiresIn     time.Duration
}

// LoginResult 是 Passkey 登录验证成功后的账号与凭证。
type LoginResult struct {
	AccountID  string
	Credential *model.PasskeyCredential
}

// New 用真实 Redis 与 Postgres model 构造 Passkey 服务。功能关闭时也返回可调用
// 的 Service，所有方法统一返回 ErrDisabled。
func New(cfg config.PasskeyConfig, redisCfg commonconfig.RedisConfig, creds model.PasskeyCredentialsModel, accounts model.AccountLoginStateModel) (*Service, error) {
	return NewWithDeps(cfg, NewRedisCeremonyStore(redisCfg, cfg.RPID), NewRedisLimiter(redisCfg, cfg.RPID), creds, accounts)
}

// NewWithDeps 允许测试注入 ceremony store / limiter。
func NewWithDeps(cfg config.PasskeyConfig, store CeremonyStore, limiter Limiter, creds model.PasskeyCredentialsModel, accounts model.AccountLoginStateModel) (*Service, error) {
	service := &Service{
		cfg:      cfg,
		store:    store,
		limiter:  limiter,
		creds:    creds,
		accounts: accounts,
	}
	if !cfg.Enabled {
		return service, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:                  cfg.RPID,
		RPDisplayName:         cfg.RPName,
		RPOrigins:             cfg.Origins,
		AttestationPreference: protocol.PreferNoAttestation,
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: cfg.ChallengeTTL, TimeoutUVD: cfg.ChallengeTTL},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: cfg.ChallengeTTL, TimeoutUVD: cfg.ChallengeTTL},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("init webauthn: %w", err)
	}
	service.wa = wa
	return service, nil
}

// Enabled 报告功能开关，BFF 的 /features 使用。
func (s *Service) Enabled() bool {
	return s != nil && s.cfg.Enabled
}

// BeginRegistration 为已登录账号生成注册参数。account_id 由 BFF 从 JWT 注入。
func (s *Service) BeginRegistration(ctx context.Context, accountID, userName, displayName, clientIP string) (*Options, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, ErrInvalidInput
	}
	if err := s.allow(ctx, "registration:begin:"+accountID, rateLimitRegistrationLimit); err != nil {
		return nil, err
	}
	state, err := s.requireEligibleAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	account, err := s.ensureAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	credentials, err := s.creds.ListActiveCredentials(ctx, accountID, s.cfg.RPID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(userName)
	if name == "" {
		name = state.EmailNormalized
	}
	user := &webauthnUser{
		id:          account.UserHandle,
		name:        name,
		displayName: strings.TrimSpace(displayName),
		credentials: credentials,
	}

	creation, session, err := s.wa.BeginRegistration(user,
		webauthn.WithAuthenticatorSelection(s.authenticatorSelection()),
		webauthn.WithExclusions(webauthnUserCredentials(credentials).CredentialDescriptors()),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: begin registration rejected", ErrVerification)
	}
	return s.persistCeremony(ctx, storedCeremony{
		Purpose:   ceremonyPurposeRegistration,
		AccountID: accountID,
		Session:   *session,
	}, creation)
}

// FinishRegistration 校验 attestation 并持久化 credential。
func (s *Service) FinishRegistration(ctx context.Context, accountID, ceremonyID, credentialJSON, name, clientIP string) (*model.PasskeyCredential, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, ErrInvalidInput
	}
	if err := s.allow(ctx, "registration:finish:"+accountID, rateLimitRegistrationLimit); err != nil {
		return nil, err
	}
	ceremony, err := s.takeCeremony(ctx, ceremonyID)
	if err != nil {
		return nil, err
	}
	if ceremony.Purpose != ceremonyPurposeRegistration || ceremony.AccountID != accountID {
		return nil, ErrVerification
	}
	response, err := parseCredentialCreation(credentialJSON)
	if err != nil {
		return nil, err
	}
	if _, err := s.requireEligibleAccount(ctx, accountID); err != nil {
		return nil, err
	}
	account, err := s.creds.FindPasskeyAccount(ctx, accountID, s.cfg.RPID)
	if err != nil {
		return nil, ErrVerification
	}
	if len(account.UserHandle) == 0 {
		return nil, ErrVerification
	}
	existing, err := s.creds.ListActiveCredentials(ctx, accountID, s.cfg.RPID)
	if err != nil {
		return nil, err
	}
	user := &webauthnUser{
		id:          account.UserHandle,
		name:        accountID,
		displayName: accountID,
		credentials: existing,
	}
	credential, err := s.wa.CreateCredential(user, ceremony.Session, response)
	if err != nil {
		return nil, fmt.Errorf("%w: registration verification rejected", ErrVerification)
	}
	transports := make([]string, 0, len(credential.Transport))
	for _, transport := range credential.Transport {
		transports = append(transports, string(transport))
	}
	stored := &model.PasskeyCredential{
		AccountID:      accountID,
		RPID:           s.cfg.RPID,
		CredentialID:   credential.ID,
		PublicKey:      credential.PublicKey,
		SignCount:      int64(credential.Authenticator.SignCount),
		Transports:     transports,
		AAGUID:         credential.Authenticator.AAGUID,
		BackupEligible: credential.Flags.BackupEligible,
		BackupState:    credential.Flags.BackupState,
		Name:           normalizePasskeyName(name),
	}
	inserted, err := s.creds.InsertCredential(ctx, stored)
	if err != nil {
		return nil, err
	}
	return inserted, nil
}

// BeginLogin 生成匿名 discoverable 登录参数，不需要邮箱/账号。
func (s *Service) BeginLogin(ctx context.Context, clientIP string) (*Options, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := s.allow(ctx, "login:begin:"+clientIPKey(clientIP), rateLimitPasskeyBeginLimit); err != nil {
		return nil, err
	}
	assertion, session, err := s.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(s.userVerification()))
	if err != nil {
		return nil, fmt.Errorf("%w: begin login rejected", ErrVerification)
	}
	return s.persistCeremony(ctx, storedCeremony{Purpose: ceremonyPurposeLogin, Session: *session}, assertion)
}

// FinishLogin 校验 assertion、检查账号资格与签名计数，返回账号供 logic 签发 JWT。
func (s *Service) FinishLogin(ctx context.Context, ceremonyID, credentialJSON, clientIP string) (*LoginResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := s.allow(ctx, "login:finish:"+clientIPKey(clientIP), rateLimitPasskeyFinishLimit); err != nil {
		return nil, err
	}
	ceremony, err := s.takeCeremony(ctx, ceremonyID)
	if err != nil {
		return nil, err
	}
	if ceremony.Purpose != ceremonyPurposeLogin {
		return nil, ErrVerification
	}
	response, err := parseCredentialAssertion(credentialJSON)
	if err != nil {
		return nil, err
	}

	var resolved *model.PasskeyCredential
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		stored, err := s.creds.FindActiveCredentialByCredentialID(ctx, s.cfg.RPID, rawID)
		if err != nil {
			// 未知/已撤销 credential 与其它失败统一返回，不泄露存在性。
			return nil, ErrCredentialNotFound
		}
		account, err := s.creds.FindPasskeyAccount(ctx, stored.AccountID, s.cfg.RPID)
		if err != nil || len(account.UserHandle) == 0 {
			return nil, ErrIneligibleAccount
		}
		// userHandle 必须与登记时一致；账号由 credential 反查，客户端邮箱不参与。
		if !bytes.Equal(account.UserHandle, userHandle) {
			return nil, ErrVerification
		}
		if _, err := s.requireEligibleAccount(ctx, stored.AccountID); err != nil {
			return nil, ErrIneligibleAccount
		}
		resolved = stored
		return &webauthnUser{
			id:          account.UserHandle,
			name:        stored.AccountID,
			displayName: stored.AccountID,
			credentials: []*model.PasskeyCredential{stored},
		}, nil
	}

	validatedUser, validatedCredential, err := s.wa.ValidatePasskeyLogin(handler, ceremony.Session, response)
	if err != nil {
		return nil, fmt.Errorf("%w: assertion verification rejected", ErrVerification)
	}
	if resolved == nil || validatedUser == nil || validatedCredential == nil {
		return nil, ErrVerification
	}
	if validatedCredential.Authenticator.CloneWarning || isCounterRegression(resolved.SignCount, validatedCredential.Authenticator.SignCount) {
		return nil, ErrCloneDetected
	}
	updated, err := s.creds.UpdateCredentialUsage(ctx, resolved.AccountID, s.cfg.RPID, resolved.ID,
		int64(validatedCredential.Authenticator.SignCount), time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if !updated {
		// 验证与撤销并发：宁可失败也不签发 token。
		return nil, ErrCredentialNotFound
	}
	resolved.SignCount = int64(validatedCredential.Authenticator.SignCount)
	return &LoginResult{AccountID: resolved.AccountID, Credential: resolved}, nil
}

// List 返回当前账号的凭证与 fallback 登录方式可用性。
func (s *Service) List(ctx context.Context, accountID string) ([]*model.PasskeyCredential, bool, error) {
	if err := s.ready(); err != nil {
		return nil, false, err
	}
	state, err := s.requireEligibleAccount(ctx, strings.TrimSpace(accountID))
	if err != nil {
		return nil, false, err
	}
	credentials, err := s.creds.ListActiveCredentials(ctx, accountID, s.cfg.RPID)
	if err != nil {
		return nil, false, err
	}
	return credentials, fallbackLoginAvailable(state), nil
}

// Rename 修改自己的 credential 名称。
func (s *Service) Rename(ctx context.Context, accountID, credentialID, name string) (*model.PasskeyCredential, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	accountID = strings.TrimSpace(accountID)
	if _, err := s.requireEligibleAccount(ctx, accountID); err != nil {
		return nil, err
	}
	normalized := normalizePasskeyName(name)
	if strings.TrimSpace(normalized) == "" {
		return nil, ErrInvalidInput
	}
	if _, err := uuid.Parse(strings.TrimSpace(credentialID)); err != nil {
		return nil, ErrCredentialNotFound
	}
	ok, err := s.creds.RenameCredential(ctx, accountID, s.cfg.RPID, strings.TrimSpace(credentialID), normalized)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrCredentialNotFound
	}
	return s.creds.FindActiveCredentialByID(ctx, accountID, s.cfg.RPID, strings.TrimSpace(credentialID))
}

// Revoke 撤销自己的 credential。删除最后一个时必须保留已验证邮箱（邮箱验证码
// 登录）；否则返回 ErrLastCredential，避免账号失去唯一登录方式。
func (s *Service) Revoke(ctx context.Context, accountID, credentialID string) (int64, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	accountID = strings.TrimSpace(accountID)
	credentialID = strings.TrimSpace(credentialID)
	state, err := s.requireEligibleAccount(ctx, accountID)
	if err != nil {
		return 0, err
	}
	if _, err := uuid.Parse(credentialID); err != nil {
		return 0, ErrCredentialNotFound
	}
	remaining, blocked, err := s.creds.RevokeCredentialGuarded(ctx, accountID, s.cfg.RPID,
		credentialID, fallbackLoginAvailable(state), time.Now().UTC())
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return 0, ErrCredentialNotFound
		}
		return 0, err
	}
	if blocked {
		return 0, ErrLastCredential
	}
	return remaining, nil
}

func (s *Service) ready() error {
	if s == nil || !s.cfg.Enabled || s.wa == nil {
		return ErrDisabled
	}
	return nil
}

func (s *Service) requireEligibleAccount(ctx context.Context, accountID string) (*model.AccountLoginState, error) {
	if accountID == "" {
		return nil, ErrIneligibleAccount
	}
	state, err := s.accounts.FindAccountLoginState(ctx, accountID)
	if err != nil {
		return nil, ErrIneligibleAccount
	}
	if !accountEligible(state) {
		return nil, ErrIneligibleAccount
	}
	return state, nil
}

func accountEligible(state *model.AccountLoginState) bool {
	if state == nil {
		return false
	}
	if state.AccountType == model.AccountTypeDBAgent {
		return false
	}
	// 没有 profile 或没有邮箱的账号视为停用/未激活；对外统一失败。
	if !state.HasProfile || strings.TrimSpace(state.EmailNormalized) == "" {
		return false
	}
	return true
}

func fallbackLoginAvailable(state *model.AccountLoginState) bool {
	if state == nil {
		return false
	}
	// 人类密码登录已移除；只有已验证邮箱（邮箱验证码登录）算其它登录方式。
	// 历史 auth_credentials 密码行处于休眠状态，不再计入 fallback。
	return state.EmailVerifiedAt.Valid && strings.TrimSpace(state.EmailNormalized) != ""
}

func (s *Service) ensureAccount(ctx context.Context, accountID string) (*model.PasskeyAccount, error) {
	account, err := s.creds.FindPasskeyAccount(ctx, accountID, s.cfg.RPID)
	if err == nil {
		return account, nil
	}
	if !errors.Is(err, model.ErrNotFound) {
		return nil, err
	}
	handle := make([]byte, userHandleBytes)
	if _, err := rand.Read(handle); err != nil {
		return nil, fmt.Errorf("generate passkey user handle: %w", err)
	}
	return s.creds.EnsurePasskeyAccount(ctx, accountID, s.cfg.RPID, handle)
}

func (s *Service) persistCeremony(ctx context.Context, ceremony storedCeremony, publicKeyOptions any) (*Options, error) {
	ceremonyID, err := newCeremonyID()
	if err != nil {
		return nil, err
	}
	ttl := s.cfg.ChallengeTTL
	if ttl <= 0 {
		ttl = config.DefaultPasskeyChallengeTTL
	}
	if err := s.store.Put(ctx, ceremonyID, ceremony, ttl); err != nil {
		return nil, err
	}
	// CredentialCreation / CredentialAssertion 自带 "publicKey" 外层，直接序列化。
	payload, err := json.Marshal(publicKeyOptions)
	if err != nil {
		return nil, err
	}
	return &Options{
		CeremonyID:    ceremonyID,
		PublicKeyJSON: string(payload),
		ExpiresIn:     ttl,
	}, nil
}

func (s *Service) takeCeremony(ctx context.Context, ceremonyID string) (*storedCeremony, error) {
	ceremonyID = strings.TrimSpace(ceremonyID)
	if ceremonyID == "" || len(ceremonyID) > 128 {
		return nil, ErrInvalidInput
	}
	return s.store.Take(ctx, ceremonyID)
}

func (s *Service) allow(ctx context.Context, key string, limit int64) error {
	if s.limiter == nil {
		return nil
	}
	ok, err := s.limiter.Allow(ctx, key, limit, rateLimitWindow)
	if err != nil {
		return fmt.Errorf("passkey rate limiter: %w", err)
	}
	if !ok {
		return ErrRateLimited
	}
	return nil
}

func (s *Service) userVerification() protocol.UserVerificationRequirement {
	switch s.cfg.RequireUserVerification {
	case config.PasskeyVerificationRequired:
		return protocol.VerificationRequired
	case config.PasskeyVerificationDiscouraged:
		return protocol.VerificationDiscouraged
	default:
		return protocol.VerificationPreferred
	}
}

func (s *Service) residentKey() protocol.ResidentKeyRequirement {
	switch s.cfg.ResidentKey {
	case config.PasskeyResidentKeyRequired:
		return protocol.ResidentKeyRequirementRequired
	case config.PasskeyResidentKeyDiscouraged:
		return protocol.ResidentKeyRequirementDiscouraged
	default:
		return protocol.ResidentKeyRequirementPreferred
	}
}

func (s *Service) authenticatorSelection() protocol.AuthenticatorSelection {
	selection := protocol.AuthenticatorSelection{
		// 不限定 platform：保留安全密钥、跨设备与第三方密码管理器。
		ResidentKey:      s.residentKey(),
		UserVerification: s.userVerification(),
	}
	if selection.ResidentKey == protocol.ResidentKeyRequirementRequired {
		selection.RequireResidentKey = protocol.ResidentKeyRequired()
	} else {
		selection.RequireResidentKey = protocol.ResidentKeyNotRequired()
	}
	return selection
}

func parseCredentialCreation(raw string) (*protocol.ParsedCredentialCreationData, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxCredentialJSONBytes {
		return nil, ErrInvalidInput
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: malformed attestation", ErrInvalidInput)
	}
	return parsed, nil
}

func parseCredentialAssertion(raw string) (*protocol.ParsedCredentialAssertionData, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxCredentialJSONBytes {
		return nil, ErrInvalidInput
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: malformed assertion", ErrInvalidInput)
	}
	return parsed, nil
}

// isCounterRegression 按 WebAuthn 语义处理：0/0 合法（平台认证器常见），否则新计数
// 必须严格大于旧计数；等于也算回退（可能是克隆或并发重放）。
func isCounterRegression(stored int64, next uint32) bool {
	if stored == 0 && next == 0 {
		return false
	}
	return int64(next) <= stored
}

func normalizePasskeyName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return defaultCredentialName
	}
	if utf8.RuneCountInString(trimmed) > maxPasskeyNameRunes {
		runes := []rune(trimmed)
		trimmed = string(runes[:maxPasskeyNameRunes])
	}
	return trimmed
}

func clientIPKey(clientIP string) string {
	ip := strings.TrimSpace(clientIP)
	if ip == "" {
		return "unknown"
	}
	if len(ip) > 64 {
		return ip[:64]
	}
	return ip
}

func newCeremonyID() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate passkey ceremony id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
