package server

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
)

// socialSignupAttribution builds the first-touch attribution captured at social
// login start. UTM values come from the validated start query; the signup
// origin is derived from the already-validated return_to (or the default main
// web origin), never from an unvalidated client value. Only a NEW human
// account created by this login consumes it.
func (s *Server) socialSignupAttribution(r *http.Request, returnOrigin string) signupattr.Attribution {
	attr := signupattr.FromQuery(r.URL.Query())
	originSource := returnOrigin
	if originSource == "" {
		originSource = s.cfg.WebBaseURL
	}
	attr.SignupOrigin = signupattr.OriginForURL(originSource)
	return attr.Normalize()
}
