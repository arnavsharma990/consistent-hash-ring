package ring

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestAddNodeCreatesVnodes(t *testing.T) {
	r := NewRing(10)
	r.AddNode("alpha")
	if got := len(r.ring); got != 10 {
		t.Fatalf("vnodes = %d, want 10", got)
	}

	r.AddNode("beta")
	if got := len(r.ring); got != 20 {
		t.Fatalf("vnodes = %d, want 20", got)
	}
	if got := len(r.nodes); got != 2 {
		t.Fatalf("nodes = %d, want 2", got)
	}
}

func TestGetStable(t *testing.T) {
	r := NewRing(50)
	for _, node := range []string{"a", "b", "c"} {
		r.AddNode(node)
	}

	for _, key := range []string{"user:1", "user:2", "session:42", "cache:key"} {
		first, ok := r.Get(key)
		if !ok {
			t.Fatalf("Get(%q) missed", key)
		}
		second, _ := r.Get(key)
		if first != second {
			t.Fatalf("Get(%q) unstable: %q != %q", key, first, second)
		}
	}
}

func TestGetNWrapAround(t *testing.T) {
	r := NewRing(20)
	for _, node := range []string{"a", "b", "c"} {
		r.AddNode(node)
	}

	got := r.GetN("key", 2)
	if len(got) != 2 || got[0] == got[1] {
		t.Fatalf("GetN(key, 2) = %v, want two distinct nodes", got)
	}
	if all := r.GetN("key", 5); len(all) != 3 {
		t.Fatalf("GetN(key, 5) = %v, want all 3 nodes", all)
	}
}

func TestNodesAfterChurn(t *testing.T) {
	r := NewRing(5)
	r.AddNode("c")
	r.AddNode("a")
	r.AddNode("b")
	r.RemoveNode("a")

	got := r.Nodes()
	if len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Fatalf("Nodes() = %v, want [b c]", got)
	}
	if r.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", r.Len())
	}
}

func TestConcurrentAccess(t *testing.T) {
	r := NewRing(10)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			node := string(rune('a' + i))
			r.AddNode(node)
			r.Get("key")
			r.GetN("key", 2)
			r.RemoveNode(node)
		}(i)
	}
	wg.Wait()

	if r.Len() != 0 {
		t.Fatalf("Len() = %d after churn, want 0", r.Len())
	}
}

func TestNewRingDefaultsReplicas(t *testing.T) {
	for _, replicas := range []int{0, -3} {
		r := NewRing(replicas)
		if r.replicas != DefaultReplicas {
			t.Fatalf("NewRing(%d).replicas = %d, want %d",
				replicas, r.replicas, DefaultReplicas)
		}
	}
}

func TestRemoveNode(t *testing.T) {
	r := NewRing(4)
	r.AddNode("a")
	r.AddNode("b")
	r.RemoveNode("a")

	if got := len(r.ring); got != 4 {
		t.Fatalf("vnodes = %d, want 4", got)
	}
	for _, v := range r.ring {
		if v.node != "b" {
			t.Fatalf("unexpected node %q on ring", v.node)
		}
	}
	r.RemoveNode("missing") // no-op
}

func TestString(t *testing.T) {
	r := NewRing(1)
	r.AddNode("only")

	got := r.String()
	if !strings.HasPrefix(got, "Ring(nodes=1, vnodes=1, [only@") {
		t.Fatalf("String() = %q", got)
	}
}

func TestAddNodeDuplicate(t *testing.T) {
	r := NewRing(4)
	r.AddNode("a")
	r.AddNode("a")

	if got := len(r.ring); got != 4 {
		t.Fatalf("vnodes = %d after duplicate add, want 4", got)
	}
	if got := r.Len(); got != 1 {
		t.Fatalf("Len() = %d, want 1", got)
	}
}

func BenchmarkGet(b *testing.B) {
	r := NewRing(100)
	for _, node := range []string{"a", "b", "c", "d", "e"} {
		r.AddNode(node)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Get("user:42")
	}
}

func TestGetSingleNode(t *testing.T) {
	r := NewRing(3)
	r.AddNode("solo")

	for _, key := range []string{"a", "b", "c"} {
		if got, ok := r.Get(key); !ok || got != "solo" {
			t.Fatalf("Get(%q) = %q, %v; want solo, true", key, got, ok)
		}
	}
}

func TestGetNBounds(t *testing.T) {
	r := NewRing(3)
	r.AddNode("a")

	if got := r.GetN("k", 0); got != nil {
		t.Fatalf("GetN(k, 0) = %v, want nil", got)
	}
	if got := r.GetN("k", -1); got != nil {
		t.Fatalf("GetN(k, -1) = %v, want nil", got)
	}
	if got := r.GetN("k", 5); len(got) != 1 {
		t.Fatalf("GetN(k, 5) = %v, want 1 node", got)
	}
}

func TestAddWeightedNode(t *testing.T) {
	r := NewRing(10)
	r.AddWeightedNode("heavy", 3)
	r.AddNode("light")

	if got := r.Vnodes(); got != 40 {
		t.Fatalf("vnodes = %d, want 40", got)
	}
	if !r.HasNode("heavy") || r.HasNode("missing") {
		t.Fatal("HasNode returned the wrong answer")
	}

	r.AddWeightedNode("heavy", 5) // already present: no-op
	if got := r.Vnodes(); got != 40 {
		t.Fatalf("vnodes after duplicate = %d, want 40", got)
	}
}

func TestAddWeightedNodeFloorsWeight(t *testing.T) {
	r := NewRing(5)
	r.AddWeightedNode("node", 0)

	if got := r.Vnodes(); got != 5 {
		t.Fatalf("vnodes = %d, want 5", got)
	}
}

func TestWeightedOwnership(t *testing.T) {
	r := NewRing(50)
	r.AddWeightedNode("heavy", 4)
	r.AddNode("light")

	const keys = 2000
	heavy := 0
	for i := 0; i < keys; i++ {
		if node, ok := r.Get(fmt.Sprintf("key-%d", i)); ok && node == "heavy" {
			heavy++
		}
	}
	if heavy < keys*7/10 {
		t.Fatalf("heavy node owns %d/%d keys, want >= 70%%", heavy, keys)
	}
}

func FuzzRing(f *testing.F) {
	f.Add("node-a", "node-b", "key")
	f.Fuzz(func(t *testing.T, a, b, key string) {
		r := NewRing(4)
		r.AddNode(a)
		r.AddNode(b)
		r.Get(key)
		r.GetN(key, 3)
		r.RemoveNode(a)

		if _, ok := r.Get(key); !ok && r.Len() > 0 {
			t.Fatal("non-empty ring returned no node")
		}
	})
}
