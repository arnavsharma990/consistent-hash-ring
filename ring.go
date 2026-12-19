// Package ring implements a consistent hashing ring with configurable
// virtual nodes for even key distribution.

package ring

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// DefaultReplicas is the number of virtual nodes created per physical node.
const DefaultReplicas = 150

// vnode is a single point on the hash ring.
type vnode struct {
	hash uint64
	node string
}

// hashKey maps an arbitrary key onto the 64-bit ring space.
func hashKey(key string) uint64 {
	sum := sha256.Sum256([]byte(key))
	return binary.BigEndian.Uint64(sum[:8])
}

// Ring is a consistent hashing ring. It is safe for concurrent use.
type Ring struct {
	mu       sync.RWMutex
	replicas int
	nodes    map[string]struct{}
	ring     []vnode
	hashes   []uint64
}

// NewRing returns an empty ring with the given number of virtual nodes per
// physical node.
func NewRing(replicas int) *Ring {
	if replicas <= 0 {
		replicas = DefaultReplicas
	}
	return &Ring{
		replicas: replicas,
		nodes:    make(map[string]struct{}),
	}
}

// AddNode inserts a physical node with a single weight of virtual nodes.
func (r *Ring) AddNode(node string) {
	r.AddWeightedNode(node, 1)
}

// AddWeightedNode inserts a physical node owning weight replicas of virtual
// nodes, so heavier nodes receive a proportionally larger share of keys.
// Non-positive weights are treated as 1. Adding an existing node is a no-op.
func (r *Ring) AddWeightedNode(node string, weight int) {
	if weight < 1 {
		weight = 1
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.nodes[node]; ok {
		return
	}
	r.nodes[node] = struct{}{}

	for i := 0; i < r.replicas*weight; i++ {
		key := fmt.Sprintf("%s#%d", node, i)
		r.ring = append(r.ring, vnode{hash: hashKey(key), node: node})
	}
	r.rebuild()
}

// RemoveNode deletes a physical node and all of its virtual nodes.
func (r *Ring) RemoveNode(node string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.nodes[node]; !ok {
		return
	}
	delete(r.nodes, node)

	filtered := r.ring[:0]
	for _, v := range r.ring {
		if v.node != node {
			filtered = append(filtered, v)
		}
	}
	r.ring = filtered
	r.rebuild()
}

// rebuild sorts the ring and refreshes the cached hashes.
func (r *Ring) rebuild() {
	slices.SortFunc(r.ring, func(a, b vnode) int {
		if a.hash < b.hash {
			return -1
		}
		if a.hash > b.hash {
			return 1
		}
		return 0
	})
	r.hashes = make([]uint64, 0, len(r.ring))
	for _, v := range r.ring {
		r.hashes = append(r.hashes, v.hash)
	}
}

// Get returns the node responsible for key. The second result is false when
// the ring is empty.
func (r *Ring) Get(key string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if len(r.ring) == 0 {
		return "", false
	}

	h := hashKey(key)
	idx := sort.Search(len(r.hashes), func(i int) bool {
		return r.hashes[i] >= h
	})
	if idx == len(r.hashes) {
		idx = 0
	}
	return r.ring[idx].node, true
}

// GetN returns up to n distinct nodes responsible for key, walking the ring
// clockwise.
func (r *Ring) GetN(key string, n int) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if n <= 0 || len(r.ring) == 0 {
		return nil
	}

	h := hashKey(key)
	idx := sort.Search(len(r.hashes), func(i int) bool {
		return r.hashes[i] >= h
	})

	seen := make(map[string]struct{}, n)
	out := make([]string, 0, n)
	for i := 0; i < len(r.ring) && len(out) < n; i++ {
		v := r.ring[(idx+i)%len(r.ring)]
		if _, ok := seen[v.node]; ok {
			continue
		}
		seen[v.node] = struct{}{}
		out = append(out, v.node)
	}
	return out
}

// Nodes returns the physical nodes currently on the ring, sorted.
func (r *Ring) Nodes() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]string, 0, len(r.nodes))
	for node := range r.nodes {
		out = append(out, node)
	}
	sort.Strings(out)
	return out
}

// Len reports the number of physical nodes on the ring.
func (r *Ring) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.nodes)
}

// HasNode reports whether node is on the ring.
func (r *Ring) HasNode(node string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	_, ok := r.nodes[node]
	return ok
}

// Vnodes reports the number of virtual nodes currently on the ring.
func (r *Ring) Vnodes() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.ring)
}

// String renders the ring as a sorted list of virtual node hashes.
func (r *Ring) String() string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	parts := make([]string, len(r.ring))
	for i, v := range r.ring {
		parts[i] = fmt.Sprintf("%s@%d", v.node, v.hash)
	}
	return fmt.Sprintf("Ring(nodes=%d, vnodes=%d, [%s])",
		len(r.nodes), len(r.ring), strings.Join(parts, ", "))
}
