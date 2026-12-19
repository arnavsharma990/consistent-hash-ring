# consistent-hash-ring

A concurrent, weighted consistent hashing ring for Go, with zero dependencies.

```go
r := ring.NewRing(ring.DefaultReplicas)
r.AddWeightedNode("cache-a", 2)
r.AddNode("cache-b")

node, ok := r.Get("user:42") // cache-b, true
```

## Why consistent hashing

With plain modulo sharding (`hash(key) % N`), adding or removing one node
remaps almost every key. Consistent hashing places both keys and nodes on the
same circular hash space and assigns each key to the first node clockwise from
it, so a node change only moves the keys owned by that node.

## Features

- 64-bit ring space derived from SHA-256
- Configurable virtual nodes (replicas) per physical node
- Weighted nodes for heterogeneous capacity
- Clockwise lookup via binary search over cached, sorted hashes
- Replica reads (`GetN`) for redundancy-aware routing
- Safe for concurrent use (`RWMutex`)
- No dependencies outside the standard library

## Install

```sh
go get github.com/arnavsharma990/consistent-hash-ring
```

Requires Go 1.23+.

## Usage

```go
package main

import (
	"log"

	ring "github.com/arnavsharma990/consistent-hash-ring"
)

func main() {
	r := ring.NewRing(ring.DefaultReplicas)
	r.AddNode("cache-a")
	r.AddNode("cache-b")
	r.AddNode("cache-c")

	node, ok := r.Get("user:42")
	if !ok {
		log.Fatal("empty ring")
	}
	log.Printf("user:42 -> %s", node)

	// Replica reads: the next distinct nodes clockwise.
	for _, replica := range r.GetN("user:42", 2) {
		log.Printf("replica -> %s", replica)
	}
}
```

## API

| Method | Description |
| --- | --- |
| `NewRing(replicas int) *Ring` | Empty ring; non-positive replica counts fall back to `DefaultReplicas` |
| `AddNode(node string)` | Insert a node with weight 1 |
| `AddWeightedNode(node string, weight int)` | Insert a node owning `replicas * weight` virtual nodes |
| `RemoveNode(node string)` | Remove a node and all of its virtual nodes |
| `Get(key string) (string, bool)` | Node responsible for `key`; `false` on an empty ring |
| `GetN(key string, n int) []string` | Up to `n` distinct nodes clockwise from `key` |
| `Nodes() []string` | Physical nodes, sorted |
| `Len() int` | Number of physical nodes |
| `HasNode(node string) bool` | Membership check |
| `Vnodes() int` | Number of virtual nodes on the ring |
| `String() string` | Debug rendering of the ring |

## Design

**Ring space.** Keys and virtual node identifiers (`node#i`) are hashed with
SHA-256; the first 8 bytes, read big-endian, become the `uint64` position on
the ring.

**Virtual nodes and weights.** Each physical node occupies many points on the
ring instead of one. More points means a smoother share of the key space and
less variance when nodes join or leave. A weight of `w` multiplies the point
count, so a node with weight 4 owns roughly four times the keys of a weight-1
node.

**Lookup.** The sorted hash list is cached next to the ring, so `Get` is a
binary search (`sort.Search`) plus a wrap-around when the key hashes past the
last point. It never scans the ring linearly and allocates nothing.

**Replica reads.** `GetN` starts at the same position and walks clockwise,
deduplicating by physical node - the same primitive used for replica-aware
placement in caches and storage systems.

**Concurrency.** Reads (`Get`, `GetN`, `Nodes`, `Len`, `HasNode`, `Vnodes`,
`String`) hold a read lock; mutations rebuild the sorted index under the write
lock.

## Complexity

`V` = virtual nodes on the ring, `N` = physical nodes.

| Operation | Time |
| --- | --- |
| `AddNode` / `AddWeightedNode` / `RemoveNode` | O(V log V) |
| `Get` | O(log V) |
| `GetN` | O(log V + n) typical, O(V) worst case |
| `Nodes` | O(N log N) |
| `Len` / `HasNode` / `Vnodes` | O(1) |

## Benchmarks

Apple M1, Go 1.27, 150 replicas, 5 nodes:

```
cpu: Apple M1
BenchmarkGet-8   200000   150.3 ns/op   0 B/op   0 allocs/op
```

Run them yourself:

```sh
go test -run '^$' -bench . -benchmem
```

## Testing

```sh
go test -race ./...
go test -run '^$' -fuzz=FuzzRing -fuzztime=10s
```

The suite covers ordering, wrap-around, weights, concurrency and a fuzz
target that asserts a non-empty ring always resolves a key.

## Changelog

See [CHANGELOG.md](CHANGELOG.md).
