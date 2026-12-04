package memoryseed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSeed(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seed.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	return path
}

func TestLoadValidSeedNormalizes(t *testing.T) {
	path := writeSeed(t, `{
	  "accounts": {" 1001 ": " hum_0000000000000000000001 "},
	  "friendships": [["1001", "1002"], ["1002", "1001"], ["1003", "1004"]],
	  "group_members": {" 5001 ": ["1001", "1001", "1002"]}
	}`)
	seed, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := seed.Accounts["1001"]; got != "hum_0000000000000000000001" {
		t.Fatalf("account mapping = %q", got)
	}
	if len(seed.Friendships) != 2 {
		t.Fatalf("friendships = %v, want 2 de-duplicated/normalised pairs", seed.Friendships)
	}
	if got := seed.GroupMembers["5001"]; len(got) != 2 || got[0] != "1001" || got[1] != "1002" {
		t.Fatalf("group_members = %v", got)
	}
	if seed.Empty() {
		t.Fatal("a seeded file must not report empty")
	}
}

func TestLoadEmptyPathIsEmptySeed(t *testing.T) {
	seed, err := Load("   ")
	if err != nil {
		t.Fatalf("Load(empty): %v", err)
	}
	if !seed.Empty() {
		t.Fatalf("empty seed = %+v", seed)
	}
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	path := writeSeed(t, `{"accounts": {}, "secret": "nope"}`)
	if _, err := Load(path); err == nil {
		t.Fatal("an unknown field must fail the load")
	}
}

func TestValidateRejectsBadPublicIDsAndDuplicates(t *testing.T) {
	cases := map[string]string{
		"malformed public id": `{"accounts": {"1001": "not-a-public-id"}}`,
		"duplicate public id": `{"accounts": {"1001": "hum_0000000000000000000001", "1002": "hum_0000000000000000000001"}}`,
		"empty internal id":   `{"accounts": {" ": "hum_0000000000000000000001"}}`,
		"bad friendship":      `{"friendships": [["1001"]]}`,
		"empty member":        `{"group_members": {"5001": ["1001", " "]}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeSeed(t, body)
			if _, err := Load(path); err == nil {
				t.Fatalf("Load(%s) must fail", body)
			}
		})
	}
}

func TestLoadReportsPath(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	if err == nil || !strings.Contains(err.Error(), "missing.json") {
		t.Fatalf("error = %v, want the path in the message", err)
	}
}

// TestExampleSeedLoads keeps the committed example reproducible: it must pass the
// same strict validation as a real seed.
func TestExampleSeedLoads(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "..", "etc", "msg-memory-seed.example.json")
	seed, err := Load(path)
	if err != nil {
		t.Fatalf("Load(example): %v", err)
	}
	if len(seed.Accounts) == 0 || len(seed.Friendships) == 0 || len(seed.GroupMembers) == 0 {
		t.Fatalf("example seed is missing mappings: %+v", seed)
	}
}
