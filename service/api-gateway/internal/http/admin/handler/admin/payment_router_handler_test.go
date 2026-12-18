package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/audit"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
)

type fakePaymentHandlerWriter struct {
	name string
	data map[string]string
}

func (f *fakePaymentHandlerWriter) UpsertSecret(context.Context, string, string, string) error {
	return nil
}

func (f *fakePaymentHandlerWriter) UpdateConfigMapData(_ context.Context, name string, data map[string]string) error {
	f.name = name
	f.data = data
	return nil
}

func (f *fakePaymentHandlerWriter) ApplyRuntimeLLM(context.Context, kube.RuntimeLLMTarget) error {
	return nil
}

func paymentRouterHandlerContext(writer *fakePaymentHandlerWriter, provider string) (*svc.ServiceContext, *bytes.Buffer) {
	var logBuffer bytes.Buffer
	svcCtx := &svc.ServiceContext{
		ConfigReader: &fakeConfigReader{configMap: kube.ConfigMapDetail{
			Name:      "agents-im-payment-router-uat",
			Namespace: "agents-im",
			Entries: []kube.ConfigMapEntry{
				{Key: "provider", Value: provider},
				{Key: "strategy", Value: "single"},
			},
		}},
		ConfigAudit:            audit.NewRecorderTo(&logBuffer),
		LLMWriter:              writer,
		PaymentRouterConfigMap: "agents-im-payment-router-uat",
	}
	return svcCtx, &logBuffer
}

func TestGetPaymentRouterHandlerReturnsProviderAndAudits(t *testing.T) {
	svcCtx, logBuffer := paymentRouterHandlerContext(&fakePaymentHandlerWriter{}, "creem")
	req := httptest.NewRequest(http.MethodGet, "/admin/payment/router", nil).WithContext(configTestContext())
	recorder := httptest.NewRecorder()

	GetPaymentRouterHandler(svcCtx)(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Code string `json:"code"`
		Data struct {
			Provider           string   `json:"provider"`
			Strategy           string   `json:"strategy"`
			ConfigMap          string   `json:"configMap"`
			Configuration      bool     `json:"configured"`
			AvailableProviders []string `json:"availableProviders"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Code != "OK" || body.Data.Provider != "creem" || body.Data.Strategy != "single" {
		t.Fatalf("unexpected response: %s", recorder.Body.String())
	}
	if !strings.Contains(logBuffer.String(), "payment_router") {
		t.Fatalf("audit log missing payment_router: %s", logBuffer.String())
	}
}

func TestUpdatePaymentRouterHandlerValidatesAndWritesConfigMap(t *testing.T) {
	writer := &fakePaymentHandlerWriter{}
	svcCtx, _ := paymentRouterHandlerContext(writer, "creem")
	req := httptest.NewRequest(http.MethodPut, "/admin/payment/router", strings.NewReader(`{"provider":"waffo"}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(configTestContext())
	recorder := httptest.NewRecorder()

	UpdatePaymentRouterHandler(svcCtx)(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if writer.name != "agents-im-payment-router-uat" || writer.data["provider"] != "waffo" {
		t.Fatalf("writer = name %q data %+v", writer.name, writer.data)
	}
	if !strings.Contains(recorder.Body.String(), `"provider":"waffo"`) {
		t.Fatalf("response did not return the new provider: %s", recorder.Body.String())
	}

	badWriter := &fakePaymentHandlerWriter{}
	badCtx, _ := paymentRouterHandlerContext(badWriter, "creem")
	badReq := httptest.NewRequest(http.MethodPut, "/admin/payment/router", strings.NewReader(`{"provider":"stripe"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq = badReq.WithContext(configTestContext())
	badRecorder := httptest.NewRecorder()
	UpdatePaymentRouterHandler(badCtx)(badRecorder, badReq)
	if badRecorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid provider status = %d body=%s", badRecorder.Code, badRecorder.Body.String())
	}
	if badWriter.data != nil {
		t.Fatalf("invalid provider wrote the ConfigMap: %+v", badWriter.data)
	}
}
