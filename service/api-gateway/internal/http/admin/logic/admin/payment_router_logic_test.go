package admin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
)

type fakePaymentRouterReader struct {
	detail kube.ConfigMapDetail
	err    error
	name   string
}

func (f *fakePaymentRouterReader) ListConfigMaps(context.Context) ([]kube.ConfigMapSummary, error) {
	return nil, nil
}
func (f *fakePaymentRouterReader) GetConfigMap(_ context.Context, name string) (kube.ConfigMapDetail, error) {
	f.name = name
	return f.detail, f.err
}
func (f *fakePaymentRouterReader) ListSecrets(context.Context) ([]kube.SecretSummary, error) {
	return nil, nil
}
func (f *fakePaymentRouterReader) GetSecret(context.Context, string) (kube.SecretDetail, error) {
	return kube.SecretDetail{}, nil
}

type fakePaymentRouterWriter struct {
	name string
	data map[string]string
	err  error
}

func (f *fakePaymentRouterWriter) UpsertSecret(context.Context, string, string, string) error {
	return nil
}
func (f *fakePaymentRouterWriter) UpdateConfigMapData(_ context.Context, name string, data map[string]string) error {
	f.name = name
	f.data = data
	return f.err
}
func (f *fakePaymentRouterWriter) ApplyRuntimeLLM(context.Context, kube.RuntimeLLMTarget) error {
	return nil
}

func paymentRouterDetail(entries map[string]string) kube.ConfigMapDetail {
	detail := kube.ConfigMapDetail{Name: "agents-im-payment-router-uat", Namespace: "agents-im"}
	for key, value := range entries {
		detail.Entries = append(detail.Entries, kube.ConfigMapEntry{Key: key, Value: value})
	}
	return detail
}

func newPaymentRouterTestLogic(reader *fakePaymentRouterReader, writer *fakePaymentRouterWriter) *PaymentRouterLogic {
	return &PaymentRouterLogic{
		ctx: context.Background(),
		svcCtx: &svc.ServiceContext{
			ConfigReader:           reader,
			LLMWriter:              writer,
			PaymentRouterConfigMap: "agents-im-payment-router-uat",
		},
	}
}

func TestPaymentRouterGetReadsProviderAndStrategy(t *testing.T) {
	reader := &fakePaymentRouterReader{detail: paymentRouterDetail(map[string]string{
		"provider": "creem",
		"strategy": "single",
		"note":     "keep me",
	})}
	logic := newPaymentRouterTestLogic(reader, &fakePaymentRouterWriter{})

	resp, err := logic.Get(&types.AdminPaymentRouterReq{})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if reader.name != "agents-im-payment-router-uat" {
		t.Fatalf("configmap name = %q", reader.name)
	}
	if resp.Data.Provider != "creem" || resp.Data.Strategy != "single" || !resp.Data.Configured {
		t.Fatalf("unexpected data: %+v", resp.Data)
	}
	if resp.Data.ConfigMap != "agents-im-payment-router-uat" {
		t.Fatalf("configMap = %q", resp.Data.ConfigMap)
	}
}

func TestPaymentRouterGetDefaultsMissingStrategyToSingle(t *testing.T) {
	reader := &fakePaymentRouterReader{detail: paymentRouterDetail(map[string]string{
		"provider": "waffo",
	})}
	logic := newPaymentRouterTestLogic(reader, &fakePaymentRouterWriter{})
	resp, err := logic.Get(&types.AdminPaymentRouterReq{})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if resp.Data.Strategy != "single" {
		t.Fatalf("strategy = %q, want single", resp.Data.Strategy)
	}
}

func TestPaymentRouterUpdateWritesNormalizedProvider(t *testing.T) {
	reader := &fakePaymentRouterReader{detail: paymentRouterDetail(map[string]string{
		"provider": "waffo",
		"strategy": "single",
		"note":     "keep me",
	})}
	writer := &fakePaymentRouterWriter{}
	logic := newPaymentRouterTestLogic(reader, writer)

	resp, err := logic.Update(&types.AdminPaymentRouterUpdateReq{Provider: "  Creem "})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if writer.name != "agents-im-payment-router-uat" {
		t.Fatalf("writer configmap = %q", writer.name)
	}
	if writer.data["provider"] != "creem" || writer.data["strategy"] != "single" {
		t.Fatalf("writer data = %+v", writer.data)
	}
	if _, ok := writer.data["note"]; ok {
		t.Fatalf("Update must only send provider/strategy keys; got %+v", writer.data)
	}
	if resp.Data.Provider != "creem" || !resp.Data.Configured {
		t.Fatalf("unexpected response: %+v", resp.Data)
	}
}

func TestPaymentRouterUpdateRejectsUnknownProviderWithoutWrite(t *testing.T) {
	reader := &fakePaymentRouterReader{detail: paymentRouterDetail(map[string]string{"provider": "creem"})}
	writer := &fakePaymentRouterWriter{}
	logic := newPaymentRouterTestLogic(reader, writer)

	_, err := logic.Update(&types.AdminPaymentRouterUpdateReq{Provider: "stripe"})
	if err == nil {
		t.Fatal("expected an invalid-argument error")
	}
	if apperror.From(err).Code != apperror.CodeInvalidArgument {
		t.Fatalf("code = %s, want INVALID_ARGUMENT", apperror.From(err).Code)
	}
	if writer.data != nil || writer.name != "" {
		t.Fatalf("invalid provider must not write: name=%q data=%+v", writer.name, writer.data)
	}
}

func TestPaymentRouterUpdateRejectsUnsupportedStrategy(t *testing.T) {
	reader := &fakePaymentRouterReader{detail: paymentRouterDetail(map[string]string{
		"provider": "creem",
		"strategy": "country",
	})}
	writer := &fakePaymentRouterWriter{}
	logic := newPaymentRouterTestLogic(reader, writer)

	_, err := logic.Update(&types.AdminPaymentRouterUpdateReq{Provider: "waffo"})
	if err == nil || !strings.Contains(err.Error(), `strategy must be "single"`) {
		t.Fatalf("err = %v", err)
	}
	if writer.data != nil {
		t.Fatalf("unsupported strategy must not write: %+v", writer.data)
	}
}

func TestPaymentRouterGetMapsMissingConfigMapToNotFound(t *testing.T) {
	reader := &fakePaymentRouterReader{err: errors.New("configmap agents-im-payment-router-uat: not found")}
	logic := newPaymentRouterTestLogic(reader, &fakePaymentRouterWriter{})
	_, err := logic.Get(&types.AdminPaymentRouterReq{})
	if err == nil || apperror.From(err).Code != apperror.CodeNotFound {
		t.Fatalf("err = %v, want NOT_FOUND", err)
	}
}

func TestPaymentRouterConfigMapNameDefaultsByEnvironment(t *testing.T) {
	t.Setenv("AGENTS_IM_ENV", "uat")
	uat := &PaymentRouterLogic{ctx: context.Background(), svcCtx: &svc.ServiceContext{}}
	if got := uat.configMapName(); got != "agents-im-payment-router-uat" {
		t.Fatalf("UAT configmap = %q", got)
	}
	t.Setenv("AGENTS_IM_ENV", "production")
	prod := &PaymentRouterLogic{ctx: context.Background(), svcCtx: &svc.ServiceContext{}}
	if got := prod.configMapName(); got != "agents-im-payment-router" {
		t.Fatalf("production configmap = %q", got)
	}
}

func TestPaymentRouterUpdateAcceptsAlipayAndListsAllProviders(t *testing.T) {
	reader := &fakePaymentRouterReader{detail: paymentRouterDetail(map[string]string{
		"provider": "creem", "strategy": "single",
	})}
	writer := &fakePaymentRouterWriter{}
	logic := newPaymentRouterTestLogic(reader, writer)
	resp, err := logic.Update(&types.AdminPaymentRouterUpdateReq{Provider: " Alipay "})
	if err != nil {
		t.Fatalf("Update(alipay): %v", err)
	}
	if writer.data["provider"] != "alipay" || resp.Data.Provider != "alipay" || !resp.Data.Configured {
		t.Fatalf("alipay update = writer=%+v response=%+v", writer.data, resp.Data)
	}
	if len(resp.Data.AvailableProviders) != 3 || resp.Data.AvailableProviders[0] != "creem" ||
		resp.Data.AvailableProviders[1] != "waffo" || resp.Data.AvailableProviders[2] != "alipay" {
		t.Fatalf("available providers = %v", resp.Data.AvailableProviders)
	}
}
