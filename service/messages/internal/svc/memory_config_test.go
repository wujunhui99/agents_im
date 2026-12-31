package svc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wujunhui99/agents_im/service/messages/internal/config"
)

func TestResolvePublicMapBackend(t *testing.T) {
	t.Setenv("MESSAGES_PUBLICMAP_BACKEND", "")

	cases := []struct {
		name    string
		cfg     config.PublicMapConfig
		storage storageBackend
		want    publicMapBackend
		wantErr bool
	}{
		{name: "postgres default", storage: backendPostgres, want: publicMapPostgres},
		{name: "memory follows memory storage", storage: backendMemory, want: publicMapMemory},
		{name: "redis keeps postgres", storage: backendRedis, want: publicMapPostgres},
		{name: "explicit memory", cfg: config.PublicMapConfig{Backend: "memory"}, storage: backendMemory, want: publicMapMemory},
		{name: "explicit postgres overrides memory storage", cfg: config.PublicMapConfig{Backend: "postgres"}, storage: backendMemory, want: publicMapPostgres},
		{name: "memory without memory storage", cfg: config.PublicMapConfig{Backend: "memory"}, storage: backendPostgres, wantErr: true},
		{name: "unsupported", cfg: config.PublicMapConfig{Backend: "sqlite"}, storage: backendPostgres, wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := resolvePublicMapBackend(testCase.cfg, testCase.storage)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("resolvePublicMapBackend(%+v) must fail", testCase.cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolvePublicMapBackend: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("backend = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestResolvePublicMapBackendEnvOverridesYAML(t *testing.T) {
	t.Setenv("MESSAGES_PUBLICMAP_BACKEND", "memory")
	got, err := resolvePublicMapBackend(config.PublicMapConfig{Backend: "postgres"}, backendMemory)
	if err != nil {
		t.Fatalf("resolvePublicMapBackend: %v", err)
	}
	if got != publicMapMemory {
		t.Fatalf("backend = %q, want memory from env", got)
	}
}

func TestResolveMemorySeedPathPrecedence(t *testing.T) {
	t.Setenv("MESSAGES_MEMORY_SEED_FILE", "")
	t.Setenv("MESSAGES_PUBLICMAP_SEED_FILE", "")
	if got := resolveMemorySeedPath(config.PublicMapConfig{SeedFile: "yaml.json"}); got != "yaml.json" {
		t.Fatalf("yaml seed = %q", got)
	}
	t.Setenv("MESSAGES_PUBLICMAP_SEED_FILE", "publicmap.json")
	if got := resolveMemorySeedPath(config.PublicMapConfig{SeedFile: "yaml.json"}); got != "publicmap.json" {
		t.Fatalf("publicmap env seed = %q", got)
	}
	t.Setenv("MESSAGES_MEMORY_SEED_FILE", "memory.json")
	if got := resolveMemorySeedPath(config.PublicMapConfig{SeedFile: "yaml.json"}); got != "memory.json" {
		t.Fatalf("memory env seed = %q", got)
	}
}

func TestBuildMemoryRuntimeRequiresValidSeed(t *testing.T) {
	t.Setenv("MESSAGES_MEMORY_SEED_FILE", "")
	t.Setenv("MESSAGES_PUBLICMAP_SEED_FILE", "")
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte(`{"accounts":{"1001":"not-a-public-id"}}`), 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	_, err := buildMemoryRuntime(config.PublicMapConfig{SeedFile: path}, backendMemory, publicMapMemory)
	if err == nil {
		t.Fatal("a malformed seed must fail startup")
	}
}
