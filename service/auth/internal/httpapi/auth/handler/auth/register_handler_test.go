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

type handlerRegisterAuthRPC struct {
	authclient.Auth
	resp *authpb.AuthResponse
	req  *authpb.RegisterRequest
}

func (f *handlerRegisterAuthRPC) Register(_ context.Context, in *authpb.RegisterRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	f.req = in
	return f.resp, nil
}

func TestRegisterHandlerSetsSharedCookieOnlyForWebDevice(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	cases := []struct {
		device     string
		wantCookie bool
	}{
		{device: "web", wantCookie: true},
		{device: "console", wantCookie: false},
		{device: "", wantCookie: false},
	}
	for _, tc := range cases {
		respPayload := emailCodeHandlerResponse()
		respPayload.Token = "register-token"
		client := &handlerRegisterAuthRPC{resp: respPayload}
		svcCtx := &svc.ServiceContext{AuthRPC: client}
		body := `{"email":"alice@example.test","email_verification_code":"123456","display_name":"Alice","device":"` + tc.device + `"}`
		req := httptest.NewRequest(http.MethodPost, "/auth/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		RegisterHandler(svcCtx).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("device=%q status = %d body=%s", tc.device, rec.Code, rec.Body.String())
		}
		if client.req == nil || client.req.GetDevice() != tc.device {
			t.Fatalf("rpc device = %+v, want %q", client.req, tc.device)
		}
		var cookie *http.Cookie
		for _, candidate := range rec.Result().Cookies() {
			if candidate.Name == gatewayauth.HumanSessionCookieName && candidate.Value == "register-token" {
				cookie = candidate
			}
		}
		if tc.wantCookie {
			if cookie == nil || cookie.Value != "register-token" || cookie.Domain != "agtim.io" {
				t.Fatalf("shared cookie = %+v, want shared token", cookie)
			}
		} else if cookies := rec.Result().Cookies(); len(cookies) != 0 {
			t.Fatalf("device=%q set cookies: %+v", tc.device, cookies)
		}
	}
}
