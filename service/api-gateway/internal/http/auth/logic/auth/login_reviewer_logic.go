package auth

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const invalidReviewerLoginMessage = "invalid email or password"

// LoginReviewerLogic implements the env-gated reviewer password login
// (issue #796). It is a dedicated path: it requires REVIEW_LOGIN_ENABLED and
// the allowlisted REVIEW_LOGIN_EMAIL at the BFF, rate limits per client IP +
// email with its own limiter, returns generic auth errors, and only accepts a
// response whose account_type is test (never admin).
type LoginReviewerLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLoginReviewerLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginReviewerLogic {
	return &LoginReviewerLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// LoginReviewer authenticates the configured reviewer test account through the
// existing identity Login RPC (same JWT/session issuance as other logins).
func (l *LoginReviewerLogic) LoginReviewer(req *types.ReviewerLoginReq) (*types.AuthResp, error) {
	ip := clientIP(l.ctx)
	email := strings.ToLower(strings.TrimSpace(req.Email))
	password := req.Password
	if email == "" || strings.TrimSpace(password) == "" {
		l.auditReviewerFailure(email, ip)
		return nil, apperror.Unauthenticated(invalidReviewerLoginMessage)
	}
	if !l.svcCtx.ReviewLogin.Allows(email) {
		l.auditReviewerFailure(email, ip)
		return nil, apperror.Unauthenticated(invalidReviewerLoginMessage)
	}
	if l.svcCtx.ReviewLoginLimiter == nil {
		return nil, apperror.Internal("reviewer login limiter is not configured")
	}
	key := ip + "|" + email
	if !l.svcCtx.ReviewLoginLimiter.Allow(key) {
		l.auditReviewerFailure(email, ip)
		return nil, apperror.RateLimited("too many login attempts, please try again later")
	}
	if l.svcCtx.AdminAuthRPC == nil {
		return nil, apperror.Internal("auth rpc is not configured")
	}
	// Mark this internal RPC as a reviewer-login attempt so identity-rpc runs
	// the review branch instead of the admin password path (admin login stays
	// unchanged). This is gRPC metadata, not a protocol change.
	rpcCtx := metadata.AppendToOutgoingContext(l.ctx, "x-review-login", "1")
	result, err := l.svcCtx.AdminAuthRPC.Login(rpcCtx, &authpb.LoginRequest{
		Email:    email,
		Password: password,
		Device:   req.Device,
		LoginIp:  ip,
	})
	if err != nil {
		l.auditReviewerFailure(email, ip)
		return nil, reviewerAuthError(err)
	}
	// Defense in depth: even if identity ever returned another account type,
	// this route only issues a test-account session and never an admin one.
	if result == nil ||
		!strings.EqualFold(result.GetAccountType(), string(sharemodel.AccountTypeTest)) ||
		!strings.EqualFold(strings.TrimSpace(result.GetEmail()), email) {
		l.auditReviewerFailure(email, ip)
		return nil, apperror.Unauthenticated(invalidReviewerLoginMessage)
	}
	resp, err := authResp(result)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(resp.Data.AccountType, string(sharemodel.AccountTypeTest)) {
		l.auditReviewerFailure(email, ip)
		return nil, apperror.Unauthenticated(invalidReviewerLoginMessage)
	}
	userID := resp.Data.UserID
	if userID == "" {
		userID = result.GetUserId()
	}
	l.Logger.Infof("reviewer login succeeded user_id=%s ip=%s", userID, ip)
	return resp, nil
}

// reviewerAuthError maps every identity rejection to a generic auth error.
// Only infrastructure/rate-limit conditions keep their distinct status; no
// upstream message (which might reveal account state) is forwarded verbatim.
func reviewerAuthError(err error) error {
	if st, ok := status.FromError(err); ok {
		switch st.Code() {
		case codes.Unavailable, codes.DeadlineExceeded:
			return apperror.ServiceUnavailable("service unavailable")
		case codes.ResourceExhausted:
			return apperror.RateLimited("too many login attempts, please try again later")
		}
	}
	return apperror.Unauthenticated(invalidReviewerLoginMessage)
}

func (l *LoginReviewerLogic) auditReviewerFailure(email, ip string) {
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
