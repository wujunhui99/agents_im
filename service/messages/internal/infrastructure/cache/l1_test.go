package cache_test

import (
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/cache"
)

func TestL1DisabledWhenTTLIsZero(t *testing.T) {
	disabled := cache.NewL1[string](0, 10)
	if disabled != nil {
		t.Fatal("ttl=0 must disable the cache (nil adapter)")
	}
	if disabled.Enabled() {
		t.Fatal("nil adapter must report disabled")
	}
	if value, ok := disabled.Get("k"); ok || value != "" {
		t.Fatalf("nil adapter must miss, got %q/%v", value, ok)
	}
	disabled.Put("k", "v") // must not panic
	if disabled.Len() != 0 {
		t.Fatal("nil adapter must hold nothing")
	}
}

func TestL1StoresAndExpires(t *testing.T) {
	adapter := cache.NewL1[string](20*time.Millisecond, 2)
	if !adapter.Enabled() {
		t.Fatal("expected an enabled adapter")
	}
	adapter.Put("a", "1")
	adapter.Put("b", "2")
	if value, ok := adapter.Get("a"); !ok || value != "1" {
		t.Fatalf("Get(a) = %q/%v", value, ok)
	}
	adapter.Put("c", "3")
	if adapter.Len() != 2 {
		t.Fatalf("len = %d, want bounded by capacity 2", adapter.Len())
	}
	if _, ok := adapter.Get("b"); ok {
		t.Fatal("least recently used entry must be evicted")
	}

	time.Sleep(40 * time.Millisecond)
	if _, ok := adapter.Get("a"); ok {
		t.Fatal("expired entry must miss")
	}
}

func TestL1Delete(t *testing.T) {
	adapter := cache.NewL1[int](time.Minute, 10)
	adapter.Put("k", 7)
	if value, ok := adapter.Get("k"); !ok || value != 7 {
		t.Fatalf("Get = %d/%v", value, ok)
	}
	adapter.Delete("k")
	if _, ok := adapter.Get("k"); ok {
		t.Fatal("deleted entry must miss")
	}
}
