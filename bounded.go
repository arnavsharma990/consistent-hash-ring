package ring

// LoadFunc reports the current load and capacity of a node. Load is the
// number of in-flight requests already assigned to it; capacity is its
// relative ability to absorb work (0 means unlimited).
type LoadFunc func(node string) (load, capacity int)

// BoundedRing implements consistent hashing with bounded loads: a key is
// assigned to the first node clockwise that has spare capacity, falling back
// to the least-utilised node when every candidate is saturated. This keeps a
// hot spot from overwhelming one node while preserving the ring's locality.
type BoundedRing struct {
	ring       *Ring
	loadFactor float64
	load       LoadFunc
}

// NewBoundedRing wraps r with bounded-load placement. loadFactor is the
// multiple of average utilisation a node may reach before keys skip it
// (1.25 is the value recommended by the algorithm's authors); values <= 1
// are clamped to 1. load must be non-nil.
func NewBoundedRing(r *Ring, loadFactor float64, load LoadFunc) *BoundedRing {
	if loadFactor <= 1 {
		loadFactor = 1
	}
	if load == nil {
		load = func(string) (int, int) { return 0, 0 }
	}
	return &BoundedRing{ring: r, loadFactor: loadFactor, load: load}
}

// Ring returns the underlying consistent hashing ring.
func (b *BoundedRing) Ring() *Ring { return b.ring }

// LoadFactor returns the configured bound.
func (b *BoundedRing) LoadFactor() float64 { return b.loadFactor }

// SetLoadFactor updates the bound. Values <= 1 are clamped to 1.
func (b *BoundedRing) SetLoadFactor(f float64) {
	if f <= 1 {
		f = 1
	}
	b.loadFactor = f
}

// Get returns the node responsible for key under bounded-load placement.
// The second result is false when the ring is empty.
func (b *BoundedRing) Get(key string) (string, bool) {
	nodes := b.ring.GetN(key, b.ring.Len())
	if len(nodes) == 0 {
		return "", false
	}
	return b.pick(nodes), true
}

// GetN returns up to n distinct nodes for key under bounded-load placement,
// in clockwise order, skipping saturated nodes where possible.
func (b *BoundedRing) GetN(key string, n int) []string {
	nodes := b.ring.GetN(key, b.ring.Len())
	if n <= 0 || len(nodes) == 0 {
		return nil
	}
	out := make([]string, 0, min(n, len(nodes)))
	remaining := append([]string(nil), nodes...)
	for len(out) < n && len(remaining) > 0 {
		choice := b.pick(remaining)
		out = append(out, choice)
		next := remaining[:0]
		for _, node := range remaining {
			if node != choice {
				next = append(next, node)
			}
		}
		remaining = next
	}
	return out
}

// pick selects the first candidate within the load bound, or the
// least-utilised candidate when all are saturated.
func (b *BoundedRing) pick(candidates []string) string {
	var (
		totalLoad, totalCapacity int
		loads                    = make(map[string]int, len(candidates))
		caps                     = make(map[string]int, len(candidates))
	)
	for _, node := range candidates {
		load, capacity := b.load(node)
		loads[node], caps[node] = load, capacity
		totalLoad += load
		totalCapacity += capacity
	}

	// Per-node allowance: the bound times the cluster-wide average
	// utilisation, scaled by the node's capacity. Capacity 0 means the
	// node does not report capacity and is treated as always available
	// under the flat average.
	avgUtil := 0.0
	if totalCapacity > 0 {
		avgUtil = float64(totalLoad+1) / float64(totalCapacity)
	}

	for _, node := range candidates {
		capacity := caps[node]
		if capacity == 0 && totalCapacity == 0 {
			return node // no capacity data: plain ring order
		}
		allowance := b.loadFactor * avgUtil * float64(capacity)
		if capacity > 0 && float64(loads[node]+1) <= allowance {
			return node
		}
	}

	// All saturated: choose the least-utilised candidate.
	best, bestUtil := candidates[0], -1.0
	for _, node := range candidates {
		util := float64(loads[node]) / float64(max(1, caps[node]))
		if bestUtil < 0 || util < bestUtil {
			best, bestUtil = node, util
		}
	}
	return best
}
