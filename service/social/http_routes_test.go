package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/response"
	friendssvc "github.com/wujunhui99/agents_im/service/social/internal/http/friends/svc"
	groupssvc "github.com/wujunhui99/agents_im/service/social/internal/http/groups/svc"
	organizationssvc "github.com/wujunhui99/agents_im/service/social/internal/http/organizations/svc"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func newTestHTTPHandler(t *testing.T) http.Handler {
	t.Helper()
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	handler, err := buildHTTPHandler(&httpServiceContexts{
		Friends:       &friendssvc.ServiceContext{},
		Groups:        &groupssvc.ServiceContext{},
		Organizations: &organizationssvc.ServiceContext{},
	})
	if err != nil {
		t.Fatalf("buildHTTPHandler: %v", err)
	}
	return handler
}

func TestHTTPHandlerHealthz(t *testing.T) {
	handler := newTestHTTPHandler(t)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Fatalf("GET /healthz = %d %q, want 200 ok", rec.Code, rec.Body.String())
	}
}

// 新前缀路由已注册且可达：缺少网关注入的身份头时由 ctxuser 返回 401。
func TestHTTPHandlerDomainRoutesRequireIdentity(t *testing.T) {
	handler := newTestHTTPHandler(t)
	paths := []string{
		"/c/social/friends",
		"/c/social/agent-friend-requests",
		"/c/social/groups",
		"/c/social/organizations",
	}
	for _, path := range paths {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s = %d body=%s, want 401", path, rec.Code, rec.Body.String())
		}
	}
}

// 旧 api-gateway 路径不再由 social 域 HTTP 适配器直接暴露。
func TestHTTPHandlerOldPathsNotServed(t *testing.T) {
	handler := newTestHTTPHandler(t)
	for _, path := range []string{"/friends", "/groups", "/organizations", "/me/agent-friend-requests"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}
