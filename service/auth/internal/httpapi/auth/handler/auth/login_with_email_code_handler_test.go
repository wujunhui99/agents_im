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

type handlerLoginAuthRPC struct {
	authclient.LoginAuth
	resp *authpb.AuthResponse
	req  *authpb.LoginWithEmailCodeRequest
}

func (f *handlerLoginAuthRPC) LoginWithEmailCode(_ context.Context, in *authpb.LoginWithEmailCodeRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	f.req = in
	return f.resp, nil
}

func emailCodeHandlerResponse() *authpb.AuthResponse {
	return &authpb.AuthResponse{
		UserId:       "1001",
		PublicUserId: "hum_public_1001",
		Email:        "alice@example.test",
		DisplayName:  "Alice",
		AccountType:  "user",
		Token:        "email-code-token",
		ExpiresAt:    "2099-01-01T00:00:00Z",
	}
}

func TestLoginWithEmailCodeHandlerSetsSharedCookieOnlyForWebDevice(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	cases := []struct {
		device     string
		setBody    bool
		wantCookie bool
	}{
		{device: "web", setBody: true, wantCookie: true},
		{device: "console", setBody: true, wantCookie: false},
		{device: "", setBody: true, wantCookie: false},
		{device: "", setBody: false, wantCookie: false},
	}
	for _, tc := range cases {
		body := `{"email":"alice@example.test","code":"123456"}`
		if tc.setBody {
			body = `{"email":"alice@example.test","code":"123456","device":"` + tc.device + `"}`
		}
		client := &handlerLoginAuthRPC{resp: emailCodeHandlerResponse()}
		svcCtx := &svc.ServiceContext{LoginAuthRPC: client}
		req := httptest.NewRequest(http.MethodPost, "/auth/login/with-email-code", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		LoginWithEmailCodeHandler(svcCtx).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("device=%q status = %d body=%s", tc.device, rec.Code, rec.Body.String())
		}
		if client.req == nil || client.req.GetDevice() != tc.device {
			t.Fatalf("rpc device = %+v, want %q", client.req, tc.device)
		}
		var cookie *http.Cookie
		for _, candidate := range rec.Result().Cookies() {
			if candidate.Name == gatewayauth.HumanSessionCookieName && candidate.Value == "email-code-token" {
				cookie = candidate
			}
		}
		if tc.wantCookie {
			if cookie == nil || cookie.Value != "email-code-token" || cookie.Domain != "agtim.io" {
				t.Fatalf("shared cookie = %+v, want shared token", cookie)
			}
		} else if cookies := rec.Result().Cookies(); len(cookies) != 0 {
			t.Fatalf("device=%q set cookies: %+v", tc.device, cookies)
		}
	}
}
