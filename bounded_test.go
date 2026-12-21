package ring

import "testing"

func TestBoundedRingPlainOrderWithoutCapacity(t *testing.T) {
	r := NewRing(50)
	r.AddNodes("a", "b", "c")
	b := NewBoundedRing(r, 1.25, func(string) (int, int) { return 0, 0 })

	for _, key := range []string{"k1", "k2", "k3"} {
		want, _ := r.Get(key)
		if got, ok := b.Get(key); !ok || got != want {
			t.Fatalf("Get(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestBoundedRingSkipsSaturatedNode(t *testing.T) {
	r := NewRing(1)
	r.AddNodes("a", "b")

	// Force deterministic ring order: find a key owned by "a".
	var key string
	for i := 0; i < 1000; i++ {
		candidate := "key:" + itoa(i)
		if owner, _ := r.Get(candidate); owner == "a" {
			key = candidate
			break
		}
	}
	if key == "" {
		t.Fatal("no key owned by a")
	}

	loads := map[string]int{"a": 100, "b": 0}
	b := NewBoundedRing(r, 1.25, func(node string) (int, int) {
		return loads[node], 10
	})
	if got, _ := b.Get(key); got != "b" {
		t.Fatalf("Get(%q) = %q, want b after a saturated", key, got)
	}
	if got := b.GetN(key, 2); len(got) != 2 || got[0] != "b" {
		t.Fatalf("GetN = %v, want b first", got)
	}
}

func TestBoundedRingAllSaturatedPicksLeastLoaded(t *testing.T) {
	r := NewRing(1)
	r.AddNodes("a", "b")
	loads := map[string]int{"a": 9, "b": 3}
	b := NewBoundedRing(r, 1.0, func(node string) (int, int) { return loads[node], 10 })

	got, ok := b.Get("anything")
	if !ok || got != "b" {
		t.Fatalf("Get = %q, %v; want b", got, ok)
	}
}

func TestBoundedRingEmpty(t *testing.T) {
	b := NewBoundedRing(NewRing(10), 1.25, nil)
	if got, ok := b.Get("k"); ok || got != "" {
		t.Fatalf("Get on empty = %q, %v", got, ok)
	}
	if got := b.GetN("k", 2); got != nil {
		t.Fatalf("GetN on empty = %v", got)
	}
}

func TestBoundedRingLoadFactorClamp(t *testing.T) {
	b := NewBoundedRing(NewRing(10), 0.5, nil)
	if got := b.LoadFactor(); got != 1 {
		t.Fatalf("LoadFactor = %v, want 1", got)
	}
	b.SetLoadFactor(2)
	if got := b.LoadFactor(); got != 2 {
		t.Fatalf("LoadFactor = %v, want 2", got)
	}
	b.SetLoadFactor(-1)
	if got := b.LoadFactor(); got != 1 {
		t.Fatalf("LoadFactor = %v, want 1", got)
	}
}

func TestBoundedRingCapacityWeighted(t *testing.T) {
	r := NewRing(1)
	r.AddNodes("small", "big")
	caps := map[string]int{"small": 1, "big": 100}
	loads := map[string]int{"small": 1, "big": 1}
	b := NewBoundedRing(r, 1.25, func(node string) (int, int) {
		return loads[node], caps[node]
	})

	// The small node is at 100% utilisation, the big one at 1%; the small
	// node should be skipped regardless of clockwise order.
	for i := 0; i < 50; i++ {
		if got, _ := b.Get("key:" + itoa(i)); got == "small" {
			// Only acceptable if every candidate was checked and the
			// fallback chose it, which cannot happen here since big
			// has spare capacity.
			t.Fatalf("key %d assigned to saturated small node", i)
		}
	}
}
