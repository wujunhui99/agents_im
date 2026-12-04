package gateway_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/gateway"
)

// TestToolsListGolden pins the exact tools/list payload a generic MCP client
// sees: tool names, descriptions, input/output schemas, required fields, enums,
// annotations and the cache hints. It is the L1 contract snapshot and runs
// without a database, RPC backend or network.
//
// Refresh intentionally with:
//
//	UPDATE_GOLDEN=1 go test ./service/mcp-gateway/internal/gateway -run '^TestToolsListGolden$'
//
// and review the golden diff in the same PR. Set MCP_TOOLS_GOLDEN to compare
// against a different fixture (the layer runner leaves the default in place).
func TestToolsListGolden(t *testing.T) {
	goldenPath := os.Getenv("MCP_TOOLS_GOLDEN")
	if goldenPath == "" {
		goldenPath = filepath.Join("..", "..", "..", "..", "scripts", "test", "contract", "fixtures", "mcp-tools-list.golden.json")
	}

	server := gateway.New(gateway.Options{
		Config: config.Config{
			Name:      "mcp-gateway",
			PublicURL: "https://mcp.example",
			IssuerURL: "https://issuer.example",
		},
		Logger: log.New(io.Discard, "", 0),
	})

	requestBody := `{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "tools/list",
  "params": {
    "_meta": {
      "io.modelcontextprotocol/protocolVersion": "2026-07-28",
      "io.modelcontextprotocol/clientInfo": {"name": "contract-golden", "version": "1"},
      "io.modelcontextprotocol/clientCapabilities": {}
    }
  }
}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(requestBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/list")

	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list status = %d body=%s", rec.Code, rec.Body.String())
	}

	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode tools/list envelope: %v\nbody=%s", err, rec.Body.String())
	}
	if envelope.Error != nil {
		t.Fatalf("tools/list returned JSON-RPC error: %+v", *envelope.Error)
	}
	if len(envelope.Result) == 0 {
		t.Fatalf("tools/list has no result: %s", rec.Body.String())
	}

	var result struct {
		TTLMs      int              `json:"ttlMs"`
		CacheScope string           `json:"cacheScope"`
		Tools      []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(envelope.Result, &result); err != nil {
		t.Fatalf("decode tools/list result: %v", err)
	}
	sort.Slice(result.Tools, func(i, j int) bool {
		left, _ := result.Tools[i]["name"].(string)
		right, _ := result.Tools[j]["name"].(string)
		return left < right
	})

	actual, err := json.MarshalIndent(struct {
		TTLMs      int              `json:"ttlMs"`
		CacheScope string           `json:"cacheScope"`
		Tools      []map[string]any `json:"tools"`
	}{result.TTLMs, result.CacheScope, result.Tools}, "", "  ")
	if err != nil {
		t.Fatalf("marshal tools/list: %v", err)
	}
	actual = append(actual, '\n')

	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatalf("create golden dir: %v", err)
		}
		if err := os.WriteFile(goldenPath, actual, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		t.Logf("updated golden %s", goldenPath)
		return
	}

	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden %s: %v (generate it with UPDATE_GOLDEN=1)", goldenPath, err)
	}
	if !bytes.Equal(actual, want) {
		actualPath := filepath.Join(t.TempDir(), "mcp-tools-list.actual.json")
		_ = os.WriteFile(actualPath, actual, 0o644)
		t.Fatalf("MCP tools/list contract drifted from %s\nactual written to %s\n%s\n"+
			"if the change is intentional run:\n  UPDATE_GOLDEN=1 go test ./service/mcp-gateway/internal/gateway -run '^TestToolsListGolden$'",
			goldenPath, actualPath, firstDifference(want, actual))
	}
}

// firstDifference reports the first differing line so a CI failure is readable
// without downloading the artifact.
func firstDifference(want, got []byte) string {
	wantLines := strings.Split(string(want), "\n")
	gotLines := strings.Split(string(got), "\n")
	for i := 0; i < len(wantLines) && i < len(gotLines); i++ {
		if wantLines[i] != gotLines[i] {
			return "first difference at line " + strconv.Itoa(i+1) + ":\n  want: " + wantLines[i] + "\n  got:  " + gotLines[i]
		}
	}
	return "line counts differ: want " + strconv.Itoa(len(wantLines)) + ", got " + strconv.Itoa(len(gotLines))
}
