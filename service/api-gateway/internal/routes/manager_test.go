package routes

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func handlerRoutesYAML(path string) string {
	return fmt.Sprintf(`version: 1
defaults:
  auth: public
routes:
  - id: only
    method: GET
    path: %q
    kind: handler
    handler: demo.ok
`, path)
}

func writeRoutesFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write routes file: %v", err)
	}
}

// atomicWriteRoutes mirrors a ConfigMap/editor update: write a sibling file then
// rename it over the watched path.
func atomicWriteRoutes(t *testing.T, path, content string) {
	t.Helper()
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp routes file: %v", err)
	}
	if err := os.Rename(temp, path); err != nil {
		t.Fatalf("rename routes file: %v", err)
	}
}

func newTestManager(t *testing.T, path string, debounce time.Duration) *Manager {
	t.Helper()
	manager, err := NewManager(ManagerOptions{
		Path:     path,
		Debounce: debounce,
		Options: Options{
			Handlers: testHandlers(),
			Catalog:  testCatalog(),
			Auth:     noAuth(),
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return manager
}

func requestStatus(manager *Manager, method, target string) int {
	recorder := httptest.NewRecorder()
	manager.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder.Code
}

func TestNewManagerFailsFast(t *testing.T) {
	dir := t.TempDir()

	if _, err := NewManager(ManagerOptions{Path: filepath.Join(dir, "missing.yaml"), Options: Options{
		Handlers: testHandlers(), Catalog: testCatalog(), Auth: noAuth(),
	}}); err == nil {
		t.Fatal("missing routes file must fail startup")
	}

	broken := filepath.Join(dir, "broken.yaml")
	writeRoutesFile(t, broken, "version: 1\nroutes:\n  - id: a\n    kind: nope\n")
	if _, err := NewManager(ManagerOptions{Path: broken, Options: Options{
		Handlers: testHandlers(), Catalog: testCatalog(), Auth: noAuth(),
	}}); err == nil {
		t.Fatal("invalid routes file must fail startup")
	}
}

func TestReloadSwapsTableAndKeepsLastGoodOnFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routes.yaml")
	writeRoutesFile(t, path, handlerRoutesYAML("/a"))
	manager := newTestManager(t, path, 10*time.Millisecond)

	if status := requestStatus(manager, http.MethodGet, "/a"); status != http.StatusOK {
		t.Fatalf("initial /a status=%d", status)
	}
	successBefore := testutil.ToFloat64(configReloadTotal.WithLabelValues("success"))
	failureBefore := testutil.ToFloat64(configReloadTotal.WithLabelValues("failure"))

	writeRoutesFile(t, path, handlerRoutesYAML("/b"))
	if err := manager.Reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if status := requestStatus(manager, http.MethodGet, "/b"); status != http.StatusOK {
		t.Fatalf("new route /b status=%d", status)
	}
	if status := requestStatus(manager, http.MethodGet, "/a"); status != http.StatusNotFound {
		t.Fatalf("old route /a status=%d, want 404 after reload", status)
	}
	if got := testutil.ToFloat64(configReloadTotal.WithLabelValues("success")) - successBefore; got != 1 {
		t.Fatalf("gateway_config_reload_total{result=success} delta=%v, want 1", got)
	}
	if got := testutil.ToFloat64(configVersion); got != 1 {
		t.Fatalf("gateway_config_version=%v, want 1", got)
	}

	// A bad table must not replace the live one.
	writeRoutesFile(t, path, `
version: 1
defaults: {auth: public}
routes:
  - {id: only, method: GET, path: "/c", kind: handler, handler: demo.notRegistered}
`)
	if err := manager.Reload(); err == nil {
		t.Fatal("invalid reload should return an error")
	}
	if status := requestStatus(manager, http.MethodGet, "/b"); status != http.StatusOK {
		t.Fatalf("previous table should stay live, /b status=%d", status)
	}
	if status := requestStatus(manager, http.MethodGet, "/c"); status != http.StatusNotFound {
		t.Fatalf("rejected table must not be served, /c status=%d", status)
	}
	if got := testutil.ToFloat64(configReloadTotal.WithLabelValues("failure")) - failureBefore; got != 1 {
		t.Fatalf("gateway_config_reload_total{result=failure} delta=%v, want 1", got)
	}
	stats := manager.Stats()
	if stats.Success != 2 || stats.Failure != 1 || stats.Total != 1 || stats.Handler != 1 || stats.RPC != 0 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestWatcherHotReloadsAtomicReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routes.yaml")
	writeRoutesFile(t, path, handlerRoutesYAML("/before"))
	manager := newTestManager(t, path, 20*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go manager.Run(ctx)
	// Let the fsnotify watcher register on the directory before replacing the file;
	// otherwise the rename can happen before Run's Add and no event is emitted.
	time.Sleep(150 * time.Millisecond)

	atomicWriteRoutes(t, path, handlerRoutesYAML("/after"))

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if requestStatus(manager, http.MethodGet, "/after") == http.StatusOK {
			if status := requestStatus(manager, http.MethodGet, "/before"); status != http.StatusNotFound {
				t.Fatalf("/before status=%d after hot reload", status)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("routes file watcher did not apply the new table: %+v", manager.Stats())
}

func TestReloadKeepsVersionAndLimiterState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routes.yaml")
	writeRoutesFile(t, path, `version: 1
defaults: {auth: public}
routes:
  - id: limited
    method: GET
    path: /limited
    kind: handler
    handler: demo.ok
    rate_limit: {rps: 0.0001, burst: 1}
`)
	manager := newTestManager(t, path, 10*time.Millisecond)

	if status := requestStatus(manager, http.MethodGet, "/limited"); status != http.StatusOK {
		t.Fatalf("first status=%d", status)
	}
	if err := manager.Reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if status := requestStatus(manager, http.MethodGet, "/limited"); status != http.StatusTooManyRequests {
		t.Fatalf("bucket should survive reload, status=%d", status)
	}
}
