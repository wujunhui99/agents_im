package admin

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/llmprobe"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/llmstore"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
)

type fakeLLMStore struct {
	providers map[string]llmstore.Provider
	stats     llmstore.Stats
	err       error
}

func newFakeLLMStore() *fakeLLMStore {
	return &fakeLLMStore{providers: map[string]llmstore.Provider{}}
}

func (f *fakeLLMStore) List(context.Context) ([]llmstore.Provider, error) {
	out := make([]llmstore.Provider, 0, len(f.providers))
	for _, provider := range f.providers {
		out = append(out, provider)
	}
	return out, f.err
}

func (f *fakeLLMStore) Get(_ context.Context, id string) (llmstore.Provider, bool, error) {
	provider, ok := f.providers[id]
	return provider, ok, f.err
}

func (f *fakeLLMStore) Save(_ context.Context, p llmstore.Provider) (llmstore.Provider, error) {
	if f.err != nil {
		return llmstore.Provider{}, f.err
	}
	if p.IsDefault {
		for id, other := range f.providers {
			if id != p.ID {
				other.IsDefault = false
				f.providers[id] = other
			}
		}
	}
	f.providers[p.ID] = p
	return p, nil
}

func (f *fakeLLMStore) Active(context.Context) (*llmstore.Provider, error) {
	var best *llmstore.Provider
	for _, provider := range f.providers {
		if !provider.Enabled {
			continue
		}
		candidate := provider
		if best == nil || (candidate.IsDefault && !best.IsDefault) {
			best = &candidate
		}
	}
	return best, f.err
}

func (f *fakeLLMStore) Stats(_ context.Context, filter llmstore.StatsFilter) (llmstore.Stats, error) {
	return f.stats, f.err
}

func (f *fakeLLMStore) SetInternalAgentsModel(context.Context, string, string) error {
	return f.err
}

type fakeLLMWriter struct {
	secrets   map[string]string
	configMap map[string]string
	target    kube.RuntimeLLMTarget
	err       error
}

func newFakeLLMWriter() *fakeLLMWriter {
	return &fakeLLMWriter{secrets: map[string]string{}}
}

func (f *fakeLLMWriter) UpsertSecret(_ context.Context, name, dataKey, value string) error {
	if f.err != nil {
		return f.err
	}
	f.secrets[name+"/"+dataKey] = value
	return nil
}

func (f *fakeLLMWriter) UpdateConfigMapData(_ context.Context, _ string, data map[string]string) error {
	if f.err != nil {
		return f.err
	}
	f.configMap = data
	return nil
}

func (f *fakeLLMWriter) ApplyRuntimeLLM(_ context.Context, target kube.RuntimeLLMTarget) error {
	if f.err != nil {
		return f.err
	}
	f.target = target
	return nil
}

type fakeLLMProber struct {
	result llmprobe.Result
	err    error
	key    string
	base   string
}

func (f *fakeLLMProber) ListModels(_ context.Context, baseURL, apiKey string) (llmprobe.Result, error) {
	f.base = baseURL
	f.key = apiKey
	return f.result, f.err
}

func newTestLLMLogic(store *fakeLLMStore, writer *fakeLLMWriter) *LLMLogic {
	return &LLMLogic{
		ctx:        context.Background(),
		storePort:  store,
		writerPort: writer,
		deployment: "agent-runtime-uat",
		container:  "agent-runtime",
		configMap:  "agent-runtime-uat",
	}
}

func TestListModelsReturnsProviderModelsAndNeverEchoesKey(t *testing.T) {
	prober := &fakeLLMProber{result: llmprobe.Result{
		Models:       []string{"deepseek-chat", "deepseek-reasoner"},
		DefaultModel: "deepseek-chat",
		BaseURL:      llmprobe.DefaultBaseURL,
	}}
	logic := newTestLLMLogic(newFakeLLMStore(), newFakeLLMWriter())
	logic.proberPort = prober

	resp, err := logic.ListModels(&types.AdminLLMModelsReq{APIKey: "sk-test-key"})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if prober.key != "sk-test-key" || prober.base != llmprobe.DefaultBaseURL {
		t.Fatalf("probe args key=%q base=%q", prober.key, prober.base)
	}
	if len(resp.Data.Models) != 2 || resp.Data.DefaultModel != "deepseek-chat" {
		t.Fatalf("data = %+v", resp.Data)
	}
	if strings.Contains(resp.Data.DefaultModel, "sk-") {
		t.Fatal("response must not echo the key")
	}
}

func TestListModelsMapsUnauthorizedAndRejectsEmptyKey(t *testing.T) {
	logic := newTestLLMLogic(newFakeLLMStore(), newFakeLLMWriter())
	if _, err := logic.ListModels(&types.AdminLLMModelsReq{APIKey: ""}); apperror.From(err).Code != apperror.CodeInvalidArgument {
		t.Fatalf("empty key err = %v", err)
	}
	logic.proberPort = &fakeLLMProber{err: &llmprobe.StatusError{StatusCode: 401}}
	_, err := logic.ListModels(&types.AdminLLMModelsReq{APIKey: "sk-test-key"})
	if err == nil || strings.Contains(err.Error(), "sk-test-key") {
		t.Fatalf("unauthorized err = %v", err)
	}
	if apperror.From(err).Code != apperror.CodeInvalidArgument {
		t.Fatalf("code = %v, want INVALID_ARGUMENT", apperror.From(err).Code)
	}
}

func TestCreateLLMProviderKeepsKeyOutOfResponseAndMetadata(t *testing.T) {
	const key = "sk-very-secret-abcd"
	store := newFakeLLMStore()
	writer := newFakeLLMWriter()
	logic := newTestLLMLogic(store, writer)

	resp, err := logic.CreateProvider(&types.AdminLLMProviderCreateReq{
		ID:          "deepseek",
		DisplayName: "DeepSeek",
		BaseURL:     "https://api.deepseek.com",
		Model:       "deepseek-chat",
		Enabled:     true,
		IsDefault:   true,
		APIKey:      key,
	})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	if got := writer.secrets["llm-deepseek-api-key/api-key"]; got != key {
		t.Fatalf("secret value = %q, want the provided key", got)
	}
	saved := store.providers["deepseek"]
	if saved.SecretName != "llm-deepseek-api-key" || saved.KeyLast4 != "abcd" {
		t.Fatalf("saved metadata = %+v", saved)
	}
	if strings.Contains(saved.KeyLast4, "sk-") {
		t.Fatal("key_last4 must contain only the suffix")
	}
	if resp.Data.Provider.KeyMasked != "****abcd" {
		t.Fatalf("keyMasked = %q", resp.Data.Provider.KeyMasked)
	}
	if !resp.Data.Applied {
		t.Fatalf("provider should be applied: %+v", resp.Data)
	}
	if writer.target.SecretName != "llm-deepseek-api-key" || writer.target.Provider != "deepseek" {
		t.Fatalf("runtime target = %+v", writer.target)
	}
	if writer.configMap["LLM_PROVIDER"] != "deepseek" || writer.configMap["LLM_MODEL"] != "deepseek-chat" {
		t.Fatalf("configmap patch = %+v", writer.configMap)
	}
}

func TestUpdateLLMProviderWithEmptyKeyPreservesLast4(t *testing.T) {
	store := newFakeLLMStore()
	store.providers["deepseek"] = llmstore.Provider{
		ID: "deepseek", DisplayName: "DeepSeek", BaseURL: "https://api.deepseek.com",
		Model: "deepseek-chat", Enabled: true, IsDefault: true,
		SecretName: "llm-deepseek-api-key", KeyLast4: "wxyz",
	}
	writer := newFakeLLMWriter()
	logic := newTestLLMLogic(store, writer)

	resp, err := logic.UpdateProvider(&types.AdminLLMProviderUpdateReq{
		ID: "deepseek", DisplayName: "DeepSeek", BaseURL: "https://api.deepseek.com",
		Model: "deepseek-reasoner", Enabled: true, IsDefault: true, APIKey: "",
	})
	if err != nil {
		t.Fatalf("UpdateProvider: %v", err)
	}
	if len(writer.secrets) != 0 {
		t.Fatal("empty apiKey must not rewrite the Secret")
	}
	if store.providers["deepseek"].KeyLast4 != "wxyz" || resp.Data.Provider.KeyMasked != "****wxyz" {
		t.Fatalf("last4 not preserved: %+v", store.providers["deepseek"])
	}
}

func TestCreateLLMProviderRejectsInvalidConfig(t *testing.T) {
	logic := newTestLLMLogic(newFakeLLMStore(), newFakeLLMWriter())
	if _, err := logic.CreateProvider(&types.AdminLLMProviderCreateReq{
		ID: "deepseek", BaseURL: "http://api.deepseek.com", Model: "deepseek-chat", Enabled: true, APIKey: "sk-12345678",
	}); err == nil {
		t.Fatal("http baseUrl must be rejected")
	}
	if _, err := logic.CreateProvider(&types.AdminLLMProviderCreateReq{
		ID: "DeepSeek!", BaseURL: "https://api.deepseek.com", Model: "deepseek-chat", Enabled: true, APIKey: "sk-12345678",
	}); err == nil {
		t.Fatal("invalid provider id must be rejected")
	}
	if _, err := logic.CreateProvider(&types.AdminLLMProviderCreateReq{
		ID: "openai", BaseURL: "https://api.openai.com", Model: "gpt-4o-mini", Enabled: true,
	}); err == nil {
		t.Fatal("a new provider without an apiKey must be rejected")
	}
}

func TestTokenStatsValidatesGroupByAndReturnsEmptyState(t *testing.T) {
	store := newFakeLLMStore()
	logic := newTestLLMLogic(store, newFakeLLMWriter())
	if _, err := logic.TokenStats(&types.AdminLLMTokenStatsReq{GroupBy: "password"}); err == nil {
		t.Fatal("unsupported groupBy must be rejected")
	}
	resp, err := logic.TokenStats(&types.AdminLLMTokenStatsReq{GroupBy: "agent", From: "2026-12-01", To: "2026-12-01"})
	if err != nil {
		t.Fatalf("TokenStats: %v", err)
	}
	if resp.Data.Items == nil || len(resp.Data.Items) != 0 {
		t.Fatalf("empty stats must return an empty slice, got %+v", resp.Data.Items)
	}
}

func TestParseStatsRangeDateOnlyIsInclusive(t *testing.T) {
	from, to, err := parseStatsRange("2026-12-01", "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if to.Sub(from) != 24*time.Hour {
		t.Fatalf("same date range = %v, want 24h", to.Sub(from))
	}
	if _, _, err := parseStatsRange("2026-12-02", "2026-12-01"); err == nil {
		t.Fatal("inverted range must be rejected")
	}
}

func TestMaskLast4NeverIncludesPrefix(t *testing.T) {
	if maskLast4("") != "" {
		t.Fatal("empty last4 must render empty")
	}
	if maskLast4("abcd") != "****abcd" {
		t.Fatalf("mask = %q", maskLast4("abcd"))
	}
}
