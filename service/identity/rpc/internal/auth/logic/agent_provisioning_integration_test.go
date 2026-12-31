//go:build integration

package logic

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	authmodel "github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"
)

// TestAgentRegisterVerifyRotateProvisionsOAuthClient is the regression for the
// production FK failure:
//
//	POST /agent/auth/register -> POST /agent/auth/verify-email
//	-> POST /agent/credentials/rotate -> POST /oauth/token (client_credentials)
//
// It drives the real register/verify/rotate logic and real SQL, asserts every
// step leaves exactly one source='agent' oauth_clients row, and then inserts the
// same oauth_tokens row the client_credentials handler would persist. Before the
// fix that insert failed with SQLSTATE 23503 because oauth_tokens.client_id
// referenced an oauth_clients row that registration/rotation never created.
//
// The HTTP token endpoint itself is covered by
// service/identity/oauth/internal/server's Postgres integration test.
func TestAgentRegisterVerifyRotateProvisionsOAuthClient(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for integration tests")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	uniq := time.Now().UnixNano()
	users := &dbBackedUser{db: db, uniq: fmt.Sprintf("%d", uniq)}
	email := fmt.Sprintf("it-agent-flow-%d@example.test", uniq)
	mailer := &mailerStub{}

	conn := postgres.New(dsn)
	svcCtx := &svc.ServiceContext{
		Users:              users,
		Accounts:           users,
		Mailer:             mailer,
		Credentials:        authmodel.NewAuthCredentialsModel(conn),
		EmailVerifications: authmodel.NewAuthEmailVerificationTokensModel(conn),
		AgentCredentials:   authmodel.NewAgentCredentialsModel(conn),
		AccountsGuard:      authmodel.NewAccountsGuardModel(conn),
		AgentSuspension:    authmodel.NewAgentSuspensionModel(conn),
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from auth_credentials where account_id = $1`, users.createdAccountID)
		_, _ = db.ExecContext(context.Background(), `delete from auth_email_verification_tokens where email_normalized = $1`, email)
		_, _ = db.ExecContext(context.Background(), `delete from profiles where account_id = $1`, users.createdAccountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, users.createdAccountID)
	})

	// 1. Register: creates the agent account, password credential and
	// agent_credentials; the fix also inserts the matching oauth_clients row in
	// the same transaction.
	registered, err := NewRegisterAgentLogic(ctx, svcCtx).RegisterAgent(&auth.RegisterAgentRequest{
		Email:       email,
		Password:    "integration-password",
		DisplayName: "Integration Flow Agent",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if registered.GetClientId() == "" || registered.GetClientSecret() == "" {
		t.Fatalf("register did not return client credentials: %+v", registered)
	}
	if registered.GetEmailVerified() {
		t.Fatal("new agent must start unverified")
	}
	assertAgentOAuthClientRow(t, db, registered.GetClientId(), users.createdAccountID, "Integration Flow Agent", registered.GetScopes())

	// 2. Before email verification the account is not eligible for tokens; the
	// oauth handler would answer 400 unauthorized_client. We only assert the
	// state here because the HTTP path lives in the oauth service's own test.
	var emailVerified bool
	if err := db.QueryRowContext(ctx, `select email_verified_at is not null from accounts where account_id = $1`,
		users.createdAccountID).Scan(&emailVerified); err != nil {
		t.Fatalf("read email_verified_at: %v", err)
	}
	if emailVerified {
		t.Fatal("new agent must start unverified")
	}

	// 3. Verify email, then the client_credentials token row can be persisted
	// without any rotation.
	if len(mailer.sent) == 0 {
		t.Fatal("registration did not send a verification email")
	}
	verificationCode := mailer.sent[len(mailer.sent)-1].GetTemplateData()["code"]
	if verificationCode == "" {
		t.Fatal("verification email has no code")
	}
	if _, err := NewVerifyAgentEmailLogic(ctx, svcCtx).VerifyAgentEmail(&auth.VerifyAgentEmailRequest{
		Email: email,
		Code:  verificationCode,
	}); err != nil {
		t.Fatalf("verify email: %v", err)
	}

	assertOAuthTokenPersists(t, db, registered.GetClientId(), users.createdAccountID, uniq, "after-register")

	// 4. Rotate: the old secret stops working, the new secret reaches the same
	// single oauth_clients row, and token issuance keeps succeeding.
	rotated, err := NewRotateAgentCredentialLogic(ctx, svcCtx).RotateAgentCredential(&auth.RotateAgentCredentialRequest{
		ActorId: users.createdAccountID,
	})
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if rotated.GetClientId() != registered.GetClientId() || rotated.GetClientSecret() == registered.GetClientSecret() {
		t.Fatalf("rotate response = %+v, want same client id and a new secret", rotated)
	}
	assertAgentOAuthClientRow(t, db, registered.GetClientId(), users.createdAccountID, "Integration Flow Agent", rotated.GetScopes())

	active, err := svcCtx.AgentCredentials.FindActiveByAccountID(ctx, users.createdAccountID)
	if err != nil {
		t.Fatalf("find rotated credential: %v", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(active.SecretHash), []byte(registered.GetClientSecret())) == nil {
		t.Fatal("old secret still verifies after rotation")
	}
	if bcrypt.CompareHashAndPassword([]byte(active.SecretHash), []byte(rotated.GetClientSecret())) != nil {
		t.Fatal("new secret does not verify after rotation")
	}
	assertOAuthTokenPersists(t, db, rotated.GetClientId(), users.createdAccountID, uniq, "after-rotate")

	var credentials, clients int
	if err := db.QueryRowContext(ctx, `
select count(*) from agent_credentials where account_id = $1 and revoked_at is null`, users.createdAccountID).
		Scan(&credentials); err != nil {
		t.Fatalf("count agent_credentials: %v", err)
	}
	if err := db.QueryRowContext(ctx, `
select count(*) from oauth_clients where client_id = $1`, registered.GetClientId()).
		Scan(&clients); err != nil {
		t.Fatalf("count oauth_clients: %v", err)
	}
	if credentials != 1 || clients != 1 {
		t.Fatalf("agent_credentials=%d oauth_clients=%d, want exactly 1 each", credentials, clients)
	}
}

// assertOAuthTokenPersists performs the exact INSERT the client_credentials
// handler runs in store.SaveToken. It fails with SQLSTATE 23503 if the
// oauth_clients row is missing, which is the production bug.
func assertOAuthTokenPersists(t *testing.T, db *sql.DB, clientID, accountID string, uniq int64, stage string) {
	t.Helper()
	tokenHash := fmt.Sprintf("it-agent-flow-token-%d-%s", uniq, stage)
	if _, err := db.ExecContext(context.Background(), `
insert into oauth_tokens (token_hash, token_type, account_id, client_id, scope, audience, expires_at)
values ($1, 'access', $2, $3, 'mcp:message.read', 'https://mcp.example', now() + interval '1 hour')`,
		tokenHash, accountID, clientID); err != nil {
		t.Fatalf("persist client_credentials token %s: %v", stage, err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from oauth_tokens where token_hash = $1`, tokenHash)
	})
}

func assertAgentOAuthClientRow(t *testing.T, db *sql.DB, clientID, accountID, wantName, wantScopes string) {
	t.Helper()
	var source, authMethod, clientName, scopes, grants string
	if err := db.QueryRowContext(context.Background(), `
select source, token_endpoint_auth_method, client_name, scopes, grant_types::text
from oauth_clients where client_id = $1`, clientID).
		Scan(&source, &authMethod, &clientName, &scopes, &grants); err != nil {
		t.Fatalf("oauth_clients row for %s is missing: %v", clientID, err)
	}
	if source != "agent" || authMethod != "client_secret_post" {
		t.Fatalf("client source/auth = %q/%q, want agent/client_secret_post", source, authMethod)
	}
	if clientName != wantName || scopes != wantScopes {
		t.Fatalf("client name/scopes = %q/%q, want %q/%q", clientName, scopes, wantName, wantScopes)
	}
	if grants != `["client_credentials"]` {
		t.Fatalf("grant_types = %q, want client_credentials only", grants)
	}
	var boundAccount string
	if err := db.QueryRowContext(context.Background(),
		`select account_id from oauth_clients where client_id = $1`, clientID).Scan(&boundAccount); err != nil {
		t.Fatalf("read client account: %v", err)
	}
	if boundAccount != accountID {
		t.Fatalf("client account_id = %q, want %q", boundAccount, accountID)
	}
}

// dbBackedUser is the minimal in-process user/account directory used by auth
// logic in this test. It mirrors what user.rpc.CreateUser would persist
// (accounts + profiles), so register/verify/rotate run their real SQL.
type dbBackedUser struct {
	userclient.User
	userclient.AccountDirectory
	db               *sql.DB
	uniq             string
	createdAccountID string
	createdPublicID  string
}

func (u *dbBackedUser) CreateUser(ctx context.Context, in *userclient.CreateUserRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	if !strings.EqualFold(strings.TrimSpace(in.GetAccountType()), string(sharemodel.AccountTypeAgent)) {
		return nil, status.Error(codes.InvalidArgument, "this test fake only creates agents")
	}
	u.createdAccountID = "it-agent-flow-" + u.uniq
	u.createdPublicID = fmt.Sprintf("agt_%022d", time.Now().UnixNano()%1_000_000_000_000_000_000)
	email := strings.ToLower(strings.TrimSpace(in.GetEmail()))
	displayName := strings.TrimSpace(in.GetDisplayName())
	if displayName == "" {
		displayName = strings.TrimSpace(in.GetName())
	}
	if _, err := u.db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, null, $3)`, u.createdAccountID, email, u.createdPublicID); err != nil {
		return nil, err
	}
	if _, err := u.db.ExecContext(ctx, `
insert into profiles (account_id, display_name, name) values ($1, $2, $3)`,
		u.createdAccountID, displayName, displayName); err != nil {
		return nil, err
	}
	return u.GetUserByID(ctx, &userclient.GetUserByIDRequest{UserId: u.createdAccountID})
}

func (u *dbBackedUser) GetUserByID(ctx context.Context, in *userclient.GetUserByIDRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	return u.queryUser(ctx, `a.account_id = $1 or a.public_id = $1`, in.GetUserId())
}

func (u *dbBackedUser) GetAccountByEmail(ctx context.Context, in *userclient.GetAccountByEmailRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	accountType := int64(1)
	if strings.EqualFold(strings.TrimSpace(in.GetAccountType()), string(sharemodel.AccountTypeAgent)) {
		accountType = 2
	}
	return u.queryUser(ctx, `a.email_normalized = $1 and a.account_type = $2`,
		strings.ToLower(strings.TrimSpace(in.GetEmail())), accountType)
}

func (u *dbBackedUser) SetAccountEmailVerified(ctx context.Context, in *userclient.SetAccountEmailVerifiedRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	accountType := int64(1)
	if strings.EqualFold(strings.TrimSpace(in.GetAccountType()), string(sharemodel.AccountTypeAgent)) {
		accountType = 2
	}
	verifiedAt, err := time.Parse(time.RFC3339, in.GetVerifiedAt())
	if err != nil {
		verifiedAt = time.Now().UTC()
	}
	result, err := u.db.ExecContext(ctx, `
update accounts set email_verified_at = $3, updated_at = now()
where email_normalized = $1 and account_type = $2`,
		strings.ToLower(strings.TrimSpace(in.GetEmail())), accountType, verifiedAt)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return u.GetAccountByEmail(ctx, &userclient.GetAccountByEmailRequest{
		Email: in.GetEmail(), AccountType: in.GetAccountType(),
	})
}

func (u *dbBackedUser) queryUser(ctx context.Context, where string, args ...any) (*userclient.UserResponse, error) {
	var (
		accountID   string
		publicID    string
		accountType int64
		email       string
		displayName string
	)
	query := `
select a.account_id, a.public_id, a.account_type, a.email_normalized, coalesce(p.display_name, '')
from accounts a
left join profiles p on p.account_id = a.account_id
where ` + where + ` limit 1`
	if err := u.db.QueryRowContext(ctx, query, args...).Scan(&accountID, &publicID, &accountType, &email, &displayName); err != nil {
		if err == sql.ErrNoRows {
			return nil, status.Error(codes.NotFound, "account not found")
		}
		return nil, err
	}
	label := "user"
	if accountType == 2 {
		label = string(sharemodel.AccountTypeAgent)
	}
	return &userclient.UserResponse{User: &userclient.UserEntity{
		UserId:       accountID,
		PublicUserId: publicID,
		AccountType:  label,
		Email:        email,
		DisplayName:  displayName,
	}}, nil
}
