// Package httpapi assembles the auth service's own HTTP BFF surface: a static
// route table (routes.yaml) compiled by pkg/domainhttp plus the moved
// auth / agent / user BFF handlers. The edge api-gateway enforces public
// authentication, roles and rate limits; pkg/domainhttp restores the
// gateway-injected X-Agents-* headers into ctxuser claims.
package httpapi

import (
	_ "embed"
	"errors"
	"fmt"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	authhandler "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/handler/auth"
	authsvc "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	userhandler "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/user/handler/user"
	usersvc "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/user/svc"
)

// routesYAML is the auth service's static HTTP route table. Paths use the new
// public prefixes (/c/auth/* for auth/user, unchanged /agent/auth/* and
// /agent/credentials/* for agents) while handler names stay identical to the
// old api-gateway registry.
//
//go:embed routes.yaml
var routesYAML []byte

// Contexts bundles the migrated auth and user BFF ServiceContexts.
type Contexts struct {
	Auth *authsvc.ServiceContext
	User *usersvc.ServiceContext
}

// NewHandler registers every auth / agent / user BFF handler by name and
// compiles the embedded route table. A missing handler name or invalid route
// fails at startup instead of silently serving 404s.
func NewHandler(contexts *Contexts) (http.Handler, error) {
	if contexts == nil || contexts.Auth == nil || contexts.User == nil {
		return nil, errors.New("auth httpapi service contexts are required")
	}
	authCtx := contexts.Auth
	userCtx := contexts.User
	handlers := map[string]http.HandlerFunc{
		// auth domain (email-code login/register/validate public; Passkey login public).
		"auth.send_login_email_code":           authhandler.SendLoginEmailCodeHandler(authCtx),
		"auth.login_with_email_code":           authhandler.LoginWithEmailCodeHandler(authCtx),
		"auth.login_admin_with_password":       authhandler.LoginAdminWithPasswordHandler(authCtx),
		"auth.login_reviewer":                   authhandler.LoginReviewerHandler(authCtx),
		"auth.register":                        authhandler.RegisterHandler(authCtx),
		"auth.request_registration_email_code": authhandler.RequestRegistrationEmailCodeHandler(authCtx),
		"auth.validate_token":                  authhandler.ValidateTokenHandler(authCtx),
		// shared SSO session (issue #730): cookie-backed /c/auth/session and logout.
		"auth.session": authhandler.SessionHandler(authCtx),
		"auth.logout":  authhandler.LogoutHandler(authCtx),
		// passkey: login begin/finish public (ceremony/rate limits in auth-rpc).
		"auth.passkey_login_begin":     authhandler.PasskeyLoginBeginHandler(authCtx),
		"auth.passkey_login_finish":    authhandler.PasskeyLoginFinishHandler(authCtx),
		"auth.passkey_register_begin":  authhandler.PasskeyRegistrationBeginHandler(authCtx),
		"auth.passkey_register_finish": authhandler.PasskeyRegistrationFinishHandler(authCtx),
		"auth.passkey_list":            authhandler.ListPasskeysHandler(authCtx),
		"auth.passkey_rename":          authhandler.RenamePasskeyHandler(authCtx),
		"auth.passkey_revoke":          authhandler.RevokePasskeyHandler(authCtx),
		// agent auth domain (credential routes require identity from the edge).
		"agent.register":            authhandler.AgentRegisterHandler(authCtx),
		"agent.login":               authhandler.AgentLoginHandler(authCtx),
		"agent.verify_email":        authhandler.AgentVerifyEmailHandler(authCtx),
		"agent.resend_verification": authhandler.AgentResendVerificationHandler(authCtx),
		"agent.forgot_password":     authhandler.AgentForgotPasswordHandler(authCtx),
		"agent.reset_password":      authhandler.AgentResetPasswordHandler(authCtx),
		"agent.credential_rotate":   authhandler.AgentCredentialRotateHandler(authCtx),
		"agent.credential_revoke":   authhandler.AgentCredentialRevokeHandler(authCtx),
		// user domain (public account routes + authenticated /me routes).
		"user.get_me":               userhandler.GetMeHandler(userCtx),
		"user.update_me":            userhandler.UpdateMeHandler(userCtx),
		"user.update_me_avatar":     userhandler.UpdateMeAvatarHandler(userCtx),
		"user.list_my_agents":       userhandler.ListMyAgentsHandler(userCtx),
		"user.rename_my_agent":      userhandler.RenameMyAgentHandler(userCtx),
		"user.update_my_agent_card": userhandler.UpdateMyAgentCardHandler(userCtx),
		"user.create_user":          userhandler.CreateUserHandler(userCtx),
		"user.create_account":       userhandler.CreateAccountHandler(userCtx),
		"user.exists_user":          userhandler.ExistsUserHandler(userCtx),
		"user.exists_account":       userhandler.ExistsAccountHandler(userCtx),
		"user.get_user_by_email":    userhandler.GetUserByEmailHandler(userCtx),
		"user.get_account_by_email": userhandler.GetAccountByEmailHandler(userCtx),
	}
	handler, err := domainhttp.NewHandler("auth", routesYAML, handlers)
	if err != nil {
		return nil, fmt.Errorf("auth httpapi: %w", err)
	}
	return handler, nil
}
