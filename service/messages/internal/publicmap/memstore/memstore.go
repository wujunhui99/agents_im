// Package memstore is the in-memory implementation of the public-id directory.
//
// It serves the same read model as pkg/publicid/pg (internal <-> public id) from
// process memory, so Storage.Backend=memory + PublicMap.Backend=memory never
// opens a PostgreSQL query on the send/pull/state path.
//
// Mapping rules:
//   - seeded entries are used verbatim (accounts/agents/groups/messages/media);
//   - an internal id with no seeded mapping gets a deterministic id derived from
//     a hash (publicid.Derive), memoised on first use;
//   - adding the derived mapping also registers its reverse direction, so an id
//     returned by this process can be sent back as a public reference;
//   - a public reference that was never seeded or derived is NOT resolvable: the
//     hash cannot be inverted. Memory mode is non-durable, so seed the accounts
//     clients will reference.
package memstore

import (
	"context"
	"strings"
	"sync"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/messages/internal/memoryseed"
	"github.com/wujunhui99/agents_im/service/messages/internal/publicmap"
)

// ErrNotFound mirrors publicidpg.ErrNotFound so callers use one sentinel.
var ErrNotFound = publicidpg.ErrNotFound

// Directory maps internal ids to their public form without a database.
type Directory struct {
	mu sync.RWMutex

	accountInternal map[string]string
	accountPublic   map[string]string
	agentInternal   map[string]struct{}
	groupInternal   map[string]string
	groupPublic     map[string]string
	messageInternal map[string]string
	messagePublic   map[string]string
	mediaInternal   map[string]string
	mediaPublic     map[string]string
}

var (
	_ publicmap.Directory = (*Directory)(nil)
	// The messages composition root additionally requires single-entity lookups
	// and the memory store registers minted message ids for reverse resolution.
	_ interface {
		Account(context.Context, string) (publicidpg.Resolved, error)
		Group(context.Context, string) (publicidpg.Resolved, error)
		Message(context.Context, string) (publicidpg.Resolved, error)
		Media(context.Context, string) (publicidpg.Resolved, error)
	} = (*Directory)(nil)
	_ MessagePublicIDRegistrar = (*Directory)(nil)
)

// MessagePublicIDRegistrar is implemented by the memory message store: it hands
// every minted public id back to the directory so a later trigger reference can
// resolve it. It is a one-way best-effort hook and never fails a write.
type MessagePublicIDRegistrar interface {
	RegisterMessagePublicID(internal, public string)
}

// New builds a Directory from a validated seed. A nil seed is an empty seed.
func New(seed *memoryseed.Seed) *Directory {
	dir := &Directory{
		accountInternal: make(map[string]string),
		accountPublic:   make(map[string]string),
		agentInternal:   make(map[string]struct{}),
		groupInternal:   make(map[string]string),
		groupPublic:     make(map[string]string),
		messageInternal: make(map[string]string),
		messagePublic:   make(map[string]string),
		mediaInternal:   make(map[string]string),
		mediaPublic:     make(map[string]string),
	}
	if seed == nil {
		return dir
	}
	seedInto(dir.accountInternal, dir.accountPublic, seed.Accounts)
	seedInto(dir.accountInternal, dir.accountPublic, seed.Agents)
	for internal := range seed.Agents {
		dir.agentInternal[strings.TrimSpace(internal)] = struct{}{}
	}
	seedInto(dir.groupInternal, dir.groupPublic, seed.Groups)
	seedInto(dir.messageInternal, dir.messagePublic, seed.Messages)
	seedInto(dir.mediaInternal, dir.mediaPublic, seed.Media)
	return dir
}

func seedInto(internal, public map[string]string, entries map[string]string) {
	for internalID, publicID := range entries {
		internalID = strings.TrimSpace(internalID)
		publicID = strings.TrimSpace(publicID)
		if internalID == "" || publicID == "" {
			continue
		}
		internal[internalID] = publicID
		public[publicID] = internalID
	}
}

// Account resolves one account reference (public or internal).
func (d *Directory) Account(_ context.Context, ref string) (publicidpg.Resolved, error) {
	return d.resolveSingle(ref, d.accountKind(ref), d.accountInternal, d.accountPublic)
}

// accountKind selects agt_ for a seeded agent or an obviously agent-shaped id;
// every other account derives hum_.
func (d *Directory) accountKind(ref string) publicid.Kind {
	ref = strings.TrimSpace(ref)
	if publicid.IsPublicID(ref) {
		return publicid.KindHum
	}
	d.mu.RLock()
	_, isAgent := d.agentInternal[ref]
	d.mu.RUnlock()
	if isAgent || looksLikeAgent(ref) {
		return publicid.KindAgt
	}
	return publicid.KindHum
}

// looksLikeAgent is the fallback rule for an unseeded agent account: the memory
// mode has no account_type column, so only an obvious id prefix selects agt_.
func looksLikeAgent(internal string) bool {
	lower := strings.ToLower(internal)
	return strings.HasPrefix(lower, "agt") || strings.HasPrefix(lower, "agent")
}

// Group resolves one group reference (public or internal).
func (d *Directory) Group(_ context.Context, ref string) (publicidpg.Resolved, error) {
	return d.resolveSingle(ref, publicid.KindGrp, d.groupInternal, d.groupPublic)
}

// Message resolves one message reference (public or internal).
func (d *Directory) Message(_ context.Context, ref string) (publicidpg.Resolved, error) {
	return d.resolveSingle(ref, publicid.KindMsg, d.messageInternal, d.messagePublic)
}

// Media resolves one media reference (public or internal).
func (d *Directory) Media(_ context.Context, ref string) (publicidpg.Resolved, error) {
	return d.resolveSingle(ref, publicid.KindMed, d.mediaInternal, d.mediaPublic)
}

// AccountPublicIDs batch-maps internal account ids.
func (d *Directory) AccountPublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	return d.resolveBatch(internalIDs, d.accountKind, d.accountInternal, d.accountPublic), nil
}

// GroupPublicIDs batch-maps internal group ids.
func (d *Directory) GroupPublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	return d.resolveBatch(internalIDs, fixedKind(publicid.KindGrp), d.groupInternal, d.groupPublic), nil
}

// MessagePublicIDs batch-maps internal message ids.
func (d *Directory) MessagePublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	return d.resolveBatch(internalIDs, fixedKind(publicid.KindMsg), d.messageInternal, d.messagePublic), nil
}

// RegisterMessagePublicID records a minted message mapping in both directions.
func (d *Directory) RegisterMessagePublicID(internal, public string) {
	internal, public = strings.TrimSpace(internal), strings.TrimSpace(public)
	if internal == "" || public == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.messageInternal[internal] = public
	d.messagePublic[public] = internal
}

// Counts reports how many mappings are known for each entity kind. Startup logs
// use it to distinguish a seeded run from an empty one.
func (d *Directory) Counts() (accounts, groups, messages, media int) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.accountInternal), len(d.groupInternal), len(d.messageInternal), len(d.mediaInternal)
}

func (d *Directory) resolveSingle(ref string, kind publicid.Kind, internal, public map[string]string) (publicidpg.Resolved, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return publicidpg.Resolved{}, ErrNotFound
	}
	if publicid.IsPublicID(ref) {
		d.mu.RLock()
		internalID, ok := public[ref]
		d.mu.RUnlock()
		if !ok {
			return publicidpg.Resolved{}, ErrNotFound
		}
		return publicidpg.Resolved{Internal: internalID, Public: ref}, nil
	}
	d.mu.RLock()
	publicID, ok := internal[ref]
	d.mu.RUnlock()
	if ok {
		return publicidpg.Resolved{Internal: ref, Public: publicID}, nil
	}
	publicID, err := publicid.Derive(kind, ref)
	if err != nil {
		return publicidpg.Resolved{}, err
	}
	d.mu.Lock()
	// Re-check under the write lock: a concurrent caller may have registered it.
	if existing, found := internal[ref]; found {
		d.mu.Unlock()
		return publicidpg.Resolved{Internal: ref, Public: existing}, nil
	}
	internal[ref] = publicID
	public[publicID] = ref
	d.mu.Unlock()
	return publicidpg.Resolved{Internal: ref, Public: publicID}, nil
}

func (d *Directory) resolveBatch(internalIDs []string, kindOf func(string) publicid.Kind, internal, public map[string]string) map[string]string {
	out := make(map[string]string, len(internalIDs))
	for _, raw := range internalIDs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		if publicid.IsPublicID(ref) {
			// Already public: echo it. The caller indexes by the input id.
			out[ref] = ref
			continue
		}
		d.mu.RLock()
		publicID, ok := internal[ref]
		d.mu.RUnlock()
		if !ok {
			derived, err := publicid.Derive(kindOf(ref), ref)
			if err != nil {
				continue
			}
			d.mu.Lock()
			if existing, found := internal[ref]; found {
				publicID = existing
			} else {
				internal[ref] = derived
				public[derived] = ref
				publicID = derived
			}
			d.mu.Unlock()
		}
		out[ref] = publicID
	}
	return out
}

func fixedKind(kind publicid.Kind) func(string) publicid.Kind {
	return func(string) publicid.Kind { return kind }
}
