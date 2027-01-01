package auth

import (
	"net/http"
	"time"

	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
)

// SharedBrowserDevice is the device/session slot of the human browser session
// shared between agtim.io and mail.agtim.io. Only login flows on this slot may
// write the shared .agtim.io session cookies; console (device "console") and
// agent sessions stay isolated.
const SharedBrowserDevice = "web"

// setSharedSessionTokenForDevice writes the shared browser session cookie only
// when the login occupied the shared browser device slot.
func setSharedSessionTokenForDevice(w http.ResponseWriter, device, token string, expiresAt time.Time) {
	if device != SharedBrowserDevice {
		return
	}
	gatewayauth.SetSessionToken(w, token, expiresAt)
}
