// Package lock provides an in-process per-conversation mutex.
//
// P0 runs one runtime replica per internal Agent, so a process-local lock is
// sufficient to serialize replies within a conversation. The agent_runs
// idempotency key is still the cross-process safety net; when the runtime is
// scaled beyond one replica, replace this with a PostgreSQL advisory lock (a
// P1 item, documented in the design doc).
package lock

import "sync"

// Keyed is a map of mutexes keyed by conversation id.
type Keyed struct {
	mu    sync.Mutex
	locks map[string]*entry
}

type entry struct {
	mu   sync.Mutex
	refs int
}

// New builds an empty keyed lock.
func New() *Keyed {
	return &Keyed{locks: make(map[string]*entry)}
}

// Lock acquires the lock for key and returns its unlock function.
func (k *Keyed) Lock(key string) func() {
	k.mu.Lock()
	current, ok := k.locks[key]
	if !ok {
		current = &entry{}
		k.locks[key] = current
	}
	current.refs++
	k.mu.Unlock()

	current.mu.Lock()
	return func() {
		current.mu.Unlock()
		k.mu.Lock()
		current.refs--
		if current.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

// TryLock acquires the lock only when it is free.
func (k *Keyed) TryLock(key string) (func(), bool) {
	k.mu.Lock()
	current, ok := k.locks[key]
	if !ok {
		current = &entry{}
		k.locks[key] = current
	}
	current.refs++
	k.mu.Unlock()

	if !current.mu.TryLock() {
		k.mu.Lock()
		current.refs--
		if current.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
		return nil, false
	}
	return func() {
		current.mu.Unlock()
		k.mu.Lock()
		current.refs--
		if current.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}, true
}
