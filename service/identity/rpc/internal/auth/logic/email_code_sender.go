package logic

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	mailpb "github.com/wujunhui99/agents_im_protocol/mail/v1"
)

// emailCodeTemplate 描述一类验证码邮件的模板与存储 purpose。
type emailCodeTemplate struct {
	purpose         int64
	subject         string
	idempotencyKey  string
	cooldownMessage string
}

var (
	humanRegisterEmailCode = emailCodeTemplate{
		purpose:         model.EmailVerificationPurposeRegister,
		subject:         "AgenticIM 注册验证码",
		idempotencyKey:  "auth-register-email-code-",
		cooldownMessage: "registration email code was sent too recently",
	}
	agentRegisterEmailCode = emailCodeTemplate{
		purpose:         model.EmailVerificationPurposeAgentRegister,
		subject:         "AgenticIM Agent 邮箱验证码",
		idempotencyKey:  "agent-register-email-code-",
		cooldownMessage: "agent verification email code was sent too recently",
	}
	agentResetEmailCode = emailCodeTemplate{
		purpose:         model.EmailVerificationPurposeAgentReset,
		subject:         "AgenticIM Agent 密码重置验证码",
		idempotencyKey:  "agent-reset-email-code-",
		cooldownMessage: "agent password reset email code was sent too recently",
	}
	loginEmailCode = emailCodeTemplate{
		purpose:         model.EmailVerificationPurposeLogin,
		subject:         "AgenticIM 登录验证码",
		idempotencyKey:  "auth-login-email-code-",
		cooldownMessage: "login email code was sent too recently",
	}
)

// sendEmailCode 生成并发送一次性验证码，写 auth_email_verification_tokens。
// 同一 (purpose,email) 在冷却期内不再发送：cooldownAsError=true 时返回
// RateLimited（人类注册旧行为）；false 时静默跳过（Agent 重发/忘记密码，
// 避免通过错误码枚举账号是否存在）。
// 返回 sent=false 表示因冷却期没有发送。
func sendEmailCode(ctx context.Context, svcCtx *svc.ServiceContext, tpl emailCodeTemplate, email string, cooldownAsError bool) (expireMinutes int, sent bool, err error) {
	if svcCtx.Mailer == nil {
		return 0, false, apperror.ServiceUnavailable("mail service is not configured")
	}
	now := time.Now().UTC()
	latest, err := svcCtx.EmailVerifications.Latest(ctx, tpl.purpose, email)
	switch {
	case err == nil:
		if latest.LastSentAt.After(now.Add(-registrationSendCooldown)) {
			if cooldownAsError {
				return 0, false, apperror.RateLimited(tpl.cooldownMessage)
			}
			return int(registrationCodeTTL / time.Minute), false, nil
		}
	case errors.Is(err, model.ErrNotFound):
		// 无历史 token，继续发送。
	default:
		return 0, false, err
	}

	code, err := generateNumericRegistrationCode()
	if err != nil {
		return 0, false, apperror.Internal("generate verification code failed")
	}
	codeHash, err := hashPassword(code)
	if err != nil {
		return 0, false, apperror.Internal("hash verification code failed")
	}
	tokenID, err := randomTokenID()
	if err != nil {
		return 0, false, apperror.Internal("generate verification token failed")
	}
	expireMinutes = int(registrationCodeTTL / time.Minute)
	if expireMinutes <= 0 {
		expireMinutes = 1
	}

	if _, err := svcCtx.Mailer.SendTemplateEmail(ctx, &mailpb.SendTemplateEmailRequest{
		Recipients: []string{email},
		TemplateId: registrationEmailTemplate,
		Subject:    tpl.subject,
		TemplateData: map[string]string{
			"code":           code,
			"expire_minutes": fmt.Sprintf("%d", expireMinutes),
		},
		IdempotencyKey: tpl.idempotencyKey + tokenID,
	}); err != nil {
		return 0, false, apperror.ServiceUnavailable("mail service is unavailable")
	}

	if err := svcCtx.EmailVerifications.SupersedeAndInsert(ctx, &model.AuthEmailVerificationTokens{
		Id:              tokenID,
		Purpose:         tpl.purpose,
		EmailNormalized: email,
		CodeHash:        codeHash,
		CodeHashAlgo:    model.PasswordAlgoBcrypt,
		ExpiresAt:       now.Add(registrationCodeTTL),
		LastSentAt:      now,
		CreatedAt:       now,
	}); err != nil {
		return 0, false, err
	}
	return expireMinutes, true, nil
}
