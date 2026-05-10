// Package ring implements a consistent hashing ring with configurable
// virtual nodes for even key distribution.

package ring

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"sort"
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
}

// NewRing returns an empty ring with the given number of virtual nodes per
// physical node.
func NewRing(replicas int) *Ring {
	return &Ring{
		replicas: replicas,
		nodes:    make(map[string]struct{}),
	}
}

// AddNode inserts a physical node, creating replicas virtual nodes for it.
func (r *Ring) AddNode(node string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.nodes[node] = struct{}{}

	for i := 0; i < r.replicas; i++ {
		key := fmt.Sprintf("%s#%d", node, i)
		r.ring = append(r.ring, vnode{hash: hashKey(key), node: node})
	}
	sort.Slice(r.ring, func(i, j int) bool {
		return r.ring[i].hash < r.ring[j].hash
	})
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

	sort.Slice(r.ring, func(i, j int) bool {
		return r.ring[i].hash < r.ring[j].hash
	})
}

// Get returns the node responsible for key. The second result is false when
// the ring is empty.
func (r *Ring) Get(key string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	h := hashKey(key)
	idx := sort.Search(len(r.ring), func(i int) bool {
		return r.ring[i].hash >= h
	})
	if idx == len(r.ring) {
		idx = 0
	}
	return r.ring[idx].node, true
}

