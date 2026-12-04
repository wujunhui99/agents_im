package seqalloc

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newTestAllocator(t *testing.T, prefix string) (*Redis, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	allocator, err := NewRedisWithClient(client, prefix)
	if err != nil {
		t.Fatalf("new allocator: %v", err)
	}
	return allocator, server
}

func TestConfigNormalize(t *testing.T) {
	cases := []struct {
		name        string
		in          Config
		wantBackend string
		wantOnError string
		wantPrefix  string
		wantErr     bool
	}{
		{
			name:        "empty defaults to postgres + fail",
			in:          Config{},
			wantBackend: BackendPostgres,
			wantOnError: OnRedisErrorFail,
			wantPrefix:  DefaultKeyPrefix,
		},
		{
			name:        "redis normalises case and prefix",
			in:          Config{Backend: " REDIS ", Redis: RedisConfig{Addr: "127.0.0.1:6379", KeyPrefix: "bench:run1"}, OnRedisError: " Fallback_Postgres "},
			wantBackend: BackendRedis,
			wantOnError: OnRedisErrorFallbackPostgres,
			wantPrefix:  "bench:run1:",
		},
		{
			name:    "redis requires an address",
			in:      Config{Backend: BackendRedis},
			wantErr: true,
		},
		{
			name:    "unknown backend",
			in:      Config{Backend: "memcached"},
			wantErr: true,
		},
		{
			name:    "unknown on-error policy",
			in:      Config{Backend: BackendRedis, Redis: RedisConfig{Addr: "127.0.0.1:6379"}, OnRedisError: "ignore"},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.in.Normalize()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Normalize() = %+v, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Normalize(): %v", err)
			}
			if got.Backend != tc.wantBackend || got.OnRedisError != tc.wantOnError || got.Redis.KeyPrefix != tc.wantPrefix {
				t.Fatalf("Normalize() = %+v, want backend=%s onError=%s prefix=%s",
					got, tc.wantBackend, tc.wantOnError, tc.wantPrefix)
			}
		})
	}
}

func TestAllocateIsContiguous(t *testing.T) {
	allocator, server := newTestAllocator(t, "agents_im:seq:")
	ctx := context.Background()

	ranges := []struct {
		count int
		first int64
	}{{32, 1}, {32, 33}, {1, 65}}
	for _, want := range ranges {
		first, err := allocator.Allocate(ctx, "group:g1", want.count)
		if err != nil {
			t.Fatalf("allocate %d: %v", want.count, err)
		}
		if first != want.first {
			t.Fatalf("allocate %d first = %d, want %d", want.count, first, want.first)
		}
	}
	if got, _ := server.Get("agents_im:seq:group:g1"); got != "65" {
		t.Fatalf("counter = %q, want 65", got)
	}
	// A different conversation has an independent counter.
	first, err := allocator.Allocate(ctx, "single:a:b", 5)
	if err != nil {
		t.Fatal(err)
	}
	if first != 1 {
		t.Fatalf("new conversation first = %d, want 1", first)
	}
}

func TestAllocateIsAtomicUnderConcurrency(t *testing.T) {
	allocator, _ := newTestAllocator(t, "bench:seq:")
	ctx := context.Background()

	const (
		goroutines = 100
		perRange   = 5
		total      = goroutines * perRange
	)
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		owners = make(map[int64]int, total)
		errs   []error
	)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			first, err := allocator.Allocate(ctx, "group:hot", perRange)
			if err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
				return
			}
			mu.Lock()
			for seq := first; seq < first+perRange; seq++ {
				if other, duplicate := owners[seq]; duplicate {
					errs = append(errs, fmt.Errorf("seq %d allocated to goroutines %d and %d", seq, other, i))
				}
				owners[seq] = i
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("concurrency errors: %v", errs[:min(len(errs), 5)])
	}
	if len(owners) != total {
		t.Fatalf("allocated %d distinct seqs, want %d", len(owners), total)
	}
	for seq := int64(1); seq <= total; seq++ {
		if _, ok := owners[seq]; !ok {
			t.Fatalf("seq %d was never allocated", seq)
		}
	}
}

func TestAllocateRejectsBadInput(t *testing.T) {
	allocator, _ := newTestAllocator(t, "")
	ctx := context.Background()
	if _, err := allocator.Allocate(ctx, "group:g1", 0); err == nil {
		t.Fatal("count=0 must be rejected")
	}
	if _, err := allocator.Allocate(ctx, "  ", 1); err == nil {
		t.Fatal("blank conversation id must be rejected")
	}
}

func TestAllocateFailsWhenRedisIsDown(t *testing.T) {
	allocator, server := newTestAllocator(t, "")
	server.Close()
	if _, err := allocator.Allocate(context.Background(), "group:g1", 1); err == nil {
		t.Fatal("allocate must fail after Redis is gone")
	}
}

func TestCleanup(t *testing.T) {
	allocator, server := newTestAllocator(t, "bench:run42:")
	ctx := context.Background()
	for _, conversation := range []string{"group:g1", "group:g2", "single:a:b"} {
		if _, err := allocator.Allocate(ctx, conversation, 3); err != nil {
			t.Fatalf("allocate %s: %v", conversation, err)
		}
	}
	// A key outside the prefix must survive.
	server.Set("agents_im:seq:group:prod", "999")

	deleted, err := allocator.Cleanup(ctx)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if deleted != 3 {
		t.Fatalf("deleted %d keys, want 3", deleted)
	}
	if server.Exists("bench:run42:group:g1") {
		t.Fatal("cleanup left a key behind")
	}
	if got, _ := server.Get("agents_im:seq:group:prod"); got != "999" {
		t.Fatalf("cleanup deleted a key outside its prefix: %q", got)
	}
	// The namespace restarts at 1 after cleanup (documented operator action).
	first, err := allocator.Allocate(ctx, "group:g1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if first != 1 {
		t.Fatalf("after cleanup first = %d, want 1", first)
	}
}

func TestKeyPrefixNormalization(t *testing.T) {
	cases := map[string]string{
		"":               DefaultKeyPrefix,
		"   ":            DefaultKeyPrefix,
		"agents_im:seq":  "agents_im:seq:",
		"agents_im:seq:": "agents_im:seq:",
		"  bench:r1:  ":  "bench:r1:",
		"weird/prefix":   "weird/prefix:",
	}
	for in, want := range cases {
		if got := NormalizeKeyPrefix(in); got != want {
			t.Fatalf("NormalizeKeyPrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSyncAtLeastRaisesOnly(t *testing.T) {
	allocator, server := newTestAllocator(t, "agents_im:seq:")
	ctx := context.Background()

	if _, err := allocator.Allocate(ctx, "group:g1", 3); err != nil {
		t.Fatalf("allocate: %v", err)
	}
	// Raise beyond the current counter.
	if err := allocator.SyncAtLeast(ctx, "group:g1", 10); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if got, _ := server.Get("agents_im:seq:group:g1"); got != "10" {
		t.Fatalf("counter = %q, want 10", got)
	}
	first, err := allocator.Allocate(ctx, "group:g1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if first != 11 {
		t.Fatalf("first after sync = %d, want 11", first)
	}
	// A lower target must not move the counter backwards.
	if err := allocator.SyncAtLeast(ctx, "group:g1", 5); err != nil {
		t.Fatalf("sync lower: %v", err)
	}
	first, err = allocator.Allocate(ctx, "group:g1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if first != 13 {
		t.Fatalf("first after lower sync = %d, want 13", first)
	}
	if err := allocator.SyncAtLeast(ctx, "group:g1", 0); err != nil {
		t.Fatalf("sync zero must be a no-op: %v", err)
	}
}

func TestSyncAtLeastFailsWhenRedisIsDown(t *testing.T) {
	allocator, server := newTestAllocator(t, "")
	server.Close()
	if err := allocator.SyncAtLeast(context.Background(), "group:g1", 10); err == nil {
		t.Fatal("sync must fail after Redis is gone")
	}
}
