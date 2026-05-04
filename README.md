# consistent-hash-ring

A small consistent hashing ring in Go with configurable virtual nodes.

Keys are hashed with SHA-256 onto a 64-bit ring; each physical node is
expanded into `DefaultReplicas` virtual nodes so keys spread evenly and
rebalancing after a node change only moves the affected keys.

## Layout

- `ring.go` - ring implementation
- `ring_test.go` - unit tests

## Design

- `NewRing(replicas)` builds an empty ring.
- `AddNode` / `RemoveNode` manage physical nodes and their virtual nodes.
- `Get` finds the first virtual node clockwise from a key's hash.

