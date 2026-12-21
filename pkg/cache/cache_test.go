package cache

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (f *fakeClock) now() time.Time          { return f.t }
func (f *fakeClock) advance(d time.Duration) { f.t = f.t.Add(d) }

func newTestCache(capacity int, ttl time.Duration) (*Cache, *fakeClock) {
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	c := New(capacity, ttl)
	c.SetClock(clock.now)
	return c, clock
}

func TestSetGet(t *testing.T) {
	c, _ := newTestCache(4, 0)
	c.Set("a", "1")
	if v, ok := c.Get("a"); !ok || v != "1" {
		t.Fatalf("Get(a) = %q, %v", v, ok)
	}
	if _, ok := c.Get("missing"); ok {
		t.Fatal("Get(missing) hit")
	}
	stats := c.Stats()
	if stats.Hits != 1 || stats.Misses != 1 || stats.Sets != 1 || stats.HitRate != 0.5 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestLRUEviction(t *testing.T) {
	c, _ := newTestCache(2, 0)
	c.Set("a", "1")
	c.Set("b", "2")
	if _, ok := c.Get("a"); !ok { // a becomes most recent
		t.Fatal("a missing")
	}
	c.Set("c", "3") // evicts b

	if _, ok := c.Get("b"); ok {
		t.Fatal("b should have been evicted")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a should have survived")
	}
	if got := c.Stats().Evictions; got != 1 {
		t.Fatalf("evictions = %d", got)
	}
}

func TestTTLExpiry(t *testing.T) {
	c, clock := newTestCache(4, time.Minute)
	c.Set("a", "1")

	clock.advance(30 * time.Second)
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a expired too early")
	}
	clock.advance(31 * time.Second)
	if _, ok := c.Get("a"); ok {
		t.Fatal("a should have expired")
	}
	stats := c.Stats()
	if stats.Expirations != 1 {
		t.Fatalf("expirations = %d", stats.Expirations)
	}
}

func TestSetWithTTLOverride(t *testing.T) {
	c, clock := newTestCache(4, time.Hour)
	c.SetWithTTL("short", "v", time.Second)
	c.SetWithTTL("eternal", "v", -1) // non-positive keeps default? no: explicit zero expiry
	clock.advance(2 * time.Second)

	if _, ok := c.Get("short"); ok {
		t.Fatal("short-lived entry survived")
	}
	// SetWithTTL with a non-positive ttl stores without expiry.
	if _, ok := c.Get("eternal"); !ok {
		t.Fatal("non-expiring entry expired")
	}
}

func TestDeleteAndLen(t *testing.T) {
	c, _ := newTestCache(4, 0)
	c.Set("a", "1")
	c.Set("b", "2")
	if c.Len() != 2 {
		t.Fatalf("Len = %d", c.Len())
	}
	if !c.Delete("a") {
		t.Fatal("Delete(a) = false")
	}
	if c.Delete("a") {
		t.Fatal("Delete(a) twice = true")
	}
	if c.Len() != 1 {
		t.Fatalf("Len = %d", c.Len())
	}
	if c.Capacity() != 4 {
		t.Fatalf("Capacity = %d", c.Capacity())
	}
}

func TestKeysMostRecentFirst(t *testing.T) {
	c, _ := newTestCache(4, 0)
	c.Set("a", "1")
	c.Set("b", "2")
	c.Set("c", "3")
	c.Get("a")

	keys := c.Keys()
	want := []string{"a", "c", "b"}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys = %v, want %v", keys, want)
		}
	}
}

func TestPeekDoesNotTouchStatsOrRecency(t *testing.T) {
	c, _ := newTestCache(2, 0)
	c.Set("a", "1")
	c.Set("b", "2")
	if v, ok := c.Peek("a"); !ok || v != "1" {
		t.Fatalf("Peek = %q, %v", v, ok)
	}
	if c.Stats().Hits != 0 {
		t.Fatal("Peek counted a hit")
	}
	c.Set("c", "3") // evicts a if Peek did not refresh it
	if _, ok := c.Get("a"); ok {
		t.Fatal("Peek refreshed recency")
	}
}

func TestPurge(t *testing.T) {
	c, _ := newTestCache(4, 0)
	c.Set("a", "1")
	c.Purge()
	if c.Len() != 0 {
		t.Fatalf("Len after purge = %d", c.Len())
	}
	if c.Stats().Sets != 1 {
		t.Fatal("purge discarded statistics")
	}
}

func TestZeroCapacity(t *testing.T) {
	c := New(0, 0)
	c.Set("a", "1")
	c.Set("b", "2")
	if c.Len() != 1 {
		t.Fatalf("Len = %d, want 1", c.Len())
	}
}
