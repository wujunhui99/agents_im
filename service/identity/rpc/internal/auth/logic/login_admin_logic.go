package logic

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc/metadata"
)

type LoginAdminLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewLoginAdminLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginAdminLogic {
	return &LoginAdminLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// LoginAdmin 是管理控制台的密码登录：只接受 account_type=admin 的人类账号。
// 普通用户、测试账号、Agent 与不存在的邮箱都返回同一条 Unauthenticated 文案，
// 避免枚举账号，也确保用户端仍然只能走无密码登录。
func (l *LoginAdminLogic) LoginAdmin(in *auth.LoginRequest) (*auth.AuthResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}
	// Env-gated reviewer login (issue #796): only requests marked by the
	// dedicated gateway reviewer handler enter this branch, so the existing
	// admin password path is byte-for-byte unchanged even if REVIEW_LOGIN_EMAIL
	// is misconfigured to an admin address. It issues a session only for an
	// existing account_type=test account and never falls through to admin creds.
	if reviewLoginRequested(l.ctx) {
		return l.loginReviewer(email, in)
	}
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	cred, err := l.svcCtx.Credentials.FindAuthByEmailAndKind(l.ctx, email, sharemodel.AccountKindHuman)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if cred.AccountType != model.AccountTypeDBAdmin {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}
	if !verifyPassword(in.GetPassword(), cred.PasswordHash, cred.PasswordAlgo) {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	userResp, err := l.svcCtx.Users.GetUserByID(l.ctx, &userclient.GetUserByIDRequest{UserId: cred.AccountID})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	user := userResp.GetUser()
	if user == nil || user.GetAccountType() != string(sharemodel.AccountTypeAdmin) {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	resp, err := issueToken(l.ctx, l.svcCtx, user, in.GetDevice(), in.GetLoginIp())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}

// loginReviewer verifies the submitted password against the configured bcrypt
// hash and issues the same JWT/session as other logins, but only for an
// existing account whose account_type is test. Every rejection uses the same
// generic Unauthenticated error to avoid account enumeration.
func (l *LoginAdminLogic) loginReviewer(email string, in *auth.LoginRequest) (*auth.AuthResponse, error) {
	generic := rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	ip := in.GetLoginIp()
	if !l.svcCtx.ReviewLogin.Matches(email, time.Now()) {
		l.auditReviewerFailure(email, ip)
		return nil, generic
	}
	password := in.GetPassword()
	if strings.TrimSpace(password) == "" {
		l.auditReviewerFailure(email, ip)
		return nil, generic
	}
	if bcrypt.CompareHashAndPassword([]byte(l.svcCtx.ReviewLogin.PasswordHash), []byte(password)) != nil {
		l.auditReviewerFailure(email, ip)
		return nil, generic
	}

	userResp, err := l.svcCtx.Accounts.GetAccountByEmail(l.ctx, &userclient.GetAccountByEmailRequest{
		Email:       email,
		AccountType: "human",
	})
	if err != nil {
		if isNotFound(err) {
			l.auditReviewerFailure(email, ip)
			return nil, generic
		}
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	user := userResp.GetUser()
	if user == nil || user.GetAccountType() != string(sharemodel.AccountTypeTest) {
		l.auditReviewerFailure(email, ip)
		return nil, generic
	}

	resp, err := issueToken(l.ctx, l.svcCtx, user, in.GetDevice(), ip)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// Audit success with non-secret identifiers only (never password/hash).
	l.Logger.Infof("reviewer login succeeded user_id=%s ip=%s", user.GetUserId(), ip)
	return resp, nil
}

// reviewLoginMarker is internal gateway→identity gRPC metadata. The dedicated
// reviewer login handler sets it; the admin console handler does not. It is not
// part of the protocol module.
const reviewLoginMarker = "x-review-login"

func reviewLoginRequested(ctx context.Context) bool {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return false
	}
	for _, value := range md.Get(reviewLoginMarker) {
		if strings.TrimSpace(value) == "1" {
			return true
		}
	}
	return false
}

func (l *LoginAdminLogic) auditReviewerFailure(email, ip string) {
	l.Logger.Infof("reviewer login failed email=%s ip=%s", maskReviewEmail(email), ip)
}

// maskReviewEmail keeps audit logs useful without recording the full address.
func maskReviewEmail(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return "***"
	}
	local := email[:at]
	if len(local) == 1 {
		return local + "***@" + email[at+1:]
	}
	return local[:1] + "***" + local[len(local)-1:] + "@" + email[at+1:]
}
