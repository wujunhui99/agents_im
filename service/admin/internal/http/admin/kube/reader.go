// Package kube provides the admin console's read-only view of the agents-im
// namespace ConfigMaps and Secrets.
//
// Security contract:
//   - only the agents-im namespace is ever addressed (no namespace parameter
//     reaches this package from HTTP);
//   - list calls fetch the Kubernetes Table representation with
//     includeObject=Metadata, so Secret data never crosses the wire;
//   - Secret detail drops data/stringData immediately after computing key names
//     and lengths, and never logs or returns a value;
//   - ConfigMap values are returned, except keys whose name matches the
//     sensitive pattern, which are masked.
package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const (
	// Namespace is the only namespace the admin config viewer can read.
	Namespace = "agents-im"

	// ServiceAccountDir is the in-cluster projected ServiceAccount mount.
	ServiceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

	// Mask replaces every hidden Secret value and sensitive ConfigMap value.
	Mask = "••••••••"

	tableAccept = "application/json;as=Table;v=v1;g=meta.k8s.io"
)

var sensitiveKeyPattern = regexp.MustCompile(`(?i)(PASSWORD|SECRET|TOKEN|PRIVATE|KEY)`)

// ConfigMapSummary is one row of the ConfigMap list.
type ConfigMapSummary struct {
	Name      string
	KeyCount  int
	CreatedAt time.Time
}

// ConfigMapEntry is one key/value pair of a ConfigMap detail. Masked entries
// carry Mask as Value; the real value never leaves this package.
type ConfigMapEntry struct {
	Key    string
	Value  string
	Masked bool
	Length int
}

// ConfigMapDetail is the full read-only view of one ConfigMap.
type ConfigMapDetail struct {
	Name      string
	Namespace string
	CreatedAt time.Time
	Entries   []ConfigMapEntry
}

// SecretSummary is one row of the Secret list. It deliberately contains no
// Secret value (or base64-encoded value).
type SecretSummary struct {
	Name      string
	Type      string
	KeyCount  int
	CreatedAt time.Time
}

// SecretKey describes a Secret key without exposing its value.
type SecretKey struct {
	Key    string
	Length int
	Masked string
}

// SecretDetail is the masked read-only view of one Secret.
type SecretDetail struct {
	Name      string
	Namespace string
	Type      string
	CreatedAt time.Time
	Keys      []SecretKey
}

// Reader is the narrow read-only interface used by the admin HTTP handlers.
type Reader interface {
	ListConfigMaps(ctx context.Context) ([]ConfigMapSummary, error)
	GetConfigMap(ctx context.Context, name string) (ConfigMapDetail, error)
	ListSecrets(ctx context.Context) ([]SecretSummary, error)
	GetSecret(ctx context.Context, name string) (SecretDetail, error)
}

// Client is a Kubernetes-backed Reader.
type Client struct {
	client    kubernetes.Interface
	namespace string
}

// NewInClusterReader builds a Reader from the standard in-cluster
// ServiceAccount mount. It only reads local files here: no request is made
// until the first handler call, and a missing mount returns an explicit error
// (never a panic) so local development still starts the gateway.
func NewInClusterReader() (*Client, error) {
	return NewInClusterReaderAt(ServiceAccountDir)
}

// NewInClusterReaderAt is NewInClusterReader with a configurable mount point
// (used by tests).
func NewInClusterReaderAt(dir string) (*Client, error) {
	read := func(name string) ([]byte, error) {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("read in-cluster ServiceAccount file %s: %w", name, err)
		}
		return data, nil
	}

	token, err := read("token")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(token)) == "" {
		return nil, fmt.Errorf("in-cluster ServiceAccount token is empty")
	}
	ca, err := read("ca.crt")
	if err != nil {
		return nil, err
	}
	if len(ca) == 0 {
		return nil, fmt.Errorf("in-cluster ServiceAccount CA bundle is empty")
	}
	namespace, err := read("namespace")
	if err != nil {
		return nil, err
	}
	mountedNamespace := strings.TrimSpace(string(namespace))
	if mountedNamespace != Namespace {
		return nil, fmt.Errorf("admin config viewer is restricted to namespace %q, mounted namespace is %q", Namespace, mountedNamespace)
	}

	return NewForConfig(&rest.Config{
		Host:            "https://kubernetes.default.svc",
		BearerToken:     strings.TrimSpace(string(token)),
		TLSClientConfig: rest.TLSClientConfig{CAData: ca},
	})
}

// NewForConfig builds a Reader from an explicit rest.Config. Tests use this to
// point the Kubernetes client at an httptest server.
func NewForConfig(config *rest.Config) (*Client, error) {
	if config == nil {
		return nil, fmt.Errorf("kubernetes rest config is required")
	}
	cfg := rest.CopyConfig(config)
	if cfg.Timeout == 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "agents-im-admin-config-viewer"
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("build kubernetes client: %w", err)
	}
	return &Client{client: client, namespace: Namespace}, nil
}

// ListConfigMaps returns name/key-count/created-at for every ConfigMap in
// agents-im. The Table representation is requested with metadata-only objects,
// so values are not transferred.
func (c *Client) ListConfigMaps(ctx context.Context) ([]ConfigMapSummary, error) {
	table, err := c.listTable(ctx, "configmaps")
	if err != nil {
		return nil, err
	}
	nameColumn := columnIndex(table, "Name")
	dataColumn := columnIndex(table, "Data")
	if nameColumn < 0 || dataColumn < 0 {
		return nil, fmt.Errorf("unexpected Kubernetes table for configmaps")
	}

	items := make([]ConfigMapSummary, 0, len(table.Rows))
	for _, row := range table.Rows {
		name, ok := stringCell(row, nameColumn)
		if !ok {
			continue
		}
		items = append(items, ConfigMapSummary{
			Name:      name,
			KeyCount:  intCell(row, dataColumn),
			CreatedAt: rowCreationTime(row),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

// GetConfigMap returns every ConfigMap key. Sensitive key names are masked.
func (c *Client) GetConfigMap(ctx context.Context, name string) (ConfigMapDetail, error) {
	configMap, err := c.client.CoreV1().ConfigMaps(c.namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ConfigMapDetail{}, mapAPIError("configmap", name, err)
	}

	entries := make([]ConfigMapEntry, 0, len(configMap.Data)+len(configMap.BinaryData))
	for key, value := range configMap.Data {
		entry := ConfigMapEntry{Key: key, Value: value, Length: len(value)}
		if sensitiveKeyPattern.MatchString(key) {
			entry.Value = Mask
			entry.Masked = true
		}
		entries = append(entries, entry)
	}
	for key, value := range configMap.BinaryData {
		if _, exists := configMap.Data[key]; exists {
			continue
		}
		entries = append(entries, ConfigMapEntry{
			Key:    key,
			Value:  Mask,
			Masked: true,
			Length: len(value),
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })

	return ConfigMapDetail{
		Name:      configMap.Name,
		Namespace: configMap.Namespace,
		CreatedAt: configMap.CreationTimestamp.Time,
		Entries:   entries,
	}, nil
}

// ListSecrets returns name/type/key-count/created-at. It requests the Table
// representation with includeObject=Metadata; Secret data is never transferred
// to this process.
func (c *Client) ListSecrets(ctx context.Context) ([]SecretSummary, error) {
	table, err := c.listTable(ctx, "secrets")
	if err != nil {
		return nil, err
	}
	nameColumn := columnIndex(table, "Name")
	typeColumn := columnIndex(table, "Type")
	dataColumn := columnIndex(table, "Data")
	if nameColumn < 0 || typeColumn < 0 || dataColumn < 0 {
		return nil, fmt.Errorf("unexpected Kubernetes table for secrets")
	}

	items := make([]SecretSummary, 0, len(table.Rows))
	for _, row := range table.Rows {
		name, ok := stringCell(row, nameColumn)
		if !ok {
			continue
		}
		secretType, _ := stringCell(row, typeColumn)
		items = append(items, SecretSummary{
			Name:      name,
			Type:      secretType,
			KeyCount:  intCell(row, dataColumn),
			CreatedAt: rowCreationTime(row),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

// GetSecret reads a Secret only to compute key lengths, then discards its data
// and stringData before returning. No value is logged or returned.
func (c *Client) GetSecret(ctx context.Context, name string) (SecretDetail, error) {
	secret, err := c.client.CoreV1().Secrets(c.namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return SecretDetail{}, mapAPIError("secret", name, err)
	}

	keys := make([]SecretKey, 0, len(secret.Data)+len(secret.StringData))
	lengths := make(map[string]int, len(secret.Data)+len(secret.StringData))
	for key, value := range secret.Data {
		lengths[key] = len(value)
	}
	for key, value := range secret.StringData {
		if _, exists := lengths[key]; exists {
			continue
		}
		lengths[key] = len(value)
	}
	// Drop the values as soon as the lengths are known.
	secret.Data = nil
	secret.StringData = nil

	for key, length := range lengths {
		keys = append(keys, SecretKey{Key: key, Length: length, Masked: Mask})
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Key < keys[j].Key })

	return SecretDetail{
		Name:      secret.Name,
		Namespace: secret.Namespace,
		Type:      string(secret.Type),
		CreatedAt: secret.CreationTimestamp.Time,
		Keys:      keys,
	}, nil
}

func (c *Client) listTable(ctx context.Context, resource string) (*metav1.Table, error) {
	raw, err := c.client.CoreV1().RESTClient().Get().
		Namespace(c.namespace).
		Resource(resource).
		SetHeader("Accept", tableAccept).
		// Metadata keeps the creationTimestamp available without transferring
		// the object body (for Secrets that body would contain data).
		Param("includeObject", string(metav1.IncludeMetadata)).
		Do(ctx).
		Raw()
	if err != nil {
		return nil, mapAPIError(resource, "", err)
	}
	var table metav1.Table
	if err := json.Unmarshal(raw, &table); err != nil {
		return nil, fmt.Errorf("decode Kubernetes table for %s: %w", resource, err)
	}
	return &table, nil
}

func columnIndex(table *metav1.Table, name string) int {
	for i, column := range table.ColumnDefinitions {
		if column.Name == name {
			return i
		}
	}
	return -1
}

func stringCell(row metav1.TableRow, index int) (string, bool) {
	if index < 0 || index >= len(row.Cells) {
		return "", false
	}
	value, ok := row.Cells[index].(string)
	if !ok {
		return "", false
	}
	return value, true
}

func intCell(row metav1.TableRow, index int) int {
	if index < 0 || index >= len(row.Cells) {
		return 0
	}
	switch value := row.Cells[index].(type) {
	case int64:
		return int(value)
	case int:
		return value
	case float64:
		return int(value)
	case json.Number:
		parsed, err := value.Int64()
		if err != nil {
			return 0
		}
		return int(parsed)
	default:
		return 0
	}
}

func rowCreationTime(row metav1.TableRow) time.Time {
	if len(row.Object.Raw) == 0 {
		return time.Time{}
	}
	var metadata metav1.PartialObjectMetadata
	if err := json.Unmarshal(row.Object.Raw, &metadata); err != nil {
		return time.Time{}
	}
	return metadata.CreationTimestamp.Time
}

// mapAPIError converts a Kubernetes error into a safe application error. The
// upstream response body is deliberately not returned: it may contain object
// data for a Secret.
func mapAPIError(resource, name string, err error) error {
	switch {
	case apierrors.IsNotFound(err):
		if name == "" {
			return fmt.Errorf("kubernetes %s resource not found", resource)
		}
		return fmt.Errorf("%s %q not found", resource, name)
	case apierrors.IsForbidden(err):
		return fmt.Errorf("kubernetes API denied %s access", resource)
	case apierrors.IsUnauthorized(err):
		return fmt.Errorf("kubernetes API rejected the ServiceAccount credentials")
	default:
		if name == "" {
			return fmt.Errorf("kubernetes API request for %s failed", resource)
		}
		return fmt.Errorf("kubernetes API request for %s %q failed", resource, name)
	}
}

// IsSensitiveKey reports whether a ConfigMap key must be masked.
func IsSensitiveKey(key string) bool { return sensitiveKeyPattern.MatchString(key) }
