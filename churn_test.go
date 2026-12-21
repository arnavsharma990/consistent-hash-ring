package ring

import (
	"math"
	"testing"
)

func testKeys(n int) []string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = "key:" + itoa(i)
	}
	return keys
}

func TestChurnAddingNodeMovesExpectedShare(t *testing.T) {
	before := NewRing(150)
	before.AddNodes("a", "b", "c", "d", "e")
	after := before.Clone()
	after.AddNode("f")

	rep := MeasureChurn(before, after, testKeys(20000))
	if rep.Keys != 20000 || rep.Moved+rep.Stayed != rep.Keys {
		t.Fatalf("report accounting = %+v", rep)
	}
	// Adding a sixth equal node should move about 1/6 of the keys.
	if math.Abs(rep.Movement-1.0/6.0) > 0.04 {
		t.Fatalf("movement = %.4f, want ~0.1667", rep.Movement)
	}
	if math.Abs(rep.Theoretical-1.0/6.0) > 1e-9 {
		t.Fatalf("theoretical = %.4f, want 1/6", rep.Theoretical)
	}
	if gained := rep.PerNode["f"].Gained; gained != int64(rep.Moved) {
		t.Fatalf("new node gained %d, moved %d", gained, rep.Moved)
	}
}

func TestChurnRemovingNode(t *testing.T) {
	before := NewRing(150)
	before.AddNodes("a", "b", "c", "d")
	after := before.Clone()
	after.RemoveNode("b")

	rep := MeasureChurn(before, after, testKeys(20000))
	if math.Abs(rep.Movement-0.25) > 0.04 {
		t.Fatalf("movement = %.4f, want ~0.25", rep.Movement)
	}
	if lost := rep.PerNode["b"].Lost; lost == 0 || rep.PerNode["b"].Gained != 0 {
		t.Fatalf("removed node movement = %+v", rep.PerNode["b"])
	}
}

func TestChurnNoChange(t *testing.T) {
	r := NewRing(20)
	r.AddNodes("a", "b")
	rep := MeasureChurn(r, r.Clone(), testKeys(1000))
	if rep.Moved != 0 || rep.Movement != 0 || rep.Stayed != 1000 {
		t.Fatalf("report = %+v", rep)
	}
}

func TestChurnEmptyInputs(t *testing.T) {
	r := NewRing(10)
	r.AddNode("a")

	if rep := MeasureChurn(r, r, nil); rep.Movement != 0 || rep.PerNode == nil {
		t.Fatalf("empty keys report = %+v", rep)
	}
	empty := NewRing(10)
	if rep := MeasureChurn(empty, r, testKeys(100)); rep.Moved != 0 {
		t.Fatalf("empty ring report = %+v", rep)
	}
}

func TestChurnWeightIncrease(t *testing.T) {
	before := NewRing(100)
	before.AddNodes("a", "b")
	after := NewRing(100)
	after.AddWeightedNode("a", 3)
	after.AddNode("b")

	rep := MeasureChurn(before, after, testKeys(10000))
	if rep.Movement <= 0 {
		t.Fatalf("weight increase moved no keys: %+v", rep)
	}
	if rep.Theoretical <= 0 {
		t.Fatalf("theoretical = %v", rep.Theoretical)
	}
}
