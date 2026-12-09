// Hand-written HTTP contract for the Admin LLM manager and token statistics.
// Kept out of the goctl-generated types.go so regeneration cannot drop it.
//
// No type in this file contains an API key, a key prefix or an encrypted key.
// Provider rows only expose keyMasked, derived from the persisted last4.
package types

// AdminLLMProvider is the admin-visible provider row.
type AdminLLMProvider struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	BaseURL     string `json:"baseUrl"`
	Model       string `json:"model"`
	Enabled     bool   `json:"enabled"`
	IsDefault   bool   `json:"isDefault"`
	// SecretName is the per-provider Kubernetes Secret name (metadata only).
	SecretName string `json:"secretName"`
	// KeyMasked is "****" + last4 when a key exists, otherwise "".
	KeyMasked string `json:"keyMasked"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// AdminLLMProviderListReq is the list request (no parameters).
type AdminLLMProviderListReq struct{}

type AdminLLMProviderListData struct {
	Items []AdminLLMProvider `json:"items"`
	// ActiveID is the provider currently applied to the runtime ("" = mock).
	ActiveID string `json:"activeId"`
	// RuntimeTarget tells the UI which workload a save rolls.
	RuntimeDeployment string `json:"runtimeDeployment"`
	RuntimeConfigMap  string `json:"runtimeConfigMap"`
}

type AdminLLMProviderListResp struct {
	Code    string                   `json:"code"`
	Message string                   `json:"message"`
	Data    AdminLLMProviderListData `json:"data"`
}

// AdminLLMProviderCreateReq is the POST body. apiKey is write-only: an empty
// value is rejected for a new provider.
type AdminLLMProviderCreateReq struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName,optional"`
	BaseURL     string `json:"baseUrl"`
	Model       string `json:"model"`
	Enabled     bool   `json:"enabled"`
	IsDefault   bool   `json:"isDefault"`
	APIKey      string `json:"apiKey,optional"`
}

// AdminLLMProviderUpdateReq is the PUT body. An empty apiKey means "keep the
// existing key"; it is never echoed back.
type AdminLLMProviderUpdateReq struct {
	ID          string `path:"id"`
	DisplayName string `json:"displayName,optional"`
	BaseURL     string `json:"baseUrl"`
	Model       string `json:"model"`
	Enabled     bool   `json:"enabled"`
	IsDefault   bool   `json:"isDefault"`
	APIKey      string `json:"apiKey,optional"`
}

type AdminLLMProviderSaveData struct {
	Provider AdminLLMProvider `json:"provider"`
	// Applied reports whether the runtime ConfigMap/Deployment were updated.
	Applied bool `json:"applied"`
	// ApplyMessage is a human-readable outcome ("已应用…" or a warning).
	ApplyMessage string `json:"applyMessage"`
}

type AdminLLMProviderSaveResp struct {
	Code    string                   `json:"code"`
	Message string                   `json:"message"`
	Data    AdminLLMProviderSaveData `json:"data"`
}

// AdminLLMTokenStatsReq is the GET query. from/to accept RFC3339 or YYYY-MM-DD
// (date-only is interpreted as UTC midnight; the UI sends explicit RFC3339).
type AdminLLMTokenStatsReq struct {
	From     string `form:"from,optional"`
	To       string `form:"to,optional"`
	GroupBy  string `form:"groupBy,optional"`
	Provider string `form:"provider,optional"`
	Model    string `form:"model,optional"`
	Agent    string `form:"agent,optional"`
}

// AdminLLMTokenStatsBucket is one provider/model/agent row (or totals).
type AdminLLMTokenStatsBucket struct {
	GroupKey         string `json:"groupKey"`
	Calls            int64  `json:"calls"`
	Succeeded        int64  `json:"succeeded"`
	Failed           int64  `json:"failed"`
	Pending          int64  `json:"pending"`
	PromptTokens     int64  `json:"promptTokens"`
	CompletionTokens int64  `json:"completionTokens"`
	CachedTokens     int64  `json:"cachedTokens"`
	TotalTokens      int64  `json:"totalTokens"`
	Credits          string `json:"credits"`
}

type AdminLLMTokenStatsData struct {
	From    string                     `json:"from"`
	To      string                     `json:"to"`
	GroupBy string                     `json:"groupBy"`
	Totals  AdminLLMTokenStatsBucket   `json:"totals"`
	Items   []AdminLLMTokenStatsBucket `json:"items"`
}

type AdminLLMTokenStatsResp struct {
	Code    string                 `json:"code"`
	Message string                 `json:"message"`
	Data    AdminLLMTokenStatsData `json:"data"`
}

// AdminLLMModelsReq is the read-only model discovery request. apiKey is used
// only in memory for the outbound Bearer header; it is never stored or echoed.
type AdminLLMModelsReq struct {
	APIKey string `json:"apiKey"`
	// BaseURL is optional; empty means https://api.deepseek.com.
	BaseURL string `json:"baseUrl,optional"`
}

type AdminLLMModelsData struct {
	Models       []string `json:"models"`
	DefaultModel string   `json:"defaultModel"`
	BaseURL      string   `json:"baseUrl"`
}

type AdminLLMModelsResp struct {
	Code    string             `json:"code"`
	Message string             `json:"message"`
	Data    AdminLLMModelsData `json:"data"`
}
