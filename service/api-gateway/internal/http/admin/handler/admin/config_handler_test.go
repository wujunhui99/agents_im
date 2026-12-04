package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/audit"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
)

type fakeConfigReader struct {
	configMaps   []kube.ConfigMapSummary
	configMap    kube.ConfigMapDetail
	configMapErr error
	secrets      []kube.SecretSummary
	secret       kube.SecretDetail
	secretErr    error
}

func (f *fakeConfigReader) ListConfigMaps(context.Context) ([]kube.ConfigMapSummary, error) {
	return f.configMaps, f.configMapErr
}

func (f *fakeConfigReader) GetConfigMap(context.Context, string) (kube.ConfigMapDetail, error) {
	return f.configMap, f.configMapErr
}

func (f *fakeConfigReader) ListSecrets(context.Context) ([]kube.SecretSummary, error) {
	return f.secrets, nil
}

func (f *fakeConfigReader) GetSecret(context.Context, string) (kube.SecretDetail, error) {
	return f.secret, f.secretErr
}

func configTestContext() context.Context {
	return context.WithValue(context.Background(), ctxuser.UserIDClaim, "admin-1")
}

func TestListConfigMapsHandlerReturnsItemsAndAudits(t *testing.T) {
	var logBuffer bytes.Buffer
	svcCtx := &svc.ServiceContext{
		ConfigReader: &fakeConfigReader{configMaps: []kube.ConfigMapSummary{
			{Name: "agents-im-config", KeyCount: 3, CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
		}},
		ConfigAudit: audit.NewRecorderTo(&logBuffer),
	}
	req := httptest.NewRequest(http.MethodGet, "/admin/config/configmaps", nil).WithContext(configTestContext())
	req.RemoteAddr = "203.0.113.9:12345"
	recorder := httptest.NewRecorder()

	ListConfigMapsHandler(svcCtx)(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Code string `json:"code"`
		Data struct {
			Items []struct {
				Name      string `json:"name"`
				KeyCount  int    `json:"key_count"`
				CreatedAt string `json:"created_at"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Code != "OK" || len(body.Data.Items) != 1 || body.Data.Items[0].Name != "agents-im-config" ||
		body.Data.Items[0].KeyCount != 3 || body.Data.Items[0].CreatedAt == "" {
		t.Fatalf("body = %s", recorder.Body.String())
	}

	assertAudit(t, logBuffer.String(), "admin-1", "list", "configmaps", "", "203.0.113.9")
}

func TestGetSecretHandlerNeverReturnsValue(t *testing.T) {
	var logBuffer bytes.Buffer
	svcCtx := &svc.ServiceContext{
		ConfigReader: &fakeConfigReader{secret: kube.SecretDetail{
			Name:      "agents-im-secrets",
			Namespace: "agents-im",
			Type:      "Opaque",
			CreatedAt: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC),
			Keys: []kube.SecretKey{
				{Key: "JWT_SECRET", Length: 64, Masked: kube.Mask},
			},
		}},
		ConfigAudit: audit.NewRecorderTo(&logBuffer),
	}
	req := httptest.NewRequest(http.MethodGet, "/admin/config/secrets/agents-im-secrets", nil).WithContext(configTestContext())
	req = pathvar.WithVars(req, map[string]string{"name": "agents-im-secrets"})
	req.RemoteAddr = "198.51.100.7:443"
	recorder := httptest.NewRecorder()

	GetSecretHandler(svcCtx)(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	raw := recorder.Body.String()
	if strings.Contains(raw, "c2VjcmV0") || strings.Contains(raw, "stringData") || strings.Contains(raw, "super-secret") {
		t.Fatalf("secret response leaked value material: %s", raw)
	}
	var body struct {
		Data struct {
			Name string `json:"name"`
			Type string `json:"type"`
			Keys []struct {
				Key    string `json:"key"`
				Length int    `json:"length"`
				Masked string `json:"masked"`
			} `json:"keys"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.Name != "agents-im-secrets" || body.Data.Type != "Opaque" || len(body.Data.Keys) != 1 {
		t.Fatalf("body = %s", raw)
	}
	if body.Data.Keys[0].Key != "JWT_SECRET" || body.Data.Keys[0].Length != 64 || body.Data.Keys[0].Masked != kube.Mask {
		t.Fatalf("key = %+v", body.Data.Keys[0])
	}
	assertAudit(t, logBuffer.String(), "admin-1", "get", "secrets", "agents-im-secrets", "198.51.100.7")
}

func TestConfigHandlerOutsideClusterReturnsClearError(t *testing.T) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	svcCtx := &svc.ServiceContext{ConfigReaderErr: errors.New("no ServiceAccount mount")}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/config/secrets", nil).WithContext(configTestContext())

	ListSecretsHandler(svcCtx)(recorder, req)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "SERVICE_UNAVAILABLE") {
		t.Fatalf("body = %s", recorder.Body.String())
	}
}

func TestConfigHandlerMapsNotFound(t *testing.T) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	svcCtx := &svc.ServiceContext{ConfigReader: &fakeConfigReader{secretErr: errors.New(`secret "missing" not found`)}}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/config/secrets/missing", nil).WithContext(configTestContext())
	req = pathvar.WithVars(req, map[string]string{"name": "missing"})

	GetSecretHandler(svcCtx)(recorder, req)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func assertAudit(t *testing.T, line, user, action, resource, name, ip string) {
	t.Helper()
	const prefix = "admin_config_audit "
	if !strings.HasPrefix(line, prefix) {
		t.Fatalf("audit line = %q", line)
	}
	var event audit.Event
	if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, prefix))), &event); err != nil {
		t.Fatalf("decode audit %q: %v", line, err)
	}
	if event.AdminUser != user || event.Action != action || event.Resource != resource || event.Name != name || event.IP != ip {
		t.Fatalf("audit = %+v", event)
	}
	if event.Timestamp == "" || event.Outcome != "ok" {
		t.Fatalf("audit timestamp/outcome = %+v", event)
	}
}

func TestListSecretsHandlerReturnsNoValueMaterial(t *testing.T) {
	var logBuffer bytes.Buffer
	svcCtx := &svc.ServiceContext{
		ConfigReader: &fakeConfigReader{secrets: []kube.SecretSummary{
			{Name: "agents-im-secrets", Type: "Opaque", KeyCount: 2, CreatedAt: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)},
		}},
		ConfigAudit: audit.NewRecorderTo(&logBuffer),
	}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/config/secrets", nil).WithContext(configTestContext())
	req.RemoteAddr = "192.0.2.10:8080"

	ListSecretsHandler(svcCtx)(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	raw := recorder.Body.String()
	if strings.Contains(raw, "c2VjcmV0") || strings.Contains(raw, "stringData") {
		t.Fatalf("secret list leaked value material: %s", raw)
	}
	if !strings.Contains(raw, `"key_count":2`) || !strings.Contains(raw, `"type":"Opaque"`) {
		t.Fatalf("body = %s", raw)
	}
	assertAudit(t, logBuffer.String(), "admin-1", "list", "secrets", "", "192.0.2.10")
}
