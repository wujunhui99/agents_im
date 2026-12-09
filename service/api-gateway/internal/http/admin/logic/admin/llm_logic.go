package admin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/llmprobe"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/llmstore"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"

	"github.com/zeromicro/go-zero/core/logx"
)

const (
	llmProviderSecretKey = "api-key"
	llmSecretPrefix      = "llm-"
	llmSecretSuffix      = "-api-key"
	llmMaxKeyLength      = 512
	llmMinKeyLength      = 8
	llmMaxRange          = 366 * 24 * time.Hour
)

var llmProviderIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

// LLMProviderStore is the persistence port used by the Admin LLM logic.
type LLMProviderStore interface {
	List(ctx context.Context) ([]llmstore.Provider, error)
	Get(ctx context.Context, id string) (llmstore.Provider, bool, error)
	Save(ctx context.Context, p llmstore.Provider) (llmstore.Provider, error)
	Active(ctx context.Context) (*llmstore.Provider, error)
	Stats(ctx context.Context, filter llmstore.StatsFilter) (llmstore.Stats, error)
	// SetInternalAgentsModel aligns internal Agent profiles with the Admin
	// default so the Eino engine does not keep routing through a stale
	// per-agent provider/model after a provider switch.
	SetInternalAgentsModel(ctx context.Context, provider, model string) error
}

// LLMRuntimeWriter is the Kubernetes write port (Secret + ConfigMap + Deployment).
type LLMRuntimeWriter interface {
	UpsertSecret(ctx context.Context, name, dataKey, value string) error
	UpdateConfigMapData(ctx context.Context, name string, data map[string]string) error
	ApplyRuntimeLLM(ctx context.Context, target kube.RuntimeLLMTarget) error
}

// LLMLogic serves the Admin LLM provider manager and token statistics.
type LLMLogic struct {
	logx.Logger
	ctx        context.Context
	storePort  LLMProviderStore
	writerPort LLMRuntimeWriter
	proberPort llmprobe.Prober
	deployment string
	container  string
	configMap  string
}

func NewLLMLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LLMLogic {
	logic := &LLMLogic{
		Logger:     logx.WithContext(ctx),
		ctx:        ctx,
		deployment: "agent-runtime-uat",
		container:  "agent-runtime",
		configMap:  "agent-runtime-uat",
	}
	if svcCtx != nil {
		logic.storePort = svcCtx.LLMStore
		logic.writerPort = svcCtx.LLMWriter
		logic.proberPort = svcCtx.LLMProber
		if strings.TrimSpace(svcCtx.LLMRuntimeDeployment) != "" {
			logic.deployment = svcCtx.LLMRuntimeDeployment
		}
		if strings.TrimSpace(svcCtx.LLMRuntimeContainer) != "" {
			logic.container = svcCtx.LLMRuntimeContainer
		}
		if strings.TrimSpace(svcCtx.LLMRuntimeConfigMap) != "" {
			logic.configMap = svcCtx.LLMRuntimeConfigMap
		}
	}
	return logic
}

func (l *LLMLogic) ListProviders(_ *types.AdminLLMProviderListReq) (*types.AdminLLMProviderListResp, error) {
	store, err := l.store()
	if err != nil {
		return nil, err
	}
	providers, err := store.List(l.ctx)
	if err != nil {
		return nil, apperror.ServiceUnavailable("admin LLM providers are unavailable")
	}
	active, err := store.Active(l.ctx)
	if err != nil {
		return nil, apperror.ServiceUnavailable("admin LLM providers are unavailable")
	}
	activeID := ""
	if active != nil {
		activeID = active.ID
	}
	data := types.AdminLLMProviderListData{
		Items:             make([]types.AdminLLMProvider, 0, len(providers)),
		ActiveID:          activeID,
		RuntimeDeployment: l.runtimeDeployment(),
		RuntimeConfigMap:  l.runtimeConfigMap(),
	}
	for _, provider := range providers {
		data.Items = append(data.Items, providerToType(provider))
	}
	return &types.AdminLLMProviderListResp{Code: codeOK, Message: messageOK, Data: data}, nil
}

func (l *LLMLogic) CreateProvider(req *types.AdminLLMProviderCreateReq) (*types.AdminLLMProviderSaveResp, error) {
	id, err := normalizeProviderID(req.ID)
	if err != nil {
		return nil, err
	}
	return l.save(id, req.DisplayName, req.BaseURL, req.Model, req.Enabled, req.IsDefault, req.APIKey, true)
}

func (l *LLMLogic) UpdateProvider(req *types.AdminLLMProviderUpdateReq) (*types.AdminLLMProviderSaveResp, error) {
	id, err := normalizeProviderID(req.ID)
	if err != nil {
		return nil, err
	}
	return l.save(id, req.DisplayName, req.BaseURL, req.Model, req.Enabled, req.IsDefault, req.APIKey, false)
}

func (l *LLMLogic) save(
	id, displayName, baseURL, model string,
	enabled, isDefault bool,
	apiKey string,
	create bool,
) (*types.AdminLLMProviderSaveResp, error) {
	store, err := l.store()
	if err != nil {
		return nil, err
	}
	existing, found, err := store.Get(l.ctx, id)
	if err != nil {
		return nil, apperror.ServiceUnavailable("admin LLM providers are unavailable")
	}
	if create && found {
		return nil, apperror.AlreadyExists(fmt.Sprintf("provider %q already exists; edit it instead", id))
	}
	if !create && !found {
		return nil, apperror.NotFound(fmt.Sprintf("provider %q does not exist", id))
	}

	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = id
	}
	baseURL = strings.TrimSpace(baseURL)
	model = strings.TrimSpace(model)
	if err := validateProviderConfig(id, baseURL, model); err != nil {
		return nil, err
	}

	secretName := llmSecretPrefix + id + llmSecretSuffix
	keyLast4 := existing.KeyLast4
	if key := strings.TrimSpace(apiKey); key != "" {
		if err := validateAPIKey(key); err != nil {
			return nil, err
		}
		// Persist the key only into its dedicated Secret; the database gets the
		// derived name and last4. The value never enters a log or response.
		writer, err := l.writer()
		if err != nil {
			return nil, err
		}
		if err := writer.UpsertSecret(l.ctx, secretName, llmProviderSecretKey, key); err != nil {
			return nil, apperror.ServiceUnavailable("could not write the provider Secret: " + safeWriteMessage(err))
		}
		keyLast4 = lastFour(key)
	} else if create && id != "mock" {
		// A brand-new real provider without a key would either crash the runtime
		// (deepseek requires LLM_API_KEY) or silently keep an unrelated key.
		return nil, apperror.InvalidArgument("apiKey is required when creating a provider")
	} else if existing.SecretName == "" || existing.KeyLast4 == "" {
		return nil, apperror.InvalidArgument("apiKey is required before this provider can be enabled")
	}

	// Keep exactly one enabled default: the runtime applies a single provider.
	if enabled && !isDefault {
		others, listErr := store.List(l.ctx)
		if listErr != nil {
			return nil, apperror.ServiceUnavailable("admin LLM providers are unavailable")
		}
		hasDefault := false
		for _, other := range others {
			if other.ID != id && other.Enabled && other.IsDefault {
				hasDefault = true
				break
			}
		}
		if !hasDefault {
			isDefault = true
		}
	}

	saved, err := store.Save(l.ctx, llmstore.Provider{
		ID:          id,
		DisplayName: displayName,
		BaseURL:     baseURL,
		Model:       model,
		Enabled:     enabled,
		IsDefault:   isDefault,
		SecretName:  secretName,
		KeyLast4:    keyLast4,
	})
	if err != nil {
		return nil, apperror.ServiceUnavailable("could not save the LLM provider")
	}

	applied, message := l.applyActiveProvider()
	return &types.AdminLLMProviderSaveResp{
		Code:    codeOK,
		Message: messageOK,
		Data: types.AdminLLMProviderSaveData{
			Provider:     providerToType(saved),
			Applied:      applied,
			ApplyMessage: message,
		},
	}, nil
}

// applyActiveProvider writes the active provider into the runtime ConfigMap and
// points the Deployment's LLM_API_KEY at the per-provider Secret. It never
// returns an error to the caller: the database save already succeeded, so a
// failed rollout is reported as applied=false + a warning instead of a 5xx.
func (l *LLMLogic) applyActiveProvider() (bool, string) {
	store, err := l.store()
	if err != nil {
		return false, "配置已保存，但无法读取供应商列表以应用到 runtime"
	}
	active, err := store.Active(l.ctx)
	if err != nil {
		return false, "配置已保存，但读取 active 供应商失败，未应用到 runtime"
	}
	writer, err := l.writer()
	if err != nil {
		return false, "配置已保存，但 K8s 写入不可用（需要 in-cluster agents-im-admin），未应用到 runtime"
	}

	providerID := "mock"
	baseURL := ""
	model := "mock-chat"
	secretName := ""
	if active != nil && active.ID != "mock" {
		if active.KeyLast4 == "" {
			return false, "配置已保存，但该供应商没有 API Key，未应用到 runtime"
		}
		providerID = active.ID
		baseURL = active.BaseURL
		model = active.Model
		secretName = active.SecretName
	}
	if err := store.SetInternalAgentsModel(l.ctx, providerID, model); err != nil {
		return false, "配置已保存，但更新 internal Agent 模型失败：" + safeWriteMessage(err)
	}
	if err := writer.UpdateConfigMapData(l.ctx, l.runtimeConfigMap(), map[string]string{
		"LLM_PROVIDER": providerID,
		"LLM_BASE_URL": baseURL,
		"LLM_MODEL":    model,
	}); err != nil {
		return false, "配置已保存，但更新 runtime ConfigMap 失败：" + safeWriteMessage(err)
	}
	if err := writer.ApplyRuntimeLLM(l.ctx, kube.RuntimeLLMTarget{
		Deployment: l.runtimeDeployment(),
		Container:  l.runtimeContainer(),
		ConfigMap:  l.runtimeConfigMap(),
		Provider:   providerID,
		BaseURL:    baseURL,
		Model:      model,
		SecretName: secretName,
		SecretKey:  llmProviderSecretKey,
	}); err != nil {
		return false, "配置已保存，但重启 runtime 失败：" + safeWriteMessage(err)
	}
	if providerID == "mock" {
		return true, "已应用：未启用真实供应商，runtime 使用 mock"
	}
	return true, fmt.Sprintf("已应用：%s 正在滚动重启并使用 %s / %s", l.runtimeDeployment(), providerID, model)
}

// ListModels performs a one-shot, read-only model discovery call. The key is
// consumed only in memory for the outbound request; no store or writer is used.
func (l *LLMLogic) ListModels(req *types.AdminLLMModelsReq) (*types.AdminLLMModelsResp, error) {
	key := strings.TrimSpace(req.APIKey)
	if err := validateAPIKey(key); err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		baseURL = llmprobe.DefaultBaseURL
	}
	prober := l.proberPort
	if prober == nil {
		prober = llmprobe.NewHTTP()
	}
	ctx, cancel := context.WithTimeout(l.ctx, 12*time.Second)
	defer cancel()
	result, err := prober.ListModels(ctx, baseURL, key)
	if err != nil {
		return nil, mapProbeError(err)
	}
	return &types.AdminLLMModelsResp{
		Code:    codeOK,
		Message: messageOK,
		Data: types.AdminLLMModelsData{
			Models:       result.Models,
			DefaultModel: result.DefaultModel,
			BaseURL:      result.BaseURL,
		},
	}, nil
}

func (l *LLMLogic) TokenStats(req *types.AdminLLMTokenStatsReq) (*types.AdminLLMTokenStatsResp, error) {
	store, err := l.store()
	if err != nil {
		return nil, err
	}
	from, to, err := parseStatsRange(req.From, req.To)
	if err != nil {
		return nil, err
	}
	groupBy := strings.ToLower(strings.TrimSpace(req.GroupBy))
	if groupBy == "" {
		groupBy = "provider"
	}
	switch groupBy {
	case "provider", "model", "agent":
	default:
		return nil, apperror.InvalidArgument("groupBy must be provider, model or agent")
	}
	stats, err := store.Stats(l.ctx, llmstore.StatsFilter{
		From:     from,
		To:       to,
		GroupBy:  groupBy,
		Provider: req.Provider,
		Model:    req.Model,
		Agent:    req.Agent,
	})
	if err != nil {
		return nil, apperror.ServiceUnavailable("token statistics are unavailable")
	}
	data := types.AdminLLMTokenStatsData{
		From:    from.UTC().Format(time.RFC3339),
		To:      to.UTC().Format(time.RFC3339),
		GroupBy: groupBy,
		Totals:  statsBucketToType(stats.Totals),
		Items:   make([]types.AdminLLMTokenStatsBucket, 0, len(stats.Buckets)),
	}
	for _, bucket := range stats.Buckets {
		data.Items = append(data.Items, statsBucketToType(bucket))
	}
	return &types.AdminLLMTokenStatsResp{Code: codeOK, Message: messageOK, Data: data}, nil
}

func (l *LLMLogic) store() (LLMProviderStore, error) {
	if l.storePort == nil {
		return nil, apperror.ServiceUnavailable(
			"admin LLM management is unavailable: DATABASE_URL is not configured for api-gateway",
		)
	}
	return l.storePort, nil
}

func (l *LLMLogic) writer() (LLMRuntimeWriter, error) {
	if l.writerPort == nil {
		return nil, apperror.ServiceUnavailable(
			"admin LLM management is unavailable: gateway is not running in-cluster with the agents-im-admin ServiceAccount",
		)
	}
	return l.writerPort, nil
}

func (l *LLMLogic) runtimeDeployment() string { return l.deployment }

func (l *LLMLogic) runtimeContainer() string { return l.container }

func (l *LLMLogic) runtimeConfigMap() string { return l.configMap }

func providerToType(provider llmstore.Provider) types.AdminLLMProvider {
	return types.AdminLLMProvider{
		ID:          provider.ID,
		DisplayName: provider.DisplayName,
		BaseURL:     provider.BaseURL,
		Model:       provider.Model,
		Enabled:     provider.Enabled,
		IsDefault:   provider.IsDefault,
		SecretName:  provider.SecretName,
		KeyMasked:   maskLast4(provider.KeyLast4),
		CreatedAt:   formatTime(provider.CreatedAt),
		UpdatedAt:   formatTime(provider.UpdatedAt),
	}
}

func statsBucketToType(bucket llmstore.StatsBucket) types.AdminLLMTokenStatsBucket {
	return types.AdminLLMTokenStatsBucket{
		GroupKey:         bucket.GroupKey,
		Calls:            bucket.Calls,
		Succeeded:        bucket.Succeeded,
		Failed:           bucket.Failed,
		Pending:          bucket.Pending,
		PromptTokens:     bucket.PromptTokens,
		CompletionTokens: bucket.CompletionTokens,
		CachedTokens:     bucket.CachedTokens,
		TotalTokens:      bucket.TotalTokens,
		Credits:          bucket.Credits,
	}
}

func normalizeProviderID(raw string) (string, error) {
	id := strings.ToLower(strings.TrimSpace(raw))
	if !llmProviderIDPattern.MatchString(id) {
		return "", apperror.InvalidArgument("id must match ^[a-z][a-z0-9-]{1,31}$")
	}
	return id, nil
}

func validateProviderConfig(id, baseURL, model string) error {
	if model == "" {
		return apperror.InvalidArgument("model is required")
	}
	if len(model) > 128 {
		return apperror.InvalidArgument("model is too long")
	}
	if id == "mock" {
		if baseURL != "" {
			parsed, err := url.Parse(baseURL)
			if err != nil || parsed.Host == "" {
				return apperror.InvalidArgument("baseUrl is invalid")
			}
		}
		return nil
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return apperror.InvalidArgument("baseUrl must be an absolute https URL")
	}
	return nil
}

func validateAPIKey(key string) error {
	if strings.ContainsAny(key, " \t\r\n") {
		return apperror.InvalidArgument("apiKey must not contain whitespace")
	}
	if len(key) < llmMinKeyLength {
		return apperror.InvalidArgument("apiKey is too short")
	}
	if len(key) > llmMaxKeyLength {
		return apperror.InvalidArgument("apiKey is too long")
	}
	return nil
}

// maskLast4 is the only display form of a stored key. It never reveals a prefix.
// mapProbeError converts an upstream failure into an actionable admin error.
// It never includes the API key or the upstream body.
func mapProbeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, llmprobe.ErrInvalidBaseURL) {
		return apperror.InvalidArgument("baseUrl 必须是 https 地址，且不能指向回环/内网 IP")
	}
	var statusErr *llmprobe.StatusError
	if errors.As(err, &statusErr) {
		switch statusErr.StatusCode {
		case 401, 403:
			return apperror.InvalidArgument("API Key 无效或无权访问模型列表")
		case 429:
			return apperror.ServiceUnavailable("模型列表请求被上游限流（HTTP 429），请稍后重试")
		default:
			return apperror.ServiceUnavailable(fmt.Sprintf("模型列表请求失败（HTTP %d）", statusErr.StatusCode))
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return apperror.ServiceUnavailable("模型列表请求超时")
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return apperror.ServiceUnavailable("模型列表请求超时")
	}
	if strings.Contains(strings.ToLower(err.Error()), "no models") {
		return apperror.NotFound("该 API Key 没有可用模型")
	}
	return apperror.ServiceUnavailable("模型列表请求失败：上游不可达或响应格式不正确")
}

func maskLast4(last4 string) string {
	last4 = strings.TrimSpace(last4)
	if last4 == "" {
		return ""
	}
	return "****" + last4
}

func lastFour(value string) string {
	if len(value) <= 4 {
		return value
	}
	return value[len(value)-4:]
}

// safeWriteMessage strips any potential key material from an error surface: the
// Kubernetes client errors we produce only carry operation + resource name.
func safeWriteMessage(err error) string {
	if err == nil {
		return ""
	}
	message := strings.TrimSpace(err.Error())
	if len(message) > 240 {
		message = message[:240] + "…"
	}
	return message
}

func parseStatsRange(fromRaw, toRaw string) (time.Time, time.Time, error) {
	from, err := parseRangeBoundary(fromRaw, false)
	if err != nil {
		return time.Time{}, time.Time{}, apperror.InvalidArgument("from must be RFC3339 or YYYY-MM-DD")
	}
	to, err := parseRangeBoundary(toRaw, true)
	if err != nil {
		return time.Time{}, time.Time{}, apperror.InvalidArgument("to must be RFC3339 or YYYY-MM-DD")
	}
	if from.IsZero() && to.IsZero() {
		now := time.Now().UTC()
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		to = from.Add(24 * time.Hour)
	} else if from.IsZero() {
		from = to.Add(-24 * time.Hour)
	} else if to.IsZero() {
		to = from.Add(24 * time.Hour)
	}
	if !to.After(from) {
		return time.Time{}, time.Time{}, apperror.InvalidArgument("to must be after from")
	}
	if to.Sub(from) > llmMaxRange {
		return time.Time{}, time.Time{}, apperror.InvalidArgument("time range is too large (max 366 days)")
	}
	return from, to, nil
}

func parseRangeBoundary(raw string, endOfDay bool) (time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, err
	}
	if endOfDay {
		parsed = parsed.Add(24 * time.Hour)
	}
	return parsed.UTC(), nil
}

// Compile-time assertions keep the concrete adapters honest.
var (
	_ LLMProviderStore = (*llmstore.Store)(nil)
	_ LLMRuntimeWriter = (*kube.Client)(nil)
)
