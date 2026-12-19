# Changelog

## v0.2.0

- Weighted nodes: `AddWeightedNode` — a node's share of the ring scales with its weight.
- Introspection helpers: `HasNode` and `Vnodes`.
- Fuzz target for ring invariants and a weighted-ownership test.
- Rewritten README with design notes, API reference and benchmarks.

## v0.1.0

- Consistent hashing ring with configurable virtual nodes.
- Binary-search lookups with cached, sorted ring hashes.
- Replica reads via `GetN` and concurrency-safe access.
