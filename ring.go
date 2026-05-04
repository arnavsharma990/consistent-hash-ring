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

