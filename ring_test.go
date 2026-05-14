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

