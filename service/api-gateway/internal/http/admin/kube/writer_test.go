package kube

import (
	"context"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func newWriterClient(objects ...runtime.Object) (*Client, *fake.Clientset) {
	client := fake.NewSimpleClientset()
	for _, object := range objects {
		_ = client.Tracker().Add(object)
	}
	return &Client{client: client, namespace: Namespace}, client
}

func TestUpsertSecretCreatesAndUpdatesOnlyTheGivenKey(t *testing.T) {
	ctx := context.Background()
	writer, clients := newWriterClient()

	if err := writer.UpsertSecret(ctx, "llm-deepseek-api-key", "api-key", "sk-secret-abcd"); err != nil {
		t.Fatalf("create secret: %v", err)
	}
	secret, err := clients.CoreV1().Secrets(Namespace).Get(ctx, "llm-deepseek-api-key", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(secret.Data["api-key"]) != "sk-secret-abcd" {
		t.Fatalf("secret data = %q", secret.Data["api-key"])
	}

	if err := writer.UpsertSecret(ctx, "llm-deepseek-api-key", "api-key", "sk-rotated-wxyz"); err != nil {
		t.Fatalf("update secret: %v", err)
	}
	secret, err = clients.CoreV1().Secrets(Namespace).Get(ctx, "llm-deepseek-api-key", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(secret.Data["api-key"]) != "sk-rotated-wxyz" {
		t.Fatalf("rotated secret data = %q", secret.Data["api-key"])
	}
}

func TestUpdateConfigMapDataPreservesOtherKeys(t *testing.T) {
	ctx := context.Background()
	writer, clients := newWriterClient()
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "agent-runtime-uat", Namespace: Namespace},
		Data:       map[string]string{"AGENT_RUNTIME_ENABLED": "true", "LLM_PROVIDER": "mock"},
	}
	if err := clients.Tracker().Add(configMap); err != nil {
		t.Fatal(err)
	}

	if err := writer.UpdateConfigMapData(ctx, "agent-runtime-uat", map[string]string{
		"LLM_PROVIDER": "deepseek",
		"LLM_MODEL":    "deepseek-chat",
	}); err != nil {
		t.Fatalf("update configmap: %v", err)
	}
	updated, err := clients.CoreV1().ConfigMaps(Namespace).Get(ctx, "agent-runtime-uat", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Data["AGENT_RUNTIME_ENABLED"] != "true" || updated.Data["LLM_PROVIDER"] != "deepseek" || updated.Data["LLM_MODEL"] != "deepseek-chat" {
		t.Fatalf("configmap data = %+v", updated.Data)
	}
}

func TestApplyRuntimeLLMPatchesEnvAndRestartsWithoutSecretValue(t *testing.T) {
	ctx := context.Background()
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "agent-runtime-uat", Namespace: Namespace},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "agent-runtime"}},
				},
			},
		},
	}
	writer, clients := newWriterClient(deployment)

	err := writer.ApplyRuntimeLLM(ctx, RuntimeLLMTarget{
		Deployment:  "agent-runtime-uat",
		Container:   "agent-runtime",
		Provider:    "deepseek",
		BaseURL:     "https://api.deepseek.com",
		Model:       "deepseek-chat",
		SecretName:  "llm-deepseek-api-key",
		SecretKey:   "api-key",
		RestartedAt: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("apply runtime: %v", err)
	}
	var patch string
	for _, action := range clients.Actions() {
		if action.GetVerb() == "patch" && action.GetResource().Resource == "deployments" {
			patch = string(action.(k8stesting.PatchAction).GetPatch())
		}
	}
	if patch == "" {
		t.Fatal("no deployment patch action recorded")
	}
	if !strings.Contains(patch, "llm-deepseek-api-key") || !strings.Contains(patch, "api-key") {
		t.Fatalf("patch missing secret reference: %s", patch)
	}
	if strings.Contains(patch, "sk-secret") {
		t.Fatal("patch must never contain the API key value")
	}
	updated, err := clients.AppsV1().Deployments(Namespace).Get(ctx, "agent-runtime-uat", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] == "" {
		t.Fatal("restart annotation missing")
	}
}

func TestApplyRuntimeLLMToMockClearsSecretRef(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "agent-runtime-uat", Namespace: Namespace},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: "agent-runtime",
						Env: []corev1.EnvVar{{
							Name: "LLM_API_KEY",
							ValueFrom: &corev1.EnvVarSource{
								SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "llm-deepseek-api-key"}, Key: "api-key"},
							},
						}},
					}},
				},
			},
		},
	}
	writer, clients := newWriterClient(deployment)
	if err := writer.ApplyRuntimeLLM(context.Background(), RuntimeLLMTarget{
		Deployment: "agent-runtime-uat",
		Container:  "agent-runtime",
	}); err != nil {
		t.Fatalf("apply mock runtime: %v", err)
	}
	var patch string
	for _, action := range clients.Actions() {
		if action.GetVerb() == "patch" && action.GetResource().Resource == "deployments" {
			patch = string(action.(k8stesting.PatchAction).GetPatch())
		}
	}
	if !strings.Contains(patch, `"valueFrom":null`) {
		t.Fatalf("mock patch must clear valueFrom: %s", patch)
	}
}
