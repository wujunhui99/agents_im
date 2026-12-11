package logic

import (
	"errors"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/passkey"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"
)

// passkeyFailMessage 是登录阶段统一失败文案：账号不存在、禁用、credential 未知/
// 已撤销、验签失败、ceremony 过期/重放都返回同一条，避免枚举。
const passkeyFailMessage = "passkey authentication failed"

// passkeyRegistrationFailMessage 用于注册验签失败（调用者已登录，不存在账号枚举）。
const passkeyRegistrationFailMessage = "passkey registration failed"

func passkeyOptions(result *passkey.Options) (string, string, int64) {
	if result == nil {
		return "", "", 0
	}
	return result.CeremonyID, result.PublicKeyJSON, int64(result.ExpiresIn / time.Second)
}

func passkeyCredentialData(credential *model.PasskeyCredential) *auth.PasskeyCredential {
	if credential == nil {
		return nil
	}
	lastUsedAt := ""
	if credential.LastUsedAt.Valid {
		lastUsedAt = formatTime(credential.LastUsedAt.Time)
	}
	return &auth.PasskeyCredential{
		Id:             credential.ID,
		Name:           credential.Name,
		CreatedAt:      formatTime(credential.CreatedAt),
		LastUsedAt:     lastUsedAt,
		BackupEligible: credential.BackupEligible,
		BackupState:    credential.BackupState,
		Transports:     append([]string(nil), credential.Transports...),
	}
}

// passkeyLoginError 把 Passkey 领域错误映射成 gRPC status；未知/禁用一律统一
// Unauthenticated。限流、配置关闭等运维类错误保持可区分。
func passkeyLoginError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, passkey.ErrDisabled):
		return rpcerror.ToStatus(apperror.ServiceUnavailable("passkey login is not enabled"))
	case errors.Is(err, passkey.ErrRateLimited):
		return rpcerror.ToStatus(apperror.RateLimited("passkey ceremony rate limit exceeded"))
	case errors.Is(err, passkey.ErrInvalidInput):
		return rpcerror.ToStatus(apperror.InvalidArgument("invalid passkey request"))
	case errors.Is(err, passkey.ErrIneligibleAccount),
		errors.Is(err, passkey.ErrVerification),
		errors.Is(err, passkey.ErrCloneDetected),
		errors.Is(err, passkey.ErrCredentialNotFound),
		errors.Is(err, passkey.ErrCeremonyNotFound):
		return rpcerror.ToStatus(apperror.Unauthenticated(passkeyFailMessage))
	default:
		return rpcerror.ToStatus(err)
	}
}

// passkeyRegistrationError 映射注册/管理错误。账号不合格返回 PermissionDenied，
// 凭证不存在返回 NotFound，最后一个凭证返回领域码 PASSKEY_LAST_CREDENTIAL。
func passkeyRegistrationError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, passkey.ErrDisabled):
		return rpcerror.ToStatus(apperror.ServiceUnavailable("passkey login is not enabled"))
	case errors.Is(err, passkey.ErrRateLimited):
		return rpcerror.ToStatus(apperror.RateLimited("passkey ceremony rate limit exceeded"))
	case errors.Is(err, passkey.ErrInvalidInput), errors.Is(err, passkey.ErrVerification):
		return rpcerror.ToStatus(apperror.InvalidArgument(passkeyRegistrationFailMessage))
	case errors.Is(err, passkey.ErrIneligibleAccount):
		return rpcerror.ToStatus(apperror.Forbidden("passkey is not available for this account"))
	case errors.Is(err, passkey.ErrCredentialNotFound):
		return rpcerror.ToStatus(apperror.NotFound("passkey credential not found"))
	case errors.Is(err, passkey.ErrLastCredential):
		return rpcerror.ToStatus(apperror.New(apperror.CodePasskeyLastCredential,
			"cannot remove the last passkey without another login method"))
	case errors.Is(err, passkey.ErrCeremonyNotFound):
		return rpcerror.ToStatus(apperror.InvalidArgument("passkey ceremony is invalid or expired"))
	default:
		return rpcerror.ToStatus(err)
	}
}

func normalizePasskeyAccountID(value string) (string, error) {
	accountID := strings.TrimSpace(value)
	if accountID == "" {
		return "", apperror.Unauthenticated(passkeyFailMessage)
	}
	return accountID, nil
}
