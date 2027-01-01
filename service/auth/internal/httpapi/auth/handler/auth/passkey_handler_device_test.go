package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/auth/authclient"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	"google.golang.org/grpc"
)

type handlerPasskeyAuthRPC struct {
	authclient.PasskeyAuth
	resp *authpb.AuthResponse
	req  *authpb.PasskeyLoginFinishRequest
}

func (f *handlerPasskeyAuthRPC) PasskeyLoginFinish(_ context.Context, in *authpb.PasskeyLoginFinishRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	f.req = in
	return f.resp, nil
}

func TestPasskeyLoginFinishHandlerSetsSharedCookieOnlyForWebDevice(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	for _, tc := range []struct {
		device     string
		wantCookie bool
	}{
		{device: "web", wantCookie: true},
		{device: "console", wantCookie: false},
		{device: "", wantCookie: false},
	} {
		respPayload := emailCodeHandlerResponse()
		respPayload.Token = "passkey-token"
		client := &handlerPasskeyAuthRPC{resp: respPayload}
		svcCtx := &svc.ServiceContext{PasskeyAuth: client}
		body := `{"ceremony_id":"cer_1","credential_json":"{}","device":"` + tc.device + `"}`
		req := httptest.NewRequest(http.MethodPost, "/auth/passkey/login/finish", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		PasskeyLoginFinishHandler(svcCtx).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("device=%q status = %d body=%s", tc.device, rec.Code, rec.Body.String())
		}
		if client.req == nil || client.req.GetDevice() != tc.device {
			t.Fatalf("rpc device = %+v, want %q", client.req, tc.device)
		}
		var cookie *http.Cookie
		for _, candidate := range rec.Result().Cookies() {
			if candidate.Name == gatewayauth.HumanSessionCookieName && candidate.Value == "passkey-token" {
				cookie = candidate
			}
		}
		if tc.wantCookie {
			if cookie == nil || cookie.Value != "passkey-token" || cookie.Domain != "agtim.io" {
				t.Fatalf("shared cookie = %+v, want shared token", cookie)
			}
		} else if cookies := rec.Result().Cookies(); len(cookies) != 0 {
			t.Fatalf("device=%q set cookies: %+v", tc.device, cookies)
		}
	}
}
