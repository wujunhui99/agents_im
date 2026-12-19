// Hand-written HTTP contract for the Admin payment router control.
//
// The router ConfigMap contains only non-secret routing settings (provider,
// strategy). No API key, webhook secret or other credential is ever returned.
package types

// AdminPaymentRouterReq is the GET request (no parameters).
type AdminPaymentRouterReq struct{}

// AdminPaymentRouterUpdateReq is the PUT body. Only "creem", "waffo" and
// "alipay" are accepted; anything else fails validation without touching the ConfigMap.
type AdminPaymentRouterUpdateReq struct {
	Provider string `json:"provider"`
}

type AdminPaymentRouterData struct {
	Provider  string `json:"provider"`
	Strategy  string `json:"strategy"`
	ConfigMap string `json:"configMap"`
	// Configured is false when the ConfigMap exists but has no provider value.
	Configured bool `json:"configured"`
	// AvailableProviders lists the providers the switch accepts.
	AvailableProviders []string `json:"availableProviders"`
}

type AdminPaymentRouterResp struct {
	Code    string                 `json:"code"`
	Message string                 `json:"message"`
	Data    AdminPaymentRouterData `json:"data"`
}
