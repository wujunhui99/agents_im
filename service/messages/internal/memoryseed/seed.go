// Package memoryseed loads the JSON seed that lets messages run with
// Storage.Backend=memory without touching PostgreSQL or the social services.
//
// One file seeds both halves of the memory mode:
//
//   - the public-id directory (internal -> hum_/agt_/grp_/msg_/med_ mappings);
//   - the social ACL (friendships and group memberships).
//
// The file is test/benchmark data only. It is loaded once at startup and never
// written back; a missing mapping is generated deterministically for outbound
// rendering (publicid.Derive) so a seed only has to list the references the
// client will send inbound.
package memoryseed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/publicid"
)

// Seed is the on-disk shape. Maps are internal id -> public id; friendships are
// [userA, userB] pairs and group_members maps an internal group id to its active
// member ids. All ids are internal (decimal snowflake/legacy strings), never
// secrets.
//
// Example:
//
//	{
//	  "accounts":      {"1001": "hum_0000000000000000000001"},
//	  "agents":        {"2001": "agt_0000000000000000000002"},
//	  "groups":        {"5001": "grp_0000000000000000000003"},
//	  "messages":      {"9001": "msg_0000000000000000000004"},
//	  "media":         {"8001": "med_0000000000000000000005"},
//	  "friendships":   [["1001", "1002"]],
//	  "group_members": {"5001": ["1001", "1002"]}
//	}
type Seed struct {
	Version      int                 `json:"version,omitempty"`
	Accounts     map[string]string   `json:"accounts,omitempty"`
	Agents       map[string]string   `json:"agents,omitempty"`
	Groups       map[string]string   `json:"groups,omitempty"`
	Messages     map[string]string   `json:"messages,omitempty"`
	Media        map[string]string   `json:"media,omitempty"`
	Friendships  [][]string          `json:"friendships,omitempty"`
	GroupMembers map[string][]string `json:"group_members,omitempty"`
}

// Load reads path. An empty path returns an empty seed: the memory directory
// still works (all mappings are derived), while the memory ACL rejects every
// send until a seed provides friendships/members — fail-closed by design.
func Load(path string) (*Seed, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return &Seed{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read memory seed %q: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var seed Seed
	if err := decoder.Decode(&seed); err != nil {
		return nil, fmt.Errorf("parse memory seed %q: %w", path, err)
	}
	if decoder.More() {
		return nil, fmt.Errorf("parse memory seed %q: trailing JSON value", path)
	}
	if err := seed.Validate(); err != nil {
		return nil, fmt.Errorf("memory seed %q: %w", path, err)
	}
	seed.normalize()
	return &seed, nil
}

// Validate checks the wire shape: every seeded public id must be a well-formed
// registered id and must be unique inside its entity kind; friendships must be
// pairs and group memberships must be non-empty ids.
func (s *Seed) Validate() error {
	if s == nil {
		return nil
	}
	for kind, entries := range map[string]map[string]string{
		"accounts": s.Accounts,
		"agents":   s.Agents,
		"groups":   s.Groups,
		"messages": s.Messages,
		"media":    s.Media,
	} {
		seen := make(map[string]string, len(entries))
		for internal, public := range entries {
			internal = strings.TrimSpace(internal)
			public = strings.TrimSpace(public)
			if internal == "" {
				return fmt.Errorf("%s contains an empty internal id", kind)
			}
			if !publicid.IsPublicID(public) {
				return fmt.Errorf("%s[%s] = %q is not a valid public id", kind, internal, public)
			}
			if previous, ok := seen[public]; ok {
				return fmt.Errorf("%s maps both %q and %q to %q", kind, previous, internal, public)
			}
			seen[public] = internal
		}
	}
	for i, pair := range s.Friendships {
		if len(pair) != 2 {
			return fmt.Errorf("friendships[%d] has %d ids, want 2", i, len(pair))
		}
		if strings.TrimSpace(pair[0]) == "" || strings.TrimSpace(pair[1]) == "" {
			return fmt.Errorf("friendships[%d] contains an empty id", i)
		}
	}
	for groupID, members := range s.GroupMembers {
		if strings.TrimSpace(groupID) == "" {
			return fmt.Errorf("group_members contains an empty group id")
		}
		for i, member := range members {
			if strings.TrimSpace(member) == "" {
				return fmt.Errorf("group_members[%s][%d] is empty", groupID, i)
			}
		}
	}
	return nil
}

// normalize trims whitespace, drops empty maps and de-duplicates relationships
// so downstream constructors can index without re-validating.
func (s *Seed) normalize() {
	s.Accounts = trimMap(s.Accounts)
	s.Agents = trimMap(s.Agents)
	s.Groups = trimMap(s.Groups)
	s.Messages = trimMap(s.Messages)
	s.Media = trimMap(s.Media)
	if len(s.Friendships) > 0 {
		friendships := make([][]string, 0, len(s.Friendships))
		seen := make(map[string]struct{}, len(s.Friendships))
		for _, pair := range s.Friendships {
			left, right := strings.TrimSpace(pair[0]), strings.TrimSpace(pair[1])
			if left > right {
				left, right = right, left
			}
			key := left + "\x00" + right
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			friendships = append(friendships, []string{left, right})
		}
		s.Friendships = friendships
	}
	if len(s.GroupMembers) > 0 {
		groups := make(map[string][]string, len(s.GroupMembers))
		for groupID, members := range s.GroupMembers {
			groupID = strings.TrimSpace(groupID)
			seen := make(map[string]struct{}, len(members))
			unique := make([]string, 0, len(members))
			for _, member := range members {
				member = strings.TrimSpace(member)
				if _, ok := seen[member]; ok {
					continue
				}
				seen[member] = struct{}{}
				unique = append(unique, member)
			}
			groups[groupID] = unique
		}
		s.GroupMembers = groups
	}
}

func trimMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return out
}

// Empty reports whether the seed carries no mappings at all. Startup logs use it
// to make a seedless memory run obvious.
func (s *Seed) Empty() bool {
	return s == nil || (len(s.Accounts) == 0 && len(s.Agents) == 0 && len(s.Groups) == 0 &&
		len(s.Messages) == 0 && len(s.Media) == 0 && len(s.Friendships) == 0 && len(s.GroupMembers) == 0)
}
