package ring

import (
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

