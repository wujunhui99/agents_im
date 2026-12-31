package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/response"
	mediahttpsvc "github.com/wujunhui99/agents_im/service/resource/internal/http/media/svc"
	"github.com/wujunhui99/agents_im/service/resource/mediaclient"
	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc"
)

// stubMedia is a no-network mediaclient.Media for domain HTTP route tests.
type stubMedia struct{}

func (stubMedia) CreateUploadIntent(context.Context, *mediaclient.CreateUploadIntentRequest, ...grpc.CallOption) (*mediaclient.CreateUploadIntentResponse, error) {
	return &mediaclient.CreateUploadIntentResponse{
		MediaId:       "58537781550383104",
		PublicMediaId: "med_upload",
		ObjectKey:     "media/obj",
		UploadUrl:     "https://storage.example/upload",
	}, nil
}

func (stubMedia) CompleteUpload(_ context.Context, _ *mediaclient.CompleteUploadRequest, _ ...grpc.CallOption) (*mediaclient.CompleteUploadResponse, error) {
	return &mediaclient.CompleteUploadResponse{Media: &mediaclient.MediaObject{PublicMediaId: "med_completed", Status: "ready"}}, nil
}

func (stubMedia) GetMedia(_ context.Context, _ *mediaclient.GetMediaRequest, _ ...grpc.CallOption) (*mediaclient.MediaObject, error) {
	return &mediaclient.MediaObject{MediaId: "58537781550383104", PublicMediaId: "med_owned", OwnerUserId: "user_123", Status: "ready"}, nil
}

func (stubMedia) GetDownloadURL(_ context.Context, _ *mediaclient.GetDownloadURLRequest, _ ...grpc.CallOption) (*mediaclient.GetDownloadURLResponse, error) {
	return &mediaclient.GetDownloadURLResponse{MediaId: "58537781550383104", PublicMediaId: "med_owned", DownloadUrl: "https://storage.example/download", ExpiresAt: 1700000000}, nil
}

func (stubMedia) GetDownloadURLs(context.Context, *mediaclient.GetDownloadURLsRequest, ...grpc.CallOption) (*mediaclient.GetDownloadURLsResponse, error) {
	return &mediaclient.GetDownloadURLsResponse{}, nil
}

func (stubMedia) GetAvatarDisplayURL(context.Context, *mediaclient.GetAvatarDisplayURLRequest, ...grpc.CallOption) (*mediaclient.GetDownloadURLResponse, error) {
	return &mediaclient.GetDownloadURLResponse{DownloadUrl: "https://storage.example/avatar"}, nil
}

func (stubMedia) ValidateAvatarMedia(context.Context, *mediaclient.ValidateAvatarMediaRequest, ...grpc.CallOption) (*mediaclient.ValidateMediaResponse, error) {
	return &mediaclient.ValidateMediaResponse{}, nil
}

func (stubMedia) ValidateMessageMedia(context.Context, *mediaclient.ValidateMessageMediaRequest, ...grpc.CallOption) (*mediaclient.ValidateMediaResponse, error) {
	return &mediaclient.ValidateMediaResponse{}, nil
}

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	// Production main installs the shared error handler; httpx config is process-global.
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	h, err := NewHandler("resource", &mediahttpsvc.ServiceContext{ResourceRPC: stubMedia{}})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	return h
}

func doRequest(h http.Handler, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)
	return resp
}

func TestHealthz(t *testing.T) {
	h := newTestHandler(t)
	resp := doRequest(h, http.MethodGet, "/healthz", "", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", resp.Code)
	}
	if !strings.Contains(resp.Body.String(), `"service":"resource"`) {
		t.Fatalf("healthz body = %s", resp.Body.String())
	}
}

func TestDomainRoutesUseResourcePaths(t *testing.T) {
	h := newTestHandler(t)
	auth := map[string]string{"X-Agents-User-Id": "user_123"}

	t.Run("create upload intent requires gateway identity", func(t *testing.T) {
		body := `{"purpose":"avatar","filename":"a.png","contentType":"image/png","sizeBytes":12}`
		resp := doRequest(h, http.MethodPost, "/c/resource/uploads", body, nil)
		if resp.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous create upload status = %d, want 401; body = %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("create upload intent via trusted header", func(t *testing.T) {
		body := `{"purpose":"avatar","filename":"a.png","contentType":"image/png","sizeBytes":12}`
		resp := doRequest(h, http.MethodPost, "/c/resource/uploads", body, auth)
		if resp.Code != http.StatusOK {
			t.Fatalf("create upload status = %d, want 200; body = %s", resp.Code, resp.Body.String())
		}
		if !strings.Contains(resp.Body.String(), "med_upload") {
			t.Fatalf("create upload body = %s, want public media id", resp.Body.String())
		}
	})

	t.Run("complete upload", func(t *testing.T) {
		resp := doRequest(h, http.MethodPost, "/c/resource/uploads/med_owned/complete", "", auth)
		if resp.Code != http.StatusOK {
			t.Fatalf("complete upload status = %d, want 200; body = %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("download url", func(t *testing.T) {
		resp := doRequest(h, http.MethodGet, "/c/resource/med_owned/download-url", "", auth)
		if resp.Code != http.StatusOK {
			t.Fatalf("download url status = %d, want 200; body = %s", resp.Code, resp.Body.String())
		}
		if !strings.Contains(resp.Body.String(), "storage.example/download") {
			t.Fatalf("download url body = %s", resp.Body.String())
		}
	})

	t.Run("public avatar redirect", func(t *testing.T) {
		resp := doRequest(h, http.MethodGet, "/c/resource/avatars/med_owned", "", nil)
		if resp.Code != http.StatusTemporaryRedirect {
			t.Fatalf("avatar status = %d, want 307; body = %s", resp.Code, resp.Body.String())
		}
		if got := resp.Header().Get("Location"); got != "https://storage.example/avatar" {
			t.Fatalf("avatar redirect = %q", got)
		}
	})

	t.Run("old gateway paths are not served", func(t *testing.T) {
		for _, target := range []string{"/media/uploads", "/media/avatars/med_owned"} {
			resp := doRequest(h, http.MethodGet, target, "", auth)
			if resp.Code != http.StatusNotFound {
				t.Fatalf("GET %s status = %d, want 404", target, resp.Code)
			}
		}
	})
}
