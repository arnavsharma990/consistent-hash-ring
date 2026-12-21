package ring

import (
	"math"
	"testing"
)

func TestArcDistributionBalanced(t *testing.T) {
	r := NewRing(150)
	r.AddNodes("a", "b", "c", "d", "e")

	d := r.ArcDistribution()
	if len(d.Nodes) != 5 {
		t.Fatalf("nodes = %d, want 5", len(d.Nodes))
	}
	var sum float64
	for _, load := range d.Nodes {
		sum += load.Arc
		if math.Abs(load.Arc-load.Ideal) > 0.1 {
			t.Fatalf("node %s arc %.3f too far from ideal %.3f", load.Node, load.Arc, load.Ideal)
		}
	}
	if math.Abs(sum-1) > 1e-6 {
		t.Fatalf("arcs sum to %v, want 1", sum)
	}
	if d.BalanceScore < 90 {
		t.Fatalf("balance score = %.1f, want >= 90", d.BalanceScore)
	}
	if d.Entropy < 0.99 {
		t.Fatalf("entropy = %.4f, want >= 0.99", d.Entropy)
	}
	if d.ChiSquare != 0 {
		t.Fatalf("chi-square = %v for arc analysis, want 0", d.ChiSquare)
	}
}

func TestArcDistributionWeighted(t *testing.T) {
	r := NewRing(200)
	r.AddWeightedNode("heavy", 3)
	r.AddWeightedNode("medium", 2)
	r.AddNode("light")

	d := r.ArcDistribution()
	byNode := map[string]NodeLoad{}
	for _, load := range d.Nodes {
		byNode[load.Node] = load
	}
	if got := byNode["heavy"].Ideal; math.Abs(got-3.0/6.0) > 1e-9 {
		t.Fatalf("heavy ideal = %v, want 0.5", got)
	}
	for _, node := range []string{"heavy", "medium", "light"} {
		load := byNode[node]
		if math.Abs(load.Arc-load.Ideal) > 0.12 {
			t.Fatalf("%s arc %.3f vs ideal %.3f", node, load.Arc, load.Ideal)
		}
	}
}

func TestSampleDistribution(t *testing.T) {
	r := NewRing(120)
	r.AddNodes("a", "b", "c")

	d := r.SampleDistribution(20000)
	if d.Samples != 20000 {
		t.Fatalf("samples = %d", d.Samples)
	}
	var keys int64
	for _, load := range d.Nodes {
		keys += load.Keys
		if math.Abs(load.Share-load.Ideal) > 0.05 {
			t.Fatalf("node %s share %.3f vs ideal %.3f", load.Node, load.Share, load.Ideal)
		}
	}
	if keys != 20000 {
		t.Fatalf("owned keys = %d, want 20000", keys)
	}
	if d.DOF != 2 {
		t.Fatalf("dof = %d, want 2", d.DOF)
	}
	if d.ChiSquare <= 0 {
		t.Fatalf("chi-square = %v, want > 0", d.ChiSquare)
	}
	if d.BalanceScore < 90 {
		t.Fatalf("balance score = %.1f", d.BalanceScore)
	}
}

func TestDistributionFromKeys(t *testing.T) {
	r := NewRing(50)
	r.AddNodes("a", "b")

	keys := []string{"x", "y", "z"}
	d := r.Distribution(keys)
	if d.Samples != 3 {
		t.Fatalf("samples = %d, want 3", d.Samples)
	}
	var keysOwned int64
	for _, load := range d.Nodes {
		keysOwned += load.Keys
	}
	if keysOwned != 3 {
		t.Fatalf("owned = %d, want 3", keysOwned)
	}
}

func TestDistributionEmptyRing(t *testing.T) {
	r := NewRing(10)
	d := r.SampleDistribution(100)
	if len(d.Nodes) != 0 || d.BalanceScore != 0 || d.Samples != 100 {
		t.Fatalf("empty ring distribution = %+v", d)
	}
}

func TestDistributionSingleNode(t *testing.T) {
	r := NewRing(10)
	r.AddNode("solo")

	d := r.SampleDistribution(1000)
	if len(d.Nodes) != 1 {
		t.Fatalf("nodes = %d", len(d.Nodes))
	}
	load := d.Nodes[0]
	if load.Share != 1 {
		t.Fatalf("single node share = %v, want 1", load.Share)
	}
	if math.Abs(d.Entropy-1) > 1e-9 {
		t.Fatalf("entropy = %v, want 1", d.Entropy)
	}
	if d.DOF != 0 {
		t.Fatalf("dof = %d, want 0", d.DOF)
	}
}

func TestConfig(t *testing.T) {
	r := NewRing(7, WithSalt("tenant-a"), WithReplicationFactor(5), WithHasher(Murmur3{}))
	r.AddWeightedNode("n1", 3)
	r.AddNode("n2")

	c := r.Config()
	if c.Replicas != 7 || c.Hasher != "murmur3" || c.Salt != "tenant-a" ||
		c.ReplicationFactor != 5 || c.Nodes != 2 || c.Vnodes != 7*3+7 {
		t.Fatalf("config = %+v", c)
	}
}

func TestWeightAndNodeVnodes(t *testing.T) {
	r := NewRing(10)
	r.AddWeightedNode("n", 4)

	if got := r.Weight("n"); got != 4 {
		t.Fatalf("Weight = %d, want 4", got)
	}
	if got := r.NodeVnodes("n"); got != 40 {
		t.Fatalf("NodeVnodes = %d, want 40", got)
	}
	if got := r.Weight("missing"); got != 0 {
		t.Fatalf("Weight(missing) = %d, want 0", got)
	}
	if got := r.NodeVnodes("missing"); got != 0 {
		t.Fatalf("NodeVnodes(missing) = %d, want 0", got)
	}
}

func TestLocate(t *testing.T) {
	r := NewRing(50)
	r.AddNodes("a", "b", "c")

	loc, ok := r.Locate("user:42")
	if !ok {
		t.Fatal("Locate missed")
	}
	if node, _ := r.Get("user:42"); node != loc.Node {
		t.Fatalf("Locate node %q != Get node %q", loc.Node, node)
	}
	if got := r.Points()[loc.VnodeIndex]; got.Hash != loc.VnodeHash {
		t.Fatalf("vnode index does not match points: %+v vs %+v", loc, got)
	}
	if loc.VnodeHash-loc.KeyHash != loc.ClockwiseDistance {
		t.Fatalf("clockwise distance = %d, want %d", loc.ClockwiseDistance, loc.VnodeHash-loc.KeyHash)
	}

	// The owner is the first point clockwise from the key.
	pts := r.Points()
	want := pts[0]
	found := false
	for _, p := range pts {
		if p.Hash >= loc.KeyHash && (!found || p.Hash < want.Hash) {
			want = p
			found = true
		}
	}
	if want.Node != loc.Node {
		t.Fatalf("brute-force owner = %q, Locate = %q", want.Node, loc.Node)
	}

	if _, ok := NewRing(3).Locate("k"); ok {
		t.Fatal("Locate on empty ring succeeded")
	}
}

func TestGetNLocations(t *testing.T) {
	r := NewRing(20)
	r.AddNodes("a", "b", "c")

	locs := r.GetNLocations("key", 3)
	if len(locs) != 3 {
		t.Fatalf("locations = %d, want 3", len(locs))
	}
	names := r.GetN("key", 3)
	for i, loc := range locs {
		if loc.Node != names[i] {
			t.Fatalf("location %d = %q, want %q", i, loc.Node, names[i])
		}
	}
	if got := r.GetNLocations("key", 0); got != nil {
		t.Fatalf("GetNLocations(0) = %v, want nil", got)
	}
}

func TestCloneIsIndependent(t *testing.T) {
	r := NewRing(5)
	r.AddNode("a")
	c := r.Clone()

	c.AddNode("b")
	c.RemoveNode("a")

	if r.Len() != 1 || !r.HasNode("a") {
		t.Fatalf("original ring modified by clone: %v", r.Nodes())
	}
	if c.Len() != 1 || !c.HasNode("b") {
		t.Fatalf("clone = %v", c.Nodes())
	}
	if r.Vnodes() != 5 || c.Vnodes() != 5 {
		t.Fatalf("vnodes original=%d clone=%d", r.Vnodes(), c.Vnodes())
	}
}

func TestSaltChangesPositions(t *testing.T) {
	plain := NewRing(10)
	salted := NewRing(10, WithSalt("tenant"))
	plain.AddNode("a")
	salted.AddNode("a")

	if plain.Points()[0].Hash == salted.Points()[0].Hash {
		t.Fatal("salt did not change vnode hashes")
	}
	if salted.Salt() != "tenant" {
		t.Fatalf("Salt() = %q", salted.Salt())
	}
	if plain.Replicas() != 10 || plain.ReplicationFactor() != DefaultReplicationFactor {
		t.Fatalf("accessors = %d, %d", plain.Replicas(), plain.ReplicationFactor())
	}
}

func TestAddRemoveNodes(t *testing.T) {
	r := NewRing(3)
	r.AddNodes("a", "b", "c")
	if r.Len() != 3 {
		t.Fatalf("len = %d", r.Len())
	}
	r.RemoveNodes("a", "c")
	if r.Len() != 1 || !r.HasNode("b") {
		t.Fatalf("nodes = %v", r.Nodes())
	}
}

func TestPointsCopy(t *testing.T) {
	r := NewRing(2)
	r.AddNode("a")
	pts := r.Points()
	pts[0].Node = "mutated"
	if r.Points()[0].Node != "a" {
		t.Fatal("Points returned internal storage")
	}
}
