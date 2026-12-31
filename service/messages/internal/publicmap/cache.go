// Package publicmap's process-local cache for cross-domain public-id lookups.
//
// Why this exists: a message row owns only its own public_id. Sender, receiver,
// group and trigger-message ids belong to other domains, so every read/delivery
// turn reconstructs them through the shared public-id directory
// (publicidpg.Directory), i.e. a batched SQL statement against
// accounts/groups/messages. Under load that statement dominated CPU even when the
// messages domain itself was served from memory: the enrichment query became the
// write path's bottleneck.
//
// The mapping internal -> public is immutable once minted (migration 031 gives
// every row its public_id at creation time), so it is ideal cache material: a
// positive entry can never become wrong, only redundant. Negative ("id not
// found") results are the exception — a row can be created right after we
// looked — so they get a short, separate TTL.
//
// Design:
//   - Three LRU+TTL caches (account/group/message), one per entity kind, so a
//     page of senders cannot evict the group working set.
//   - Positive entries live for the configured TTL (default 10min). The TTL is
//     memory hygiene, not a consistency window: values never change.
//   - Negative entries live for NegativeTTL (default 30s) so retries for an id
//     that does not exist stop hammering PostgreSQL without pinning the miss.
//   - `singleflight` collapses concurrent identical misses: a burst of N sends
//     for the same cold sender issues one directory query, not N.
//   - Empty/blank inputs skip the directory entirely; duplicates are queried
//     once (normalizeIDs in Enrich plus the cache's own de-dupe).
//   - Metrics: hit / miss / negative / evict / size, labelled by entity kind.
//   - Enabled=false returns the plain Enricher: no cache, no metrics, no
//     singleflight — the rollback path.
package publicmap

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/messages/internal/localcache"
)

const (
	// DefaultCacheTTL is how long a resolved internal -> public mapping is kept.
	// The value is immutable; the TTL bounds memory, it is not a consistency
	// window.
	DefaultCacheTTL = 10 * time.Minute
	// DefaultNegativeTTL is the short lifetime of a "no mapping" result. A row
	// created a moment after the miss becomes visible within this window.
	DefaultNegativeTTL = 30 * time.Second
	// DefaultAccountCapacity / DefaultGroupCapacity / DefaultMessageCapacity are
	// the per-kind LRU bounds. Accounts dominate (every message touches 2-3);
	// groups and trigger messages are far rarer.
	DefaultAccountCapacity = 100_000
	DefaultGroupCapacity   = 20_000
	DefaultMessageCapacity = 20_000

	// MinCacheTTL guards against a pathological yaml value (TTLSeconds: 0 keeps
	// the default, but a sub-second value would make the cache useless).
	MinCacheTTL = time.Second
	// MaxCacheTTL bounds a bad yaml value so entries cannot be pinned forever.
	MaxCacheTTL = 24 * time.Hour
	// MinNegativeTTL keeps a misconfigured 0/negative at a usable floor.
	MinNegativeTTL = time.Second
)

// CacheConfig configures the in-process public-id cache. A zero-value config is
// disabled (Enabled=false); NewCached treats a disabled config as "wrap nothing"
// so the Enricher behaves exactly as before this cache existed.
type CacheConfig struct {
	Enabled         bool
	TTL             time.Duration
	NegativeTTL     time.Duration
	AccountCapacity int
	GroupCapacity   int
	MessageCapacity int
}

// normalized fills defaults and clamps out-of-range values. NegativeTTL is capped
// at TTL: a negative entry may expire earlier but never outlive a positive one.
func (c CacheConfig) normalized() CacheConfig {
	if c.TTL <= 0 {
		c.TTL = DefaultCacheTTL
	}
	if c.TTL < MinCacheTTL {
		c.TTL = MinCacheTTL
	}
	if c.TTL > MaxCacheTTL {
		c.TTL = MaxCacheTTL
	}
	if c.NegativeTTL <= 0 {
		c.NegativeTTL = DefaultNegativeTTL
	}
	if c.NegativeTTL < MinNegativeTTL {
		c.NegativeTTL = MinNegativeTTL
	}
	if c.NegativeTTL > c.TTL {
		c.NegativeTTL = c.TTL
	}
	if c.AccountCapacity <= 0 {
		c.AccountCapacity = DefaultAccountCapacity
	}
	if c.GroupCapacity <= 0 {
		c.GroupCapacity = DefaultGroupCapacity
	}
	if c.MessageCapacity <= 0 {
		c.MessageCapacity = DefaultMessageCapacity
	}
	return c
}

// NewCached builds an Enricher whose directory lookups are served from a bounded
// process-local cache. A nil directory or a disabled config with a nil-safe cache
// keeps the previous behavior exactly.
func NewCached(dir Directory, cfg CacheConfig) *Enricher {
	if dir == nil {
		return New(nil)
	}
	if !cfg.Enabled {
		return New(dir)
	}
	return &Enricher{dir: newCachedDirectory(dir, cfg, nil)}
}

// cachedDirectory decorates a Directory with three per-kind caches. It
// implements Directory, so the Enricher itself is unchanged.
type cachedDirectory struct {
	inner       Directory
	ttl         time.Duration
	negativeTTL time.Duration
	accounts    *localcache.Cache[string]
	groups      *localcache.Cache[string]
	messages    *localcache.Cache[string]
	// group collapses concurrent identical misses into one directory query.
	group singleflight.Group
	// evictMu/lastEvicted translate the localcache's monotonic eviction counter
	// into per-kind increments on the Prometheus counter.
	evictMu     sync.Mutex
	lastEvicted map[string]uint64
}

// newCachedDirectory builds the decorator. now is the time source for both the
// entry TTLs and the LRU; nil means time.Now (tests inject a fake).
func newCachedDirectory(dir Directory, cfg CacheConfig, now func() time.Time) *cachedDirectory {
	cfg = cfg.normalized()
	if now == nil {
		now = time.Now
	}
	return &cachedDirectory{
		inner:       dir,
		ttl:         cfg.TTL,
		negativeTTL: cfg.NegativeTTL,
		accounts:    localcache.NewWithClock[string](cfg.TTL, cfg.AccountCapacity, now),
		groups:      localcache.NewWithClock[string](cfg.TTL, cfg.GroupCapacity, now),
		messages:    localcache.NewWithClock[string](cfg.TTL, cfg.MessageCapacity, now),
		lastEvicted: make(map[string]uint64, 3),
	}
}

// AccountPublicIDs implements Directory.
func (d *cachedDirectory) AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error) {
	return d.lookup(ctx, observability.PublicMapCacheKindAccount, d.accounts, internalIDs, d.inner.AccountPublicIDs)
}

// GroupPublicIDs implements Directory.
func (d *cachedDirectory) GroupPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error) {
	return d.lookup(ctx, observability.PublicMapCacheKindGroup, d.groups, internalIDs, d.inner.GroupPublicIDs)
}

// MessagePublicIDs implements Directory.
func (d *cachedDirectory) MessagePublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error) {
	return d.lookup(ctx, observability.PublicMapCacheKindMessage, d.messages, internalIDs, d.inner.MessagePublicIDs)
}

// lookup serves every cached id and queries only the missing ones. The returned
// map contains resolved ids only (same contract as the underlying Directory);
// negative hits are served from the cache but omitted, so callers keep their
// "unknown ids are absent" behavior.
func (d *cachedDirectory) lookup(
	ctx context.Context,
	kind string,
	cache *localcache.Cache[string],
	internalIDs []string,
	fetch func(context.Context, []string) (map[string]string, error),
) (map[string]string, error) {
	internalIDs = normalizeIDs(internalIDs)
	if len(internalIDs) == 0 {
		return map[string]string{}, nil
	}

	out := make(map[string]string, len(internalIDs))
	missing := make([]string, 0, len(internalIDs))
	for _, id := range internalIDs {
		value, ok := cache.Get(id)
		if !ok {
			observability.RecordPublicMapCacheMiss(kind)
			missing = append(missing, id)
			continue
		}
		if value == "" {
			// Negative entry: the id was looked up recently and found absent.
			observability.RecordPublicMapCacheNegative(kind)
			continue
		}
		observability.RecordPublicMapCacheHit(kind)
		out[id] = value
	}
	if len(missing) == 0 {
		return out, nil
	}

	// The singleflight key must be deterministic for the same set of ids, so the
	// order a page happened to produce does not split identical in-flight batches.
	sort.Strings(missing)
	key := kind + "\x00" + strings.Join(missing, "\x00")
	value, err, _ := d.group.Do(key, func() (any, error) {
		resolved, err := fetch(ctx, missing)
		if err != nil {
			// A directory error is never cached: the next request retries.
			return nil, err
		}
		for _, id := range missing {
			public := strings.TrimSpace(resolved[id])
			ttl := d.ttl
			if public == "" {
				ttl = d.negativeTTL
			}
			cache.PutTTL(id, public, ttl)
		}
		d.publishStats(kind, cache)
		return resolved, nil
	})
	if err != nil {
		return nil, err
	}
	resolved, _ := value.(map[string]string)
	for _, id := range missing {
		if public := strings.TrimSpace(resolved[id]); public != "" {
			out[id] = public
		}
	}
	return out, nil
}

// publishStats refreshes the per-kind size gauge and reports the evictions the
// LRU bound performed while filling the batch. It runs only on a miss (inside
// the singleflight), never on the hot hit path.
func (d *cachedDirectory) publishStats(kind string, cache *localcache.Cache[string]) {
	observability.SetPublicMapCacheSize(kind, cache.Len())

	d.evictMu.Lock()
	defer d.evictMu.Unlock()
	previous := d.lastEvicted[kind]
	current := cache.Evictions()
	if current > previous {
		d.lastEvicted[kind] = current
		observability.RecordPublicMapCacheEvict(kind, int(current-previous))
	}
}
