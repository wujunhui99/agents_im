package logic

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	stdmail "net/mail"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

// 注册邮箱验证码相关常量（沿用 internal/auth 既有契约）。
const (
	registrationCodeTTL       = 10 * time.Minute
	registrationSendCooldown  = time.Minute
	maxVerificationAttempts   = 5
	registrationEmailTemplate = 177952
	registrationEmailSubject  = "AgenticIM 注册验证码"
	registrationCodeLength    = 6
)

// normalizeEmail 校验并规范化邮箱（小写、trim、合法地址且含 @）。
func normalizeEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", apperror.InvalidArgument("email is required")
	}
	address, err := stdmail.ParseAddress(email)
	if err != nil || strings.TrimSpace(address.Address) == "" {
		return "", apperror.InvalidArgument("email is invalid")
	}
	normalized := strings.ToLower(strings.TrimSpace(address.Address))
	if !strings.Contains(normalized, "@") || len(normalized) > 254 {
		return "", apperror.InvalidArgument("email is invalid")
	}
	return normalized, nil
}

// syntheticEmailDomain 是测试/历史无邮箱账号的保留域；公开注册不允许占用，
// 避免普通用户注册出与测试账号相同的合成邮箱。
const syntheticEmailDomain = "@test.local"

// isSyntheticEmail 报告 email 是否落在保留的测试域名下。
func isSyntheticEmail(email string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(email)), syntheticEmailDomain)
}

// validateVerificationCodeFormat 校验验证码为 6 位数字。
func validateVerificationCodeFormat(code string) error {
	if len(code) != registrationCodeLength {
		return apperror.InvalidArgument("email verification code is invalid or expired")
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return apperror.InvalidArgument("email verification code is invalid or expired")
		}
	}
	return nil
}

// generateNumericRegistrationCode 生成 6 位随机数字验证码。
func generateNumericRegistrationCode() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", value.Int64()), nil
}

// randomTokenID 生成 16 字节随机十六进制 token id。
func randomTokenID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// formatTime 把时间格式化为 RFC3339(UTC)；零值返回空串。
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
