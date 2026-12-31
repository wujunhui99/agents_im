package types

// LogoutData is the JSON payload of POST /auth/logout (issue #730).
type LogoutData struct {
	LoggedOut bool `json:"logged_out"`
}

type LogoutResp struct {
	Code    string     `json:"code"`
	Message string     `json:"message"`
	Data    LogoutData `json:"data"`
}
