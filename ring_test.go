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

