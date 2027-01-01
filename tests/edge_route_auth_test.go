package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	httproute "github.com/wujunhui99/agents_im/pkg/httproute"
)

// TestEdgeAdminAndCreditRoutesRequireAuth locks the issue #859 audit fixes into
// the deploy route tables: every /c/admin/* route must require an authenticated
// admin caller, and the /c/credit/{spend,balance,ledger} routes must require
// authentication so api-gateway validates the JWT signature and active jti
// session before proxying. Both deploy copies must stay byte-identical.
func TestEdgeAdminAndCreditRoutesRequireAuth(t *testing.T) {
	files := []string{
		filepath.Join("..", "deploy", "k8s", "routes.yaml"),
		filepath.Join("..", "deploy", "k8s", "etc", "routes.yaml"),
	}
	var first []byte
	for i, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if i == 0 {
			first = raw
		} else if !bytes.Equal(first, raw) {
			t.Fatalf("%s must stay identical to %s", path, files[0])
		}
		cfg, err := httproute.Parse(raw)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if cfg.Defaults.Auth.Required == nil || !*cfg.Defaults.Auth.Required {
			t.Fatalf("%s: defaults.auth must remain required", path)
		}
		adminRoutes := 0
		creditRoutes := map[string]bool{}
		for _, route := range cfg.Routes {
			if strings.HasPrefix(route.Path, "/c/admin/") {
				adminRoutes++
				if route.Auth.Required == nil || !*route.Auth.Required {
					t.Errorf("%s route %s (%s): auth.required must be true", path, route.ID, route.Path)
				}
				if len(route.Auth.Roles) != 1 || route.Auth.Roles[0] != "admin" {
					t.Errorf("%s route %s (%s): auth.roles must be exactly [admin], got %v", path, route.ID, route.Path, route.Auth.Roles)
				}
			}
			switch route.Path {
			case "/c/credit/spend", "/c/credit/balance", "/c/credit/ledger":
				creditRoutes[route.Path] = true
				if route.Auth.Required != nil && !*route.Auth.Required {
					t.Errorf("%s route %s (%s): must not be public", path, route.ID, route.Path)
				}
				if len(route.Auth.Roles) != 0 {
					t.Errorf("%s route %s (%s): credit routes must not require an admin role", path, route.ID, route.Path)
				}
			}
		}
		if adminRoutes != 14 {
			t.Errorf("%s: got %d /c/admin/* routes, want 14", path, adminRoutes)
		}
		for _, creditPath := range []string{"/c/credit/spend", "/c/credit/balance", "/c/credit/ledger"} {
			if !creditRoutes[creditPath] {
				t.Errorf("%s: missing credit route %s", path, creditPath)
			}
		}
	}
}
