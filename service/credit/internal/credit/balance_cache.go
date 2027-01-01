package credit

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// balanceSnapshotTTL is the longest a cached balance may be served. It is
	// deliberately short: the cache exists to collapse bursts of reads for the
	// same account (Me page mounts, several tabs, a ledger page that reads the
	// balance too), not to replace the database as the source of truth. Two
	// seconds is far below the time a human needs to notice a stale number and
	// keeps a crashed pod's cache from mattering.
	balanceSnapshotTTL = 2 * time.Second

	// balanceSnapshotMaxEntries bounds the memory a pod may spend on cached
	// balances. An entry is a handful of decimal strings, so 4096 entries is
	// well under a megabyte; the cap only exists so a pathological cardinality
	// (one entry per owner id) cannot grow the process without bound.
	balanceSnapshotMaxEntries = 4096
)

// balanceSnapshot is one cached read. expiresAt already folds in the account's
// next_expiry_at, because a cached balance must never outlive the lazy-expiry
// gate it was derived from.
type balanceSnapshot struct {
	account   Account
	expiresAt time.Time
}

// balanceCache is a process-local snapshot cache for GET /c/credit/balance.
//
// It is intentionally not shared between pods (no Redis): the whole payload is
// one indexed row read on the same PostgreSQL the service already depends on,
// so a network hop to Redis would cost more than the query it replaces, and a
// shared cache would add an invalidation channel (pub/sub) that this service
// does not otherwise need. Writes invalidate the key in the process that
// performed them, and the 2s TTL bounds any cross-pod staleness.
type balanceCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]balanceSnapshot
	max     int
	// generation is bumped by every invalidation. A reader records it before
	// reading PostgreSQL and only stores the row if no write invalidated the
	// key meanwhile; that closes the read-after-write race where a slow read
	// could otherwise re-cache the pre-write balance after the write's delete.
	generation atomic.Uint64
}

func newBalanceCache() *balanceCache {
	return &balanceCache{
		now:     time.Now,
		entries: make(map[string]balanceSnapshot),
		max:     balanceSnapshotMaxEntries,
	}
}

// balanceCacheKey is the in-process key. A Redis mirror (if ever needed) would
// use "credit:balance:{env}:{owner_type}:{owner_id}:{currency}"; the process
// cache does not need the env prefix because one process serves one env.
func balanceCacheKey(ownerType, ownerID, currency string) string {
	return strings.Join([]string{ownerType, ownerID, currency}, "\x00")
}

// get returns a live snapshot. An expired entry is dropped on read.
func (c *balanceCache) get(key string) (Account, bool) {
	if c == nil {
		return Account{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return Account{}, false
	}
	if !c.now().Before(entry.expiresAt) {
		delete(c.entries, key)
		return Account{}, false
	}
	return entry.account, true
}

// put stores a snapshot. The entry expires at min(now+TTL, next_expiry_at), so
// the next lazy expiry is observed exactly when it becomes due even if the TTL
// has not elapsed. A snapshot that is already expired (next_expiry_at <= now)
// is not stored at all: that read must go through the expiry transaction.
func (c *balanceCache) put(key string, account Account) {
	if c == nil {
		return
	}
	c.putIfGeneration(key, account, c.generation.Load())
}

// generationBeforeRead is sampled before the database read that fills a cache
// entry; pass it to putIfGeneration.
func (c *balanceCache) generationBeforeRead() uint64 {
	if c == nil {
		return 0
	}
	return c.generation.Load()
}

// putIfGeneration stores a snapshot only when no invalidation happened since
// generationBeforeRead. A discarded snapshot is simply not cached; the caller
// still returns the row it read.
func (c *balanceCache) putIfGeneration(key string, account Account, generation uint64) {
	if c == nil {
		return
	}
	now := c.now()
	expiresAt := now.Add(balanceSnapshotTTL)
	if account.NextExpiryAt != nil && account.NextExpiryAt.Before(expiresAt) {
		expiresAt = *account.NextExpiryAt
	}
	if !expiresAt.After(now) {
		c.delete(key)
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation.Load() != generation {
		return
	}
	if len(c.entries) >= c.max {
		c.evictLocked(now)
	}
	c.entries[key] = balanceSnapshot{account: account, expiresAt: expiresAt}
}

// delete drops one key; writes call it after they commit so a reader never sees
// a pre-write balance for a full TTL in the same process.
func (c *balanceCache) delete(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation.Add(1)
	delete(c.entries, key)
}

// evictLocked first drops expired entries, then (only if the cache is still
// full) one arbitrary entry. Losing a live entry is safe: it is just a miss.
func (c *balanceCache) evictLocked(now time.Time) {
	for key, entry := range c.entries {
		if !now.Before(entry.expiresAt) {
			delete(c.entries, key)
		}
	}
	if len(c.entries) < c.max {
		return
	}
	for key := range c.entries {
		delete(c.entries, key)
		return
	}
}
