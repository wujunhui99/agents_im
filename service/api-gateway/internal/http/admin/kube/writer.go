package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// Writer is the narrow write surface used by the Admin LLM manager. It can only
// write the per-provider Secret (data key is always "api-key"), merge the
// runtime ConfigMap and restart the runtime Deployment. There is deliberately no
// delete operation.
type Writer interface {
	UpsertSecret(ctx context.Context, name, dataKey, value string) error
	UpdateConfigMapData(ctx context.Context, name string, data map[string]string) error
	ApplyRuntimeLLM(ctx context.Context, target RuntimeLLMTarget) error
}

// RuntimeLLMTarget describes exactly one runtime Deployment/ConfigMap to apply.
// Names come from the gateway's configuration (defaults are UAT-only), never
// from an HTTP parameter.
type RuntimeLLMTarget struct {
	Deployment  string
	Container   string
	ConfigMap   string
	Provider    string
	BaseURL     string
	Model       string
	SecretName  string
	SecretKey   string
	RestartedAt time.Time
}

// UpsertSecret creates or updates one Secret key. The value is written to the
// API server exactly once and is never logged or returned.
func (c *Client) UpsertSecret(ctx context.Context, name, dataKey, value string) error {
	name = strings.TrimSpace(name)
	dataKey = strings.TrimSpace(dataKey)
	if name == "" || dataKey == "" {
		return fmt.Errorf("secret name and data key are required")
	}
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("secret value is empty")
	}
	secrets := c.client.CoreV1().Secrets(c.namespace)
	existing, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = secrets.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: c.namespace,
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{dataKey: []byte(value)},
		}, metav1.CreateOptions{})
		if err != nil {
			return mapWriteError("create secret", name, err)
		}
		return nil
	}
	if err != nil {
		return mapWriteError("read secret", name, err)
	}
	if existing.Data == nil {
		existing.Data = map[string][]byte{}
	}
	existing.Data[dataKey] = []byte(value)
	if _, err := secrets.Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
		return mapWriteError("update secret", name, err)
	}
	return nil
}

// UpdateConfigMapData merges the given keys into one ConfigMap, preserving every
// other key. Only the runtime ConfigMap name configured by the gateway is ever
// addressed.
func (c *Client) UpdateConfigMapData(ctx context.Context, name string, data map[string]string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("configmap name is required")
	}
	configMaps := c.client.CoreV1().ConfigMaps(c.namespace)
	existing, err := configMaps.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return mapWriteError("read configmap", name, err)
	}
	if existing.Data == nil {
		existing.Data = map[string]string{}
	}
	for key, value := range data {
		existing.Data[key] = value
	}
	if _, err := configMaps.Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
		return mapWriteError("update configmap", name, err)
	}
	return nil
}

// ApplyRuntimeLLM sets the runtime LLM env (the API key comes from the
// per-provider Secret) and triggers a rolling restart by changing the pod
// template annotation. A strategic merge patch replaces env entries by name, so
// repeated saves do not duplicate LLM_API_KEY.
func (c *Client) ApplyRuntimeLLM(ctx context.Context, target RuntimeLLMTarget) error {
	deployment := strings.TrimSpace(target.Deployment)
	container := strings.TrimSpace(target.Container)
	if deployment == "" || container == "" {
		return fmt.Errorf("runtime deployment and container are required")
	}
	apiKeyEnv := map[string]any{"name": "LLM_API_KEY"}
	if strings.TrimSpace(target.SecretName) != "" {
		secretName := strings.TrimSpace(target.SecretName)
		dataKey := strings.TrimSpace(target.SecretKey)
		if dataKey == "" {
			dataKey = "api-key"
		}
		apiKeyEnv["valueFrom"] = map[string]any{
			"secretKeyRef": map[string]any{
				"name":     secretName,
				"key":      dataKey,
				"optional": true,
			},
		}
		// A strategic merge keeps unspecified map fields. Clear a previous
		// literal `value` so the EnvVar never carries both value and valueFrom.
		apiKeyEnv["value"] = nil
	} else {
		// No real provider: override any envFrom-injected key with an empty value
		// so a leftover shared-secret LLM_API_KEY cannot be used implicitly.
		apiKeyEnv["value"] = ""
		// Conversely, clear a previous valueFrom before switching back to mock.
		apiKeyEnv["valueFrom"] = nil
	}
	restartedAt := target.RestartedAt
	if restartedAt.IsZero() {
		restartedAt = time.Now()
	}
	patch := map[string]any{
		"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{
					"annotations": map[string]string{
						"kubectl.kubernetes.io/restartedAt": restartedAt.UTC().Format(time.RFC3339Nano),
					},
				},
				"spec": map[string]any{
					"containers": []any{
						map[string]any{
							"name": container,
							"env":  []any{apiKeyEnv},
						},
					},
				},
			},
		},
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("encode runtime patch: %w", err)
	}
	if _, err := c.client.AppsV1().Deployments(c.namespace).Patch(
		ctx, deployment, k8stypes.StrategicMergePatchType, raw, metav1.PatchOptions{},
	); err != nil {
		return mapWriteError("patch deployment", deployment, err)
	}
	return nil
}

// mapWriteError keeps Kubernetes error text (which never contains Secret data)
// but adds the operation for actionable admin UI errors.
func mapWriteError(operation, name string, err error) error {
	switch {
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%s %q: not found", operation, name)
	case apierrors.IsForbidden(err):
		return fmt.Errorf("%s %q: forbidden (check the agents-im-admin RBAC)", operation, name)
	default:
		return fmt.Errorf("%s %q: %v", operation, name, err)
	}
}
