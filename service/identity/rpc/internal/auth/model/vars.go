package model

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var ErrNotFound = sqlx.ErrNotFound

// auth 域 DB 整型编码单一来源（smallint）。
const (
	// EmailVerificationPurposeRegister 是 auth_email_verification_tokens.purpose 的注册取值。
	EmailVerificationPurposeRegister int64 = 1
	// EmailVerificationPurposeAgentRegister 是 Agent 注册邮箱验证的 purpose；
	// 与人类注册分开，保证同一邮箱的人类/Agent 验证码互不影响。
	EmailVerificationPurposeAgentRegister int64 = 2
	// EmailVerificationPurposeAgentReset 是 Agent 忘记密码/重置密码的 purpose。
	EmailVerificationPurposeAgentReset int64 = 3
	// EmailVerificationPurposeLogin 是邮箱验证码登录的 purpose；与注册隔离，
	// 登录验证码不能用于注册，注册验证码也不能用于登录。
	EmailVerificationPurposeLogin int64 = 4
	// PasswordAlgoBcrypt 是 password_algo / code_hash_algo 的 bcrypt 取值。
	PasswordAlgoBcrypt int64 = 1
)
