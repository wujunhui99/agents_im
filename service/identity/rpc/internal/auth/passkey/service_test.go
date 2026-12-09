package passkey

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/fxamacker/cbor/v2"

	commonconfig "github.com/wujunhui99/agents_im/pkg/config"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
)

const (
	testRPID   = "agtim.xyz"
	testOrigin = "https://agtim.xyz"
)

// ---- fake persistence ----

type memoryPasskeyModel struct {
	accounts map[string]*model.PasskeyAccount
	creds    map[string]*model.PasskeyCredential
	nextID   int
}

func newMemoryPasskeyModel() *memoryPasskeyModel {
	return &memoryPasskeyModel{
		accounts: map[string]*model.PasskeyAccount{},
		creds:    map[string]*model.PasskeyCredential{},
	}
}

func accountKey(accountID, rpID string) string { return accountID + "\x00" + rpID }

func (m *memoryPasskeyModel) EnsurePasskeyAccount(_ context.Context, accountID, rpID string, userHandle []byte) (*model.PasskeyAccount, error) {
	key := accountKey(accountID, rpID)
	if existing, ok := m.accounts[key]; ok {
		return existing, nil
	}
	account := &model.PasskeyAccount{AccountID: accountID, RPID: rpID, UserHandle: userHandle, CreatedAt: time.Now().UTC()}
	m.accounts[key] = account
	return account, nil
}

func (m *memoryPasskeyModel) FindPasskeyAccount(_ context.Context, accountID, rpID string) (*model.PasskeyAccount, error) {
	account, ok := m.accounts[accountKey(accountID, rpID)]
	if !ok {
		return nil, model.ErrNotFound
	}
	return account, nil
}

func (m *memoryPasskeyModel) ListActiveCredentials(_ context.Context, accountID, rpID string) ([]*model.PasskeyCredential, error) {
	var out []*model.PasskeyCredential
	for _, credential := range m.creds {
		if credential.AccountID == accountID && credential.RPID == rpID && !credential.RevokedAt.Valid {
			out = append(out, credential)
		}
	}
	return out, nil
}

func (m *memoryPasskeyModel) FindActiveCredentialByCredentialID(_ context.Context, rpID string, credentialID []byte) (*model.PasskeyCredential, error) {
	for _, credential := range m.creds {
		if credential.RPID == rpID && !credential.RevokedAt.Valid && bytes.Equal(credential.CredentialID, credentialID) {
			return credential, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *memoryPasskeyModel) FindActiveCredentialByID(_ context.Context, accountID, rpID, id string) (*model.PasskeyCredential, error) {
	credential, ok := m.creds[id]
	if !ok || credential.AccountID != accountID || credential.RPID != rpID || credential.RevokedAt.Valid {
		return nil, model.ErrNotFound
	}
	return credential, nil
}

func (m *memoryPasskeyModel) InsertCredential(_ context.Context, credential *model.PasskeyCredential) (*model.PasskeyCredential, error) {
	for _, existing := range m.creds {
		if bytes.Equal(existing.CredentialID, credential.CredentialID) {
			return nil, fmt.Errorf("duplicate credential")
		}
	}
	m.nextID++
	stored := *credential
	stored.ID = fmt.Sprintf("00000000-0000-0000-0000-%012d", m.nextID)
	stored.CreatedAt = time.Now().UTC()
	m.creds[stored.ID] = &stored
	return &stored, nil
}

func (m *memoryPasskeyModel) UpdateCredentialUsage(_ context.Context, accountID, rpID, id string, signCount int64, usedAt time.Time) (bool, error) {
	credential, ok := m.creds[id]
	if !ok || credential.AccountID != accountID || credential.RPID != rpID || credential.RevokedAt.Valid {
		return false, nil
	}
	credential.SignCount = signCount
	credential.LastUsedAt = sqlNullTime(usedAt)
	return true, nil
}

func (m *memoryPasskeyModel) RenameCredential(_ context.Context, accountID, rpID, id, name string) (bool, error) {
	credential, ok := m.creds[id]
	if !ok || credential.AccountID != accountID || credential.RPID != rpID || credential.RevokedAt.Valid {
		return false, nil
	}
	credential.Name = name
	return true, nil
}

func (m *memoryPasskeyModel) RevokeCredentialGuarded(_ context.Context, accountID, rpID, id string, fallbackAvailable bool, revokedAt time.Time) (int64, bool, error) {
	credential, ok := m.creds[id]
	if !ok || credential.AccountID != accountID || credential.RPID != rpID || credential.RevokedAt.Valid {
		return 0, false, model.ErrNotFound
	}
	var active int64
	for _, candidate := range m.creds {
		if candidate.AccountID == accountID && candidate.RPID == rpID && !candidate.RevokedAt.Valid {
			active++
		}
	}
	if active <= 1 && !fallbackAvailable {
		return active, true, nil
	}
	credential.RevokedAt = sqlNullTime(revokedAt)
	remaining := active - 1
	if remaining < 0 {
		remaining = 0
	}
	return remaining, false, nil
}

func (m *memoryPasskeyModel) CountActiveCredentials(_ context.Context, accountID, rpID string) (int64, error) {
	var count int64
	for _, credential := range m.creds {
		if credential.AccountID == accountID && credential.RPID == rpID && !credential.RevokedAt.Valid {
			count++
		}
	}
	return count, nil
}

type fakeAccountGuard struct {
	states map[string]*model.AccountLoginState
}

func (f *fakeAccountGuard) FindAccountTypeByID(_ context.Context, accountID string) (int64, error) {
	state, ok := f.states[accountID]
	if !ok {
		return 0, model.ErrNotFound
	}
	return state.AccountType, nil
}

func (f *fakeAccountGuard) FindAccountLoginState(_ context.Context, accountID string) (*model.AccountLoginState, error) {
	state, ok := f.states[accountID]
	if !ok {
		return nil, model.ErrNotFound
	}
	return state, nil
}

// ---- test fixture ----

type passkeyFixture struct {
	service  *Service
	model    *memoryPasskeyModel
	accounts *fakeAccountGuard
	redis    *miniredis.Miniredis
}

func newPasskeyFixture(t *testing.T) *passkeyFixture {
	t.Helper()
	cfg := testPasskeyConfig()
	redisServer := miniredis.RunT(t)
	creds := newMemoryPasskeyModel()
	accounts := &fakeAccountGuard{states: map[string]*model.AccountLoginState{}}
	redisCfg := commonconfig.RedisConfig{Addr: redisServer.Addr()}
	service, err := NewWithDeps(cfg,
		NewRedisCeremonyStore(redisCfg, cfg.RPID),
		NewRedisLimiter(redisCfg, cfg.RPID),
		creds, accounts)
	if err != nil {
		t.Fatalf("new passkey service: %v", err)
	}
	return &passkeyFixture{service: service, model: creds, accounts: accounts, redis: redisServer}
}

func testPasskeyConfig() config.PasskeyConfig {
	return config.PasskeyConfig{
		Enabled:                 true,
		RPID:                    testRPID,
		RPName:                  "Agents IM",
		Origins:                 []string{testOrigin},
		ChallengeTTL:            time.Minute,
		RequireUserVerification: config.PasskeyVerificationPreferred,
		ResidentKey:             config.PasskeyResidentKeyPreferred,
	}
}

func (f *passkeyFixture) addAccount(accountID string, withPassword bool, verified bool) {
	f.accounts.states[accountID] = &model.AccountLoginState{
		AccountID:       accountID,
		AccountType:     sharemodel.AccountTypeDBUser,
		EmailNormalized: accountID + "@example.test",
		HasPassword:     withPassword,
		HasProfile:      true,
	}
	if verified {
		f.accounts.states[accountID].EmailVerifiedAt = sqlNullTime(time.Now().UTC())
	}
}

func sqlNullTime(t time.Time) sql.NullTime {
	return sql.NullTime{Time: t, Valid: true}
}

// ---- virtual authenticator ----

// virtualAuthenticator 是测试用软件认证器：P-256 + ES256，生成合法的
// attestation/assertion JSON。只用于自动化测试，不代表真实设备验收。
type virtualAuthenticator struct {
	t          *testing.T
	key        *ecdsa.PrivateKey
	credID     []byte
	userHandle []byte
}

func newVirtualAuthenticator(t *testing.T) *virtualAuthenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate authenticator key: %v", err)
	}
	credentialID := make([]byte, 32)
	if _, err := rand.Read(credentialID); err != nil {
		t.Fatalf("credential id: %v", err)
	}
	return &virtualAuthenticator{t: t, key: key, credID: credentialID}
}

type creationOptions struct {
	PublicKey struct {
		Challenge string `json:"challenge"`
		User      struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"publicKey"`
}

type assertionOptions struct {
	PublicKey struct {
		Challenge        string `json:"challenge"`
		AllowCredentials []struct {
			ID string `json:"id"`
		} `json:"allowCredentials"`
	} `json:"publicKey"`
}

func (a *virtualAuthenticator) register(optionsJSON string) string {
	a.t.Helper()
	var options creationOptions
	if err := json.Unmarshal([]byte(optionsJSON), &options); err != nil {
		a.t.Fatalf("decode creation options: %v", err)
	}
	if options.PublicKey.Challenge == "" {
		a.t.Fatal("creation options are missing challenge")
	}
	userHandle, err := base64.RawURLEncoding.DecodeString(options.PublicKey.User.ID)
	if err != nil || len(userHandle) == 0 {
		a.t.Fatalf("decode user handle: %v", err)
	}
	a.userHandle = userHandle

	clientDataJSON := fmt.Sprintf(`{"type":"webauthn.create","challenge":%q,"origin":%q,"crossOrigin":false}`,
		options.PublicKey.Challenge, testOrigin)
	authData := a.authData(0x5d, 0, true)
	attestation, err := cbor.Marshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData,
	})
	if err != nil {
		a.t.Fatalf("encode attestation: %v", err)
	}
	response := map[string]any{
		"id":    base64.RawURLEncoding.EncodeToString(a.credID),
		"rawId": base64.RawURLEncoding.EncodeToString(a.credID),
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString([]byte(clientDataJSON)),
			"attestationObject": base64.RawURLEncoding.EncodeToString(attestation),
			"transports":        []string{"internal"},
		},
		"clientExtensionResults": map[string]any{},
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		a.t.Fatalf("encode registration response: %v", err)
	}
	return string(encoded)
}

type assertionParams struct {
	signCount    uint32
	challenge    string
	credentialID []byte
	userHandle   []byte
}

func (a *virtualAuthenticator) assert(optionsJSON string, params assertionParams) string {
	a.t.Helper()
	var options assertionOptions
	if err := json.Unmarshal([]byte(optionsJSON), &options); err != nil {
		a.t.Fatalf("decode assertion options: %v", err)
	}
	challenge := options.PublicKey.Challenge
	if params.challenge != "" {
		challenge = params.challenge
	}
	if challenge == "" {
		a.t.Fatal("assertion options are missing challenge")
	}
	credentialID := params.credentialID
	if credentialID == nil {
		credentialID = a.credID
	}
	userHandle := params.userHandle
	if userHandle == nil {
		userHandle = a.userHandle
	}

	clientDataJSON := fmt.Sprintf(`{"type":"webauthn.get","challenge":%q,"origin":%q,"crossOrigin":false}`,
		challenge, testOrigin)
	authData := a.authData(0x1d, params.signCount, false)
	clientDataHash := sha256.Sum256([]byte(clientDataJSON))
	signed := append(append([]byte(nil), authData...), clientDataHash[:]...)
	digest := sha256.Sum256(signed)
	signature, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		a.t.Fatalf("sign assertion: %v", err)
	}
	response := map[string]any{
		"id":    base64.RawURLEncoding.EncodeToString(credentialID),
		"rawId": base64.RawURLEncoding.EncodeToString(credentialID),
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString([]byte(clientDataJSON)),
			"authenticatorData": base64.RawURLEncoding.EncodeToString(authData),
			"signature":         base64.RawURLEncoding.EncodeToString(signature),
			"userHandle":        base64.RawURLEncoding.EncodeToString(userHandle),
		},
		"clientExtensionResults": map[string]any{},
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		a.t.Fatalf("encode assertion response: %v", err)
	}
	return string(encoded)
}

func (a *virtualAuthenticator) authData(flags byte, signCount uint32, attested bool) []byte {
	rpIDHash := sha256.Sum256([]byte(testRPID))
	buf := make([]byte, 0, 128)
	buf = append(buf, rpIDHash[:]...)
	buf = append(buf, flags)
	count := make([]byte, 4)
	binary.BigEndian.PutUint32(count, signCount)
	buf = append(buf, count...)
	if !attested {
		return buf
	}
	buf = append(buf, make([]byte, 16)...) // AAGUID
	length := make([]byte, 2)
	binary.BigEndian.PutUint16(length, uint16(len(a.credID)))
	buf = append(buf, length...)
	buf = append(buf, a.credID...)
	coseKey, err := cbor.Marshal(map[int]any{
		1:  2, // kty: EC2
		3:  -7,
		-1: 1, // crv: P-256
		-2: a.key.PublicKey.X.Bytes(),
		-3: a.key.PublicKey.Y.Bytes(),
	})
	if err != nil {
		a.t.Fatalf("encode COSE key: %v", err)
	}
	buf = append(buf, coseKey...)
	return buf
}

// ---- tests ----

func TestPasskeyRegistrationAndLoginSucceeds(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	ctx := context.Background()
	authenticator := newVirtualAuthenticator(t)

	options, err := fixture.service.BeginRegistration(ctx, "acct_alice", "alice@example.test", "Alice", "203.0.113.10")
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	if len(options.CeremonyID) < 32 {
		t.Fatalf("ceremony id is too short: %q", options.CeremonyID)
	}
	if !json.Valid([]byte(options.PublicKeyJSON)) {
		t.Fatal("public key options are not valid JSON")
	}

	credential, err := fixture.service.FinishRegistration(ctx, "acct_alice", options.CeremonyID,
		authenticator.register(options.PublicKeyJSON), "My laptop", "203.0.113.10")
	if err != nil {
		t.Fatalf("finish registration: %v", err)
	}
	if credential.Name != "My laptop" || !credential.BackupEligible || !credential.BackupState {
		t.Fatalf("unexpected credential: %+v", credential)
	}

	credentials, fallback, err := fixture.service.List(ctx, "acct_alice")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(credentials) != 1 || !fallback {
		t.Fatalf("list = %d credentials, fallback=%v", len(credentials), fallback)
	}

	loginOptions, err := fixture.service.BeginLogin(ctx, "203.0.113.10")
	if err != nil {
		t.Fatalf("begin login: %v", err)
	}
	result, err := fixture.service.FinishLogin(ctx, loginOptions.CeremonyID,
		authenticator.assert(loginOptions.PublicKeyJSON, assertionParams{signCount: 1}), "203.0.113.10")
	if err != nil {
		t.Fatalf("finish login: %v", err)
	}
	if result.AccountID != "acct_alice" {
		t.Fatalf("account = %q", result.AccountID)
	}
	if result.Credential.SignCount != 1 || !result.Credential.LastUsedAt.Valid {
		t.Fatalf("credential usage not updated: %+v", result.Credential)
	}
}

func TestPasskeyBeginLoginIsDiscoverable(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	ctx := context.Background()

	options, err := fixture.service.BeginLogin(ctx, "203.0.113.10")
	if err != nil {
		t.Fatalf("begin login: %v", err)
	}
	var parsed assertionOptions
	if err := json.Unmarshal([]byte(options.PublicKeyJSON), &parsed); err != nil {
		t.Fatalf("decode assertion options: %v", err)
	}
	if len(parsed.PublicKey.AllowCredentials) != 0 {
		t.Fatalf("discoverable login must not pin allowCredentials, got %d", len(parsed.PublicKey.AllowCredentials))
	}
	if parsed.PublicKey.Challenge == "" {
		t.Fatal("server challenge is missing")
	}
}

func TestPasskeyCeremonyExpires(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	ctx := context.Background()
	authenticator := newVirtualAuthenticator(t)

	options, err := fixture.service.BeginLogin(ctx, "203.0.113.10")
	if err != nil {
		t.Fatalf("begin login: %v", err)
	}
	fixture.redis.FastForward(2 * time.Minute)

	_, err = fixture.service.FinishLogin(ctx, options.CeremonyID,
		authenticator.assert(options.PublicKeyJSON, assertionParams{signCount: 1}), "203.0.113.10")
	if !errors.Is(err, ErrCeremonyNotFound) {
		t.Fatalf("expired ceremony error = %v, want ErrCeremonyNotFound", err)
	}
}

func TestPasskeyCeremonyIsSingleUse(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	ctx := context.Background()
	authenticator := newVirtualAuthenticator(t)

	registerOptions, err := fixture.service.BeginRegistration(ctx, "acct_alice", "alice@example.test", "Alice", "")
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	if _, err := fixture.service.FinishRegistration(ctx, "acct_alice", registerOptions.CeremonyID,
		authenticator.register(registerOptions.PublicKeyJSON), "key", ""); err != nil {
		t.Fatalf("finish registration: %v", err)
	}

	loginOptions, err := fixture.service.BeginLogin(ctx, "203.0.113.10")
	if err != nil {
		t.Fatalf("begin login: %v", err)
	}
	assertion := authenticator.assert(loginOptions.PublicKeyJSON, assertionParams{signCount: 1})
	if _, err := fixture.service.FinishLogin(ctx, loginOptions.CeremonyID, assertion, "203.0.113.10"); err != nil {
		t.Fatalf("first finish login: %v", err)
	}
	// 原 ceremony 已被一次性消费，重放必须失败。
	if _, err := fixture.service.FinishLogin(ctx, loginOptions.CeremonyID, assertion, "203.0.113.10"); !errors.Is(err, ErrCeremonyNotFound) {
		t.Fatalf("replayed ceremony error = %v, want ErrCeremonyNotFound", err)
	}
}

func TestPasskeyRejectsTamperedChallenge(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	ctx := context.Background()
	authenticator := newVirtualAuthenticator(t)

	registerOptions, err := fixture.service.BeginRegistration(ctx, "acct_alice", "alice@example.test", "Alice", "")
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	if _, err := fixture.service.FinishRegistration(ctx, "acct_alice", registerOptions.CeremonyID,
		authenticator.register(registerOptions.PublicKeyJSON), "key", ""); err != nil {
		t.Fatalf("finish registration: %v", err)
	}
	loginOptions, err := fixture.service.BeginLogin(ctx, "203.0.113.10")
	if err != nil {
		t.Fatalf("begin login: %v", err)
	}
	// 客户端自带/篡改 challenge：服务端只认 ceremony 里保存的 challenge。
	_, err = fixture.service.FinishLogin(ctx, loginOptions.CeremonyID,
		authenticator.assert(loginOptions.PublicKeyJSON, assertionParams{
			signCount: 1,
			challenge: "Y2xpZW50LXN1cHBsaWVkLWNoYWxsZW5nZQ",
		}), "203.0.113.10")
	if !errors.Is(err, ErrVerification) {
		t.Fatalf("tampered challenge error = %v, want ErrVerification", err)
	}
}

func TestPasskeyUnknownCredentialAndIneligibleAccountFailUniformly(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	fixture.addAccount("acct_bob", true, true)
	ctx := context.Background()
	alice := newVirtualAuthenticator(t)
	bob := newVirtualAuthenticator(t)

	// 为 Alice 注册一个凭证，再用未知 credential 做断言。
	options, err := fixture.service.BeginRegistration(ctx, "acct_alice", "alice@example.test", "Alice", "")
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	if _, err := fixture.service.FinishRegistration(ctx, "acct_alice", options.CeremonyID,
		alice.register(options.PublicKeyJSON), "key", ""); err != nil {
		t.Fatalf("finish registration: %v", err)
	}

	unknownLogin, err := fixture.service.BeginLogin(ctx, "203.0.113.10")
	if err != nil {
		t.Fatalf("begin login: %v", err)
	}
	randomCredentialID := make([]byte, 32)
	if _, err := rand.Read(randomCredentialID); err != nil {
		t.Fatalf("random credential: %v", err)
	}
	unknownErr := func() error {
		_, err := fixture.service.FinishLogin(ctx, unknownLogin.CeremonyID,
			alice.assert(unknownLogin.PublicKeyJSON, assertionParams{
				signCount:    1,
				credentialID: randomCredentialID,
			}), "203.0.113.10")
		return err
	}()

	// Bob 注册后账号被停用（无 profile），登录必须与未知 credential 同样失败。
	bobOptions, err := fixture.service.BeginRegistration(ctx, "acct_bob", "bob@example.test", "Bob", "")
	if err != nil {
		t.Fatalf("begin bob registration: %v", err)
	}
	if _, err := fixture.service.FinishRegistration(ctx, "acct_bob", bobOptions.CeremonyID,
		bob.register(bobOptions.PublicKeyJSON), "key", ""); err != nil {
		t.Fatalf("finish bob registration: %v", err)
	}
	fixture.accounts.states["acct_bob"].HasProfile = false
	disabledLogin, err := fixture.service.BeginLogin(ctx, "203.0.113.11")
	if err != nil {
		t.Fatalf("begin disabled login: %v", err)
	}
	disabledErr := func() error {
		_, err := fixture.service.FinishLogin(ctx, disabledLogin.CeremonyID,
			bob.assert(disabledLogin.PublicKeyJSON, assertionParams{signCount: 1}), "203.0.113.11")
		return err
	}()

	if !errors.Is(unknownErr, ErrVerification) || !errors.Is(disabledErr, ErrVerification) {
		t.Fatalf("expected uniform ErrVerification, unknown=%v disabled=%v", unknownErr, disabledErr)
	}
	if !strings.Contains(unknownErr.Error(), "assertion verification rejected") ||
		!strings.Contains(disabledErr.Error(), "assertion verification rejected") {
		t.Fatalf("errors leak distinct causes: unknown=%v disabled=%v", unknownErr, disabledErr)
	}
}

func TestPasskeySignCountRegressionIsRejected(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	ctx := context.Background()
	authenticator := newVirtualAuthenticator(t)

	options, err := fixture.service.BeginRegistration(ctx, "acct_alice", "alice@example.test", "Alice", "")
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	if _, err := fixture.service.FinishRegistration(ctx, "acct_alice", options.CeremonyID,
		authenticator.register(options.PublicKeyJSON), "key", ""); err != nil {
		t.Fatalf("finish registration: %v", err)
	}

	login := func(count uint32) error {
		loginOptions, err := fixture.service.BeginLogin(ctx, "203.0.113.10")
		if err != nil {
			t.Fatalf("begin login: %v", err)
		}
		_, err = fixture.service.FinishLogin(ctx, loginOptions.CeremonyID,
			authenticator.assert(loginOptions.PublicKeyJSON, assertionParams{signCount: count}), "203.0.113.10")
		return err
	}
	if err := login(2); err != nil {
		t.Fatalf("login with counter 2: %v", err)
	}
	if err := login(2); !errors.Is(err, ErrCloneDetected) {
		t.Fatalf("non-increasing counter error = %v, want ErrCloneDetected", err)
	}
	if err := login(1); !errors.Is(err, ErrCloneDetected) {
		t.Fatalf("regressed counter error = %v, want ErrCloneDetected", err)
	}
}

func TestPasskeyZeroSignCountIsAllowed(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	ctx := context.Background()
	authenticator := newVirtualAuthenticator(t)

	options, err := fixture.service.BeginRegistration(ctx, "acct_alice", "alice@example.test", "Alice", "")
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	if _, err := fixture.service.FinishRegistration(ctx, "acct_alice", options.CeremonyID,
		authenticator.register(options.PublicKeyJSON), "key", ""); err != nil {
		t.Fatalf("finish registration: %v", err)
	}
	// 平台同步凭证常见 0 计数；0/0 合法，不能误判为克隆。
	for i := 0; i < 2; i++ {
		loginOptions, err := fixture.service.BeginLogin(ctx, "203.0.113.10")
		if err != nil {
			t.Fatalf("begin login: %v", err)
		}
		if _, err := fixture.service.FinishLogin(ctx, loginOptions.CeremonyID,
			authenticator.assert(loginOptions.PublicKeyJSON, assertionParams{signCount: 0}), "203.0.113.10"); err != nil {
			t.Fatalf("zero counter login %d: %v", i, err)
		}
	}
}

func TestPasskeyRevokeLastCredentialRequiresFallback(t *testing.T) {
	fixture := newPasskeyFixture(t)
	// 没有密码、邮箱未验证：删掉唯一 Passkey 会失去登录方式。
	fixture.addAccount("acct_no_fallback", false, false)
	fixture.addAccount("acct_multi", false, false)
	fixture.addAccount("acct_with_password", true, false)
	ctx := context.Background()

	register := func(accountID string) *model.PasskeyCredential {
		authenticator := newVirtualAuthenticator(t)
		options, err := fixture.service.BeginRegistration(ctx, accountID, accountID+"@example.test", accountID, "")
		if err != nil {
			t.Fatalf("begin registration: %v", err)
		}
		credential, err := fixture.service.FinishRegistration(ctx, accountID, options.CeremonyID,
			authenticator.register(options.PublicKeyJSON), "key", "")
		if err != nil {
			t.Fatalf("finish registration: %v", err)
		}
		return credential
	}

	noFallback := register("acct_no_fallback")
	if _, err := fixture.service.Revoke(ctx, "acct_no_fallback", noFallback.ID); !errors.Is(err, ErrLastCredential) {
		t.Fatalf("revoking only passkey without fallback error = %v, want ErrLastCredential", err)
	}

	withPassword := register("acct_with_password")
	if remaining, err := fixture.service.Revoke(ctx, "acct_with_password", withPassword.ID); err != nil || remaining != 0 {
		t.Fatalf("revoke with password fallback = %d, %v", remaining, err)
	}

	// 有多个凭证时，即使没有 fallback 也允许逐个撤销，最后一个仍受保护。
	first := register("acct_multi")
	second := register("acct_multi")
	if _, err := fixture.service.Revoke(ctx, "acct_multi", first.ID); err != nil {
		t.Fatalf("revoke one of two: %v", err)
	}
	if _, err := fixture.service.Revoke(ctx, "acct_multi", second.ID); !errors.Is(err, ErrLastCredential) {
		t.Fatalf("revoking last of two error = %v, want ErrLastCredential", err)
	}
}

func TestPasskeyCannotTouchAnotherAccountsCredential(t *testing.T) {
	fixture := newPasskeyFixture(t)
	fixture.addAccount("acct_alice", true, true)
	fixture.addAccount("acct_bob", true, true)
	ctx := context.Background()

	authenticator := newVirtualAuthenticator(t)
	options, err := fixture.service.BeginRegistration(ctx, "acct_alice", "alice@example.test", "Alice", "")
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	credential, err := fixture.service.FinishRegistration(ctx, "acct_alice", options.CeremonyID,
		authenticator.register(options.PublicKeyJSON), "key", "")
	if err != nil {
		t.Fatalf("finish registration: %v", err)
	}
	if _, err := fixture.service.Rename(ctx, "acct_bob", credential.ID, "stolen"); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("cross-account rename error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := fixture.service.Revoke(ctx, "acct_bob", credential.ID); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("cross-account revoke error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := fixture.service.Revoke(ctx, "acct_alice", "not-a-uuid"); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("malformed id error = %v, want ErrCredentialNotFound", err)
	}
}

func TestPasskeyDisabledReturnsErrDisabled(t *testing.T) {
	cfg := config.DefaultPasskeyConfig()
	service, err := NewWithDeps(cfg, nil, nil, newMemoryPasskeyModel(), &fakeAccountGuard{})
	if err != nil {
		t.Fatalf("new disabled service: %v", err)
	}
	ctx := context.Background()
	if _, err := service.BeginLogin(ctx, ""); !errors.Is(err, ErrDisabled) {
		t.Fatalf("begin login error = %v", err)
	}
	if _, err := service.BeginRegistration(ctx, "acct", "", "", ""); !errors.Is(err, ErrDisabled) {
		t.Fatalf("begin registration error = %v", err)
	}
	if _, _, err := service.List(ctx, "acct"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("list error = %v", err)
	}
}
