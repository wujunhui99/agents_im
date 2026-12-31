// Hand-written HTTP contract for the read-only admin config viewer. Kept out of
// the goctl-generated types.go so a future regeneration cannot drop these types.

package types

type AdminConfigMapListReq struct{}

// AdminConfigMapSummary is one ConfigMap list row. ConfigMap values are only
// returned by the detail endpoint.
type AdminConfigMapSummary struct {
	Name      string `json:"name"`
	KeyCount  int    `json:"key_count"`
	CreatedAt string `json:"created_at"`
}

type AdminConfigMapListData struct {
	Items []AdminConfigMapSummary `json:"items"`
}

type AdminConfigMapListResp struct {
	Code    string                 `json:"code"`
	Message string                 `json:"message"`
	Data    AdminConfigMapListData `json:"data"`
}

type AdminConfigMapReq struct {
	Name string `path:"name"`
}

// AdminConfigMapKey is one ConfigMap key/value pair. Sensitive keys are masked
// and marked masked=true; the value is then the mask, never the real value.
type AdminConfigMapKey struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Masked bool   `json:"masked"`
	Length int    `json:"length"`
}

// AdminConfigMapDetail is the detail payload for one ConfigMap.
type AdminConfigMapDetail struct {
	Name      string              `json:"name"`
	Namespace string              `json:"namespace"`
	CreatedAt string              `json:"created_at"`
	Data      []AdminConfigMapKey `json:"data"`
}

type AdminConfigMapDetailResp struct {
	Code    string               `json:"code"`
	Message string               `json:"message"`
	Data    AdminConfigMapDetail `json:"data"`
}

// AdminSecretSummary is one Secret list row; it contains no value material.
type AdminSecretSummary struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	KeyCount  int    `json:"key_count"`
	CreatedAt string `json:"created_at"`
}

type AdminSecretListReq struct{}

type AdminSecretListData struct {
	Items []AdminSecretSummary `json:"items"`
}

type AdminSecretListResp struct {
	Code    string              `json:"code"`
	Message string              `json:"message"`
	Data    AdminSecretListData `json:"data"`
}

type AdminSecretReq struct {
	Name string `path:"name"`
}

// AdminSecretKey is a key name, its byte length, and a fixed mask. No Secret
// value (or base64 of one) is ever part of this type.
type AdminSecretKey struct {
	Key    string `json:"key"`
	Length int    `json:"length"`
	Masked string `json:"masked"`
}

// AdminSecretDetail is the masked detail payload for one Secret.
type AdminSecretDetail struct {
	Name      string           `json:"name"`
	Namespace string           `json:"namespace"`
	Type      string           `json:"type"`
	CreatedAt string           `json:"created_at"`
	Keys      []AdminSecretKey `json:"keys"`
}

type AdminSecretDetailResp struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Data    AdminSecretDetail `json:"data"`
}
