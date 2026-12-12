package cache

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestLRUEvictionByEntriesAndBytes(t *testing.T) {
	c := NewLRU[string, string](3, 20, time.Minute)
	c.Set("a", "1", 8, 0)
	c.Set("b", "2", 8, 0)
	// Access "a" so "b" becomes LRU
	if v, ok := c.Get("a"); !ok || v != "1" {
		t.Fatalf("expected hit for a, got %q %v", v, ok)
	}
	// Adding "c" (8 bytes) pushes total to 24 > 20, evicting "b"
	c.Set("c", "3", 8, 0)

	if _, ok := c.Get("b"); ok {
		t.Fatalf("expected b to be evicted due to byte cap")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatalf("expected a to remain")
	}
	if _, ok := c.Get("c"); !ok {
		t.Fatalf("expected c to remain")
	}

	// Oversized entry (> maxBytes) is not stored
	c.Set("huge", "x", 100, 0)
	if _, ok := c.Get("huge"); ok {
		t.Fatalf("expected oversized item not to be cached")
	}

	// Entry count cap: currently 2 entries (16 bytes), add 2 tiny entries -> maxEntries=3 evicts LRU
	c.Set("d", "4", 1, 0)
	c.Set("e", "5", 1, 0)
	st := c.Stats()
	if st.Entries != 3 {
		t.Fatalf("expected 3 entries after eviction, got %d", st.Entries)
	}
	if st.Evictions == 0 || st.Hits == 0 || st.Misses == 0 {
		t.Fatalf("expected non-zero stats: %+v", st)
	}
}

func TestLRUTTLExpirationAndDeleteFunc(t *testing.T) {
	c := NewLRU[string, int](16, 0, 25*time.Millisecond)
	c.Set("short", 42, 8, 25*time.Millisecond)
	c.Set("keep:1", 1, 8, time.Minute)
	c.Set("drop:2", 2, 8, time.Minute)

	if v, ok := c.Get("short"); !ok || v != 42 {
		t.Fatalf("expected short hit immediately, got %d %v", v, ok)
	}
	time.Sleep(40 * time.Millisecond)
	if _, ok := c.Get("short"); ok {
		t.Fatalf("expected short to expire after TTL")
	}

	c.DeleteFunc(func(k string) bool {
		return len(k) > 4 && k[:5] == "drop:"
	})
	if _, ok := c.Get("drop:2"); ok {
		t.Fatalf("expected drop:2 to be deleted")
	}
	if _, ok := c.Get("keep:1"); !ok {
		t.Fatalf("expected keep:1 to remain")
	}
	c.Clear()
	if st := c.Stats(); st.Entries != 0 || st.UsedBytes != 0 {
		t.Fatalf("expected empty cache after Clear, got %+v", st)
	}
}

func TestLRUConcurrentAccess(t *testing.T) {
	c := NewLRU[string, int](64, 4096, time.Second)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				k := fmt.Sprintf("k-%d", (id*7+i)%80)
				c.Set(k, i, 16, 0)
				c.Get(k)
			}
		}(g)
	}
	wg.Wait()
	if st := c.Stats(); st.Entries > 64 {
		t.Fatalf("entries exceeded max: %d", st.Entries)
	}
}
