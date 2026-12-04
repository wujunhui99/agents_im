package kube

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/client-go/rest"
)

func newReader(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	reader, err := NewForConfig(&rest.Config{Host: server.URL, BearerToken: "test-token"})
	if err != nil {
		t.Fatalf("NewForConfig: %v", err)
	}
	return reader
}

func tableResponse(columns []map[string]any, rows []map[string]any) []byte {
	payload := map[string]any{
		"kind":              "Table",
		"apiVersion":        "meta.k8s.io/v1",
		"columnDefinitions": columns,
		"rows":              rows,
	}
	raw, _ := json.Marshal(payload)
	return raw
}

func tableColumns(columns ...string) []map[string]any {
	out := make([]map[string]any, 0, len(columns))
	for _, column := range columns {
		out = append(out, map[string]any{"name": column, "type": "string"})
	}
	return out
}

func TestListConfigMapsRequestsMetadataTable(t *testing.T) {
	reader := newReader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/agents-im/configmaps" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("includeObject"); got != "Metadata" {
			t.Errorf("includeObject = %q, want Metadata", got)
		}
		if got := r.Header.Get("Accept"); !strings.Contains(got, "as=Table") {
			t.Errorf("Accept = %q, want Table", got)
		}
		_, _ = w.Write(tableResponse(
			tableColumns("Name", "Data", "Age"),
			[]map[string]any{
				{
					"cells": []any{"agents-im-secrets", int64(2), "5d"},
					"object": map[string]any{
						"kind": "PartialObjectMetadata", "apiVersion": "meta.k8s.io/v1",
						"metadata": map[string]any{"name": "agents-im-secrets", "namespace": "agents-im", "creationTimestamp": "2026-01-02T03:04:05Z"},
					},
				},
				{
					"cells": []any{"agents-im-config", int64(7), "6d"},
					"object": map[string]any{
						"kind": "PartialObjectMetadata", "apiVersion": "meta.k8s.io/v1",
						"metadata": map[string]any{"name": "agents-im-config", "namespace": "agents-im", "creationTimestamp": "2026-01-01T00:00:00Z"},
					},
				},
			},
		))
	}))

	items, err := reader.ListConfigMaps(context.Background())
	if err != nil {
		t.Fatalf("ListConfigMaps: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d", len(items))
	}
	if items[0].Name != "agents-im-config" || items[0].KeyCount != 7 || items[0].CreatedAt.IsZero() {
		t.Fatalf("first item = %+v", items[0])
	}
	if items[1].Name != "agents-im-secrets" || items[1].KeyCount != 2 {
		t.Fatalf("second item = %+v", items[1])
	}
}

func TestConfigMapDetailMasksSensitiveKeys(t *testing.T) {
	reader := newReader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/agents-im/configmaps/agents-im-config" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"kind":"ConfigMap","apiVersion":"v1",
			"metadata":{"name":"agents-im-config","namespace":"agents-im","creationTimestamp":"2026-01-01T00:00:00Z"},
			"data":{"LOG_LEVEL":"info","JWT_SECRET":"super-secret-value","DB_PASSWORD":"hunter2","MAX_TOKENS":"100"}
		}`))
	}))

	detail, err := reader.GetConfigMap(context.Background(), "agents-im-config")
	if err != nil {
		t.Fatalf("GetConfigMap: %v", err)
	}
	byKey := map[string]ConfigMapEntry{}
	for _, entry := range detail.Entries {
		byKey[entry.Key] = entry
	}
	if got := byKey["LOG_LEVEL"]; got.Value != "info" || got.Masked {
		t.Fatalf("LOG_LEVEL = %+v", got)
	}
	for _, key := range []string{"JWT_SECRET", "DB_PASSWORD", "MAX_TOKENS"} {
		if got := byKey[key]; got.Value != Mask || !got.Masked {
			t.Fatalf("%s = %+v, want masked", key, got)
		}
	}
	if got := byKey["JWT_SECRET"].Length; got != len("super-secret-value") {
		t.Fatalf("JWT_SECRET length = %d", got)
	}
}

func TestListSecretsNeverReturnsValues(t *testing.T) {
	reader := newReader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/agents-im/secrets" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("includeObject"); got != "Metadata" {
			t.Errorf("includeObject = %q, want Metadata", got)
		}
		// Deliberately include a data-like field in the row object; the parser
		// must only read metadata and must never surface it.
		_, _ = w.Write(tableResponse(
			tableColumns("Name", "Type", "Data", "Age"),
			[]map[string]any{
				{
					"cells": []any{"agents-im-secrets", "Opaque", int64(3), "5d"},
					"object": map[string]any{
						"kind": "PartialObjectMetadata", "apiVersion": "meta.k8s.io/v1",
						"metadata": map[string]any{"name": "agents-im-secrets", "namespace": "agents-im", "creationTimestamp": "2026-01-02T03:04:05Z"},
					},
				},
			},
		))
	}))

	items, err := reader.ListSecrets(context.Background())
	if err != nil {
		t.Fatalf("ListSecrets: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	if items[0].Name != "agents-im-secrets" || items[0].Type != "Opaque" || items[0].KeyCount != 3 || items[0].CreatedAt.IsZero() {
		t.Fatalf("item = %+v", items[0])
	}
	payload, _ := json.Marshal(items)
	if strings.Contains(string(payload), "data") || strings.Contains(string(payload), "c2VjcmV0") {
		t.Fatalf("secret list leaked value material: %s", payload)
	}
}

func TestGetSecretReturnsOnlyKeysLengthsAndMask(t *testing.T) {
	reader := newReader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/agents-im/secrets/agents-im-secrets" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"kind":"Secret","apiVersion":"v1",
			"metadata":{"name":"agents-im-secrets","namespace":"agents-im","creationTimestamp":"2026-02-03T04:05:06Z"},
			"type":"Opaque",
			"data":{"JWT_SECRET":"c3VwZXItc2VjcmV0LXZhbHVl","SHORT":"eA=="},
			"stringData":{"EXTRA":"hello"}
		}`))
	}))

	detail, err := reader.GetSecret(context.Background(), "agents-im-secrets")
	if err != nil {
		t.Fatalf("GetSecret: %v", err)
	}
	if detail.Name != "agents-im-secrets" || detail.Type != "Opaque" || detail.Namespace != "agents-im" {
		t.Fatalf("detail = %+v", detail)
	}
	if len(detail.Keys) != 3 {
		t.Fatalf("keys = %d, want 3", len(detail.Keys))
	}
	lengths := map[string]int{}
	for _, key := range detail.Keys {
		lengths[key.Key] = key.Length
		if key.Masked != Mask {
			t.Fatalf("key %s mask = %q", key.Key, key.Masked)
		}
	}
	if lengths["JWT_SECRET"] != len("super-secret-value") {
		t.Fatalf("JWT_SECRET length = %d", lengths["JWT_SECRET"])
	}
	if lengths["SHORT"] != 1 || lengths["EXTRA"] != 5 {
		t.Fatalf("lengths = %+v", lengths)
	}

	payload, _ := json.Marshal(detail)
	if strings.Contains(string(payload), "data") || strings.Contains(string(payload), "stringData") ||
		strings.Contains(string(payload), "c3VwZXItc2VjcmV0LXZhbHVl") {
		t.Fatalf("secret detail leaked value material: %s", payload)
	}
}

func TestReaderUsesFixedNamespaceAndRejectsOtherMountedNamespace(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ca.crt"), []byte("ca"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "namespace"), []byte("other-namespace\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewInClusterReaderAt(dir); err == nil || !strings.Contains(err.Error(), "restricted to namespace") {
		t.Fatalf("err = %v, want namespace restriction", err)
	}
}

func TestReaderNotInClusterReturnsError(t *testing.T) {
	if _, err := NewInClusterReaderAt(t.TempDir()); err == nil {
		t.Fatal("missing ServiceAccount mount must return an error")
	}
}
