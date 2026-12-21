// Package ring implements a consistent hashing ring with configurable
// virtual nodes for even key distribution.
//
// A Ring maps keys onto a circular 64-bit hash space. Each physical node is
// represented by many virtual nodes (replicas) spread around the circle, and
// a key belongs to the first virtual node clockwise from it. Adding or
// removing a node therefore only moves the keys that node owns, instead of
// remapping the whole keyspace as modulo sharding does.
//
// Ring is safe for concurrent use. Zero-value Rings are not usable; build
// one with NewRing.
package ring

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// DefaultReplicas is the number of virtual nodes created per physical node.
const DefaultReplicas = 150

// DefaultReplicationFactor is the replica count assumed when none is
// configured.
const DefaultReplicationFactor = 3

// vnode is a single point on the hash ring.
type vnode struct {
	hash uint64
	node string
}

// nodeInfo is the per-physical-node bookkeeping kept alongside the ring.
type nodeInfo struct {
	id     string
	weight int
	vnodes int
}

// Ring is a consistent hashing ring. It is safe for concurrent use.
type Ring struct {
	mu                sync.RWMutex
	replicas          int
	hasher            Hasher
	salt              string
	replicationFactor int
	nodes             map[string]*nodeInfo
	ring              []vnode
	hashes            []uint64
}

// NewRing returns an empty ring with the given number of virtual nodes per
// physical node. Non-positive replica counts fall back to DefaultReplicas.
// Options may override the replicas, the hasher, the vnode salt or the
// replication factor metadata.
func NewRing(replicas int, opts ...Option) *Ring {
	if replicas <= 0 {
		replicas = DefaultReplicas
	}
	r := &Ring{
		replicas:          replicas,
		hasher:            SHA256{},
		replicationFactor: DefaultReplicationFactor,
		nodes:             make(map[string]*nodeInfo),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Replicas reports the number of virtual nodes created per unit of weight.
func (r *Ring) Replicas() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.replicas
}

// ReplicationFactor reports the configured replica count metadata.
func (r *Ring) ReplicationFactor() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.replicationFactor
}

// HasherName reports the name of the configured hasher.
func (r *Ring) HasherName() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.hasher.Name()
}

// Salt reports the vnode namespace salt.
func (r *Ring) Salt() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.salt
}

// hashKey maps an arbitrary key onto the 64-bit ring space with the ring's
// hasher. Callers must hold at least a read lock.
func (r *Ring) hashKey(key string) uint64 {
	return r.hasher.Sum64(key)
}

// vnodeKey builds the identifier hashed for the i-th virtual node of node.
func (r *Ring) vnodeKey(node string, i int) string {
	if r.salt == "" {
		return fmt.Sprintf("%s#%d", node, i)
	}
	return fmt.Sprintf("%s/%s#%d", r.salt, node, i)
}

// AddNode inserts a physical node with a single weight of virtual nodes.
func (r *Ring) AddNode(node string) {
	r.AddWeightedNode(node, 1)
}

// AddNodes inserts several physical nodes, each with weight 1.
func (r *Ring) AddNodes(nodes ...string) {
	for _, node := range nodes {
		r.AddNode(node)
	}
}

// AddWeightedNode inserts a physical node owning weight replicas of virtual
// nodes, so heavier nodes receive a proportionally larger share of keys.
// Non-positive weights are treated as 1. Adding an existing node is a no-op,
// and empty node identifiers are ignored.
func (r *Ring) AddWeightedNode(node string, weight int) {
	if node == "" {
		return
	}
	if weight < 1 {
		weight = 1
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.nodes[node]; ok {
		return
	}
	r.nodes[node] = &nodeInfo{id: node, weight: weight}

	for i := 0; i < r.replicas*weight; i++ {
		r.ring = append(r.ring, vnode{hash: r.hashKey(r.vnodeKey(node, i)), node: node})
	}
	r.nodes[node].vnodes = r.replicas * weight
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

// RemoveNodes deletes several physical nodes.
func (r *Ring) RemoveNodes(nodes ...string) {
	for _, node := range nodes {
		r.RemoveNode(node)
	}
}

// rebuild sorts the ring and refreshes the cached hashes. Callers must hold
// the write lock.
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

// search returns the index of the first virtual node at or after hash h,
// wrapping to 0 past the end of the ring. Callers must hold at least a read
// lock and the ring must be non-empty.
func (r *Ring) search(h uint64) int {
	idx := sort.Search(len(r.hashes), func(i int) bool {
		return r.hashes[i] >= h
	})
	if idx == len(r.hashes) {
		idx = 0
	}
	return idx
}

// Get returns the node responsible for key. The second result is false when
// the ring is empty.
func (r *Ring) Get(key string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if len(r.ring) == 0 {
		return "", false
	}
	return r.ring[r.search(r.hashKey(key))].node, true
}

// Location describes where a key lands on the ring.
type Location struct {
	// Node is the physical node owning the key.
	Node string `json:"node"`
	// KeyHash is the key's position on the ring.
	KeyHash uint64 `json:"keyHash"`
	// KeyFraction is KeyHash mapped onto [0, 1).
	KeyFraction float64 `json:"keyFraction"`
	// VnodeHash is the position of the virtual node that owns the key.
	VnodeHash uint64 `json:"vnodeHash"`
	// VnodeIndex is the owning virtual node's index in clockwise order.
	VnodeIndex int `json:"vnodeIndex"`
	// ClockwiseDistance is the ring distance from the key to its owner,
	// in ring units (0 to 2^64-1).
	ClockwiseDistance uint64 `json:"clockwiseDistance"`
}

// HashFraction maps a 64-bit ring position onto [0, 1) for visualisation
// and reporting. The two-step division avoids uint64 overflow and keeps
// full float precision.
func HashFraction(h uint64) float64 {
	return float64(h) / float64(uint64(1)<<63) / 2
}

// Locate resolves key like Get but returns the full geometric location,
// which is useful for visualisation and debugging.
func (r *Ring) Locate(key string) (Location, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if len(r.ring) == 0 {
		return Location{}, false
	}
	h := r.hashKey(key)
	idx := r.search(h)
	owner := r.ring[idx]
	return Location{
		Node:              owner.node,
		KeyHash:           h,
		KeyFraction:       HashFraction(h),
		VnodeHash:         owner.hash,
		VnodeIndex:        idx,
		ClockwiseDistance: owner.hash - h,
	}, true
}

// GetN returns up to n distinct nodes responsible for key, walking the ring
// clockwise.
func (r *Ring) GetN(key string, n int) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if n <= 0 || len(r.ring) == 0 {
		return nil
	}
	n = min(n, len(r.nodes))

	idx := r.search(r.hashKey(key))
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

// GetNLocations resolves key to up to n distinct nodes clockwise, returning
// the full Location of the first virtual node of each node encountered.
func (r *Ring) GetNLocations(key string, n int) []Location {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if n <= 0 || len(r.ring) == 0 {
		return nil
	}
	n = min(n, len(r.nodes))

	h := r.hashKey(key)
	idx := r.search(h)
	seen := make(map[string]struct{}, n)
	out := make([]Location, 0, n)
	for i := 0; i < len(r.ring) && len(out) < n; i++ {
		pos := (idx + i) % len(r.ring)
		v := r.ring[pos]
		if _, ok := seen[v.node]; ok {
			continue
		}
		seen[v.node] = struct{}{}
		out = append(out, Location{
			Node:              v.node,
			KeyHash:           h,
			VnodeHash:         v.hash,
			VnodeIndex:        pos,
			ClockwiseDistance: v.hash - h,
		})
	}
	return out
}

// VnodePoint is one virtual node as exposed for visualisation or analysis.
type VnodePoint struct {
	Hash  uint64 `json:"hash"`
	Node  string `json:"node"`
	Index int    `json:"index"` // position in clockwise order
}

// Points returns a copy of every virtual node on the ring in clockwise
// order.
func (r *Ring) Points() []VnodePoint {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]VnodePoint, len(r.ring))
	for i, v := range r.ring {
		out[i] = VnodePoint{Hash: v.hash, Node: v.node, Index: i}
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

// Weight reports the weight of node, or 0 when node is not on the ring.
func (r *Ring) Weight(node string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()

	info, ok := r.nodes[node]
	if !ok {
		return 0
	}
	return info.weight
}

// NodeVnodes reports the number of virtual nodes owned by node.
func (r *Ring) NodeVnodes(node string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()

	info, ok := r.nodes[node]
	if !ok {
		return 0
	}
	return info.vnodes
}

// Vnodes reports the number of virtual nodes currently on the ring.
func (r *Ring) Vnodes() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.ring)
}

// Clone returns a deep copy of the ring, sharing the hasher implementation.
func (r *Ring) Clone() *Ring {
	r.mu.RLock()
	defer r.mu.RUnlock()

	c := &Ring{
		replicas:          r.replicas,
		hasher:            r.hasher,
		salt:              r.salt,
		replicationFactor: r.replicationFactor,
		nodes:             make(map[string]*nodeInfo, len(r.nodes)),
		ring:              slices.Clone(r.ring),
		hashes:            slices.Clone(r.hashes),
	}
	for id, info := range r.nodes {
		cp := *info
		c.nodes[id] = &cp
	}
	return c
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
