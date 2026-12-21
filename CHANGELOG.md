# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## v0.3.0

The project grows from a ring library into a full consistent hashing toolkit
and replicated cache cluster.

### Added - core ring

- Functional options: `WithHasher`, `WithReplicas`, `WithSalt`,
  `WithReplicationFactor`.
- Pluggable hashers: `SHA256` (default), `Murmur3` (seedable), `FNV1a`,
  `Ketama` (memcached-compatible MD5 points) and `NewHasherFunc`.
- `Locate`/`GetNLocations` with full geometric key positions,
  `HashFraction`, `Points`, `Clone`, `AddNodes`/`RemoveNodes`, `Weight`,
  `NodeVnodes`, `Replicas`, `ReplicationFactor`, `HasherName`, `Salt`.
- Exact arc-based load analysis (`ArcDistribution`), sampled distributions
  (`Distribution`, `SampleDistribution`) with balance score, chi-square, DOF
  and entropy.
- Churn measurement between ring versions (`MeasureChurn`, `ChurnReport`).
- Consistent hashing with bounded loads (`BoundedRing`).
- JSON snapshots with validation (`Snapshot`, `Restore`, `WriteSnapshot`,
  `LoadSnapshot`) preserving hasher seeds and salts.
- Sentinel errors `ErrUnknownHasher`, `ErrUnsupportedSnapshot`,
  `ErrEmptyNodeID`, `ErrNodeNotFound`.

### Added - cluster & service

- `pkg/cluster`: zone-aware replica placement, health states
  (`up`/`draining`/`down`), failover, bounded-load routing, replicated cache
  reads/writes, aggregate statistics, snapshots.
- `pkg/cache`: LRU cache with TTL, injectable clock and hit/miss statistics.
- `pkg/metrics`: dependency-free Prometheus-compatible counters, gauges and
  histograms.
- `pkg/api`: JSON REST API (ring administration, routing, distribution,
  churn simulation, cache operations, snapshots, benchmarks), middleware
  (recovery, CORS, request IDs, structured logging), Prometheus endpoint and
  the embedded dashboard.
- `cmd/ringd`: server daemon with seed topology, log levels and graceful
  shutdown.
- `cmd/ringctl`: offline CLI for ring demos, routing, churn simulation,
  benchmarking and hashing.
- `web/`: RingScope dashboard - zero-dependency SPA with ring visualisation,
  topology management, key router, churn playground and cache console; runs
  live against the API or fully client-side as a static page.

### Changed

- `AddWeightedNode` ignores empty node identifiers.
- `GetN` and `GetNLocations` cap allocation at the number of physical nodes.

### Fixed

- Snapshots now preserve the Murmur3 seed, so restored rings route
  identically.
- Negative replica counts in route requests no longer panic.

### Testing

- Unit tests for every package, HTTP handler tests, concurrency/churn stress
  tests, fuzz targets for ring invariants, snapshots and bounded placement,
  and benchmarks including a zero-allocation assertion for `Get`.

## v0.2.0

- Weighted nodes: `AddWeightedNode` - a node's share of the ring scales with its weight.
- Introspection helpers: `HasNode` and `Vnodes`.
- Fuzz target for ring invariants and a weighted-ownership test.
- Rewritten README with design notes, API reference and benchmarks.

## v0.1.0

- Consistent hashing ring with configurable virtual nodes.
- Binary-search lookups with cached, sorted ring hashes.
- Replica reads via `GetN` and concurrency-safe access.
