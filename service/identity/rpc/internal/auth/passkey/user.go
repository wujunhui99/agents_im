package passkey

import (
	"math"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
)

// webauthnUser 实现 webauthn.User。user.id 是服务端随机 userHandle，
// displayName/name 只用于认证器 UI，不参与账号解析。
type webauthnUser struct {
	id          []byte
	name        string
	displayName string
	credentials []*model.PasskeyCredential
}

func (u *webauthnUser) WebAuthnID() []byte {
	return u.id
}

func (u *webauthnUser) WebAuthnName() string {
	if u.name == "" {
		return "user"
	}
	return u.name
}

func (u *webauthnUser) WebAuthnDisplayName() string {
	if u.displayName != "" {
		return u.displayName
	}
	return u.WebAuthnName()
}

func (u *webauthnUser) WebAuthnCredentials() []webauthn.Credential {
	return webauthnUserCredentials(u.credentials)
}

// webauthnUserCredentials 把落库凭证投影成库要求的 webauthn.Credential。
// 只暴露验证必需的字段，不含任何私钥（浏览器持有私钥）。
func webauthnUserCredentials(credentials []*model.PasskeyCredential) webauthn.Credentials {
	converted := make(webauthn.Credentials, 0, len(credentials))
	for _, credential := range credentials {
		if credential == nil {
			continue
		}
		transports := make([]protocol.AuthenticatorTransport, 0, len(credential.Transports))
		for _, transport := range credential.Transports {
			transports = append(transports, protocol.AuthenticatorTransport(transport))
		}
		converted = append(converted, webauthn.Credential{
			ID:              credential.CredentialID,
			PublicKey:       credential.PublicKey,
			AttestationType: "none",
			Transport:       transports,
			Flags: webauthn.CredentialFlags{
				BackupEligible: credential.BackupEligible,
				BackupState:    credential.BackupState,
			},
			Authenticator: webauthn.Authenticator{
				AAGUID:    credential.AAGUID,
				SignCount: uint32Clamp(credential.SignCount),
			},
		})
	}
	return converted
}

func uint32Clamp(value int64) uint32 {
	if value <= 0 {
		return 0
	}
	if value > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(value)
}
