<div align="center">

<svg width="76" height="76" viewBox="0 0 64 64" fill="none" xmlns="http://www.w3.org/2000/svg">
  <defs>
    <linearGradient id="lg" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="#6ee7ff"/>
      <stop offset="1" stop-color="#8b7bff"/>
    </linearGradient>
  </defs>
  <circle cx="32" cy="32" r="21" fill="none" stroke="url(#lg)" stroke-width="7"
          stroke-dasharray="27 9 15 9 12 9" stroke-linecap="round"/>
  <circle cx="32" cy="32" r="5.5" fill="#6ee7ff"/>
  <circle cx="32" cy="11" r="4" fill="#8b7bff"/>
  <circle cx="50" cy="42" r="4" fill="#5ee2b0"/>
  <circle cx="14" cy="42" r="4" fill="#f6c85f"/>
</svg>

# RingMesh

**A consistent hashing toolkit and replicated in-memory cache cluster for Go** -
a production-shaped library, REST service, CLI and interactive dashboard, with
zero dependencies outside the standard library.

[![CI](https://github.com/arnavsharma990/consistent-hash-ring/actions/workflows/ci.yml/badge.svg)](https://github.com/arnavsharma990/consistent-hash-ring/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Dependencies](https://img.shields.io/badge/dependencies-zero-success)](#design-principles)
[![Tests](https://img.shields.io/badge/tests-race%20%2B%20fuzz%20%2B%20bench-brightgreen)](#testing-and-quality)

[Quick start](#quick-start) · [The Ring library](#the-ring-library) · [Cluster & cache](#the-cluster-service) · [HTTP API](#http-api) · [Dashboard](#the-ringscope-dashboard) · [Architecture](docs/ARCHITECTURE.md) · [Design notes](docs/DESIGN.md)

</div>

---

## Why consistent hashing

Modulo sharding (`hash(key) % N`) is the simplest way to spread keys over `N`
nodes - and the worst when `N` changes. Adding one node remaps **almost every
key**, emptying caches and forcing mass re-reads from the backing store.

Consistent hashing places keys *and* nodes on the same circular hash space and
assigns each key to the first node clockwise from it. Adding or removing a node
only moves the keys that node owns - about `1/N` of the keyspace - while
everything else stays exactly where it was.

RingMesh takes that idea from a textbook exercise to an operational toolkit:

- a **concurrency-safe ring library** with weighted nodes, replica reads,
  pluggable hashers, exact arc statistics, churn measurement and snapshots;
- a **replicated cache cluster** with zone-aware placement, health-aware
  failover, bounded-load routing and per-node LRU+TTL stores;
- a **REST API** with Prometheus metrics and a **single-binary deployment**;
- the **RingScope dashboard** for visualising and experimenting with the ring;
- a **CLI** for routing, churn simulation and benchmarks without a server.

<div align="center">
  <img src="docs/images/dashboard-overview.jpeg" alt="RingScope dashboard overview" width="900">
  <br>
  <sub>The RingScope dashboard: live ring topology, load distribution and health.</sub>
</div>

---

## Table of contents

- [Quick start](#quick-start)
- [The Ring library](#the-ring-library)
- [The cluster service](#the-cluster-service)
- [HTTP API](#http-api)
- [The RingScope dashboard](#the-ringscope-dashboard)
- [CLI reference](#cli-reference)
- [Architecture](#architecture)
- [Design principles](#design-principles)
- [Performance](#performance)
- [Testing and quality](#testing-and-quality)
- [Project layout](#project-layout)
- [Documentation](#documentation)
- [Roadmap](#roadmap)
- [Contributing](#contributing)

---

## Quick start

**Requirements:** Go 1.23 or newer. Nothing else - no external dependencies,
no database, no build step for the dashboard.

```bash
git clone https://github.com/arnavsharma990/consistent-hash-ring.git
cd consistent-hash-ring

# Everything at once: API + dashboard + 5 demo nodes
make run

# or directly
go run ./cmd/ringd -addr :8080
```

Open <http://localhost:8080> - the dashboard connects to the live API and shows
the seeded five-node ring.

Prefer the terminal?

```bash
go run ./cmd/ringctl demo          # ASCII ring + load statistics
go run ./cmd/ringctl get -key user:42
go run ./cmd/ringctl simulate -add cache-f -keys 100000
go run ./cmd/ringctl bench -iters 1000000
```

Docker:

```bash
docker build -t ringmesh .
docker run --rm -p 8080:8080 ringmesh
```

## The Ring library

The root package is a standalone, dependency-free consistent hash ring.

```go
package main

import (
	"fmt"

	ring "github.com/arnavsharma990/consistent-hash-ring"
)

func main() {
	r := ring.NewRing(ring.DefaultReplicas)
	r.AddWeightedNode("cache-a", 2) // twice the ring share
	r.AddNode("cache-b")
	r.AddNode("cache-c")

	// Primary owner of a key.
	node, ok := r.Get("user:42")
	fmt.Println(node, ok)

	// Replica reads: the next distinct nodes clockwise.
	fmt.Println(r.GetN("user:42", 3))

	// Full geometric location: hash, owning vnode, distance.
	loc, _ := r.Locate("user:42")
	fmt.Printf("%s at %.4f%% of the ring\n", loc.Node, loc.KeyFraction*100)

	// Exact per-node share of the circle, no sampling needed.
	dist := r.ArcDistribution()
	fmt.Printf("balance score: %.1f/100\n", dist.BalanceScore)
}
```

### Core API

| Method | Description |
| --- | --- |
| `NewRing(replicas int, opts ...Option) *Ring` | Empty ring; non-positive replica counts fall back to `DefaultReplicas` |
| `AddNode(node string)` / `AddNodes(...string)` | Insert nodes with weight 1 |
| `AddWeightedNode(node string, weight int)` | Insert a node owning `replicas × weight` virtual nodes |
| `RemoveNode(node string)` / `RemoveNodes(...string)` | Remove nodes and all of their virtual nodes |
| `Get(key string) (string, bool)` | Primary owner; `false` on an empty ring. Zero allocations |
| `GetN(key string, n int) []string` | Up to `n` distinct nodes clockwise |
| `Locate(key string) (Location, bool)` | Hash, owner, vnode index and clockwise distance |
| `GetNLocations(key string, n int) []Location` | The same, for every replica |
| `Points() []VnodePoint` | Every virtual node in clockwise order (for visualisation) |
| `Nodes() []string` | Physical nodes, sorted |
| `Len() int` / `Vnodes() int` | Physical node / virtual node counts |
| `HasNode(node string) bool` / `Weight(node string) int` | Membership and weight |
| `Clone() *Ring` | Deep copy, shares the immutable hasher |
| `Config() RingConfig` | Current settings and size |
| `String() string` | Debug rendering |

### Analysis API

| Method | Description |
| --- | --- |
| `ArcDistribution() Distribution` | Exact ownership shares from vnode spacing |
| `Distribution(keys []string) Distribution` | Empirical ownership over given keys |
| `SampleDistribution(n int) Distribution` | Empirical ownership over `n` synthetic keys |
| `MeasureChurn(before, after *Ring, keys []string) ChurnReport` | How many keys move between two rings, with per-node losses and gains |
| `Snapshot() Snapshot` / `Restore(Snapshot) (*Ring, error)` | Serialise/rebuild a ring |
| `WriteSnapshot(io.Writer)` / `LoadSnapshot(io.Reader)` | JSON snapshot round trip |

`Distribution` reports per-node share, ideal share, error and arc, plus
standard deviation, max deviation, a 0-100 balance score, chi-square with
degrees of freedom and normalised Shannon entropy.

### Options

```go
r := ring.NewRing(200,
	ring.WithHasher(ring.Murmur3{Seed: 7}), // sha256 (default), fnv1a, murmur3, ketama
	ring.WithSalt("tenant-acme"),           // isolate a ring namespace
	ring.WithReplicationFactor(3),          // metadata for GetN callers
)
```

### Bounded loads

Plain consistent hashing can still send a hot key to an already-saturated
node. `BoundedRing` implements *consistent hashing with bounded loads*: walk
clockwise past any node above `loadFactor × average utilisation` and fall back
to the least-utilised candidate when everything is full.

```go
loads := map[string]int{"cache-a": 120}
b := ring.NewBoundedRing(r, 1.25, func(node string) (load, capacity int) {
	return loads[node], 1000
})
node, _ := b.Get("hot:key")
```

## The cluster service

`pkg/cluster` turns the ring into a replicated cache cluster:

- **Zone-aware replication** - `GetN` candidates are interleaved so the first
  replicas land in distinct zones whenever possible.
- **Health-aware failover** - a down node stays on the ring (so recovery is
  free of remapping), but reads and writes skip it and prefer replicas.
  Draining nodes serve existing keys but rank last for new assignments.
- **Bounded-load routing** - optional; hot nodes are skipped once they exceed
  the load factor.
- **Replicated stores** - every node holds an LRU cache with TTL: writes fan
  out to all healthy replicas, reads fall back to replicas on a miss.
- **Snapshots** - export/import the full ring and node metadata as JSON.

## HTTP API

`ringd` serves the JSON API, the dashboard and Prometheus metrics on one port.

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/api/v1/health` | Liveness, version, uptime |
| `GET` | `/api/v1/info` | Build and runtime configuration |
| `GET` | `/api/v1/ring` | Ring config + nodes |
| `GET` | `/api/v1/ring/points` | Every vnode position for visualisation |
| `POST` | `/api/v1/ring/nodes` | Add `{id, zone, weight}` |
| `PATCH` | `/api/v1/ring/nodes/{id}` | Change `weight` and/or `status` |
| `DELETE` | `/api/v1/ring/nodes/{id}` | Remove a node |
| `GET` | `/api/v1/route?key=&n=` | Primary + replicas for a key |
| `GET` | `/api/v1/distribution?samples=` | Sampled load distribution |
| `GET` | `/api/v1/simulate?mode=&node=&weight=&keys=` | Churn simulation |
| `GET` | `/api/v1/stats` | Cluster health, distribution, cache stats |
| `GET` | `/api/v1/bench?iters=` | In-process lookup benchmark |
| `PUT/GET/DELETE` | `/api/v1/cache/{key}` | Cache through the cluster |
| `GET` | `/api/v1/export` / `POST /api/v1/import` | Ring snapshot round trip |
| `GET` | `/metrics` | Prometheus text exposition |

```bash
curl "localhost:8080/api/v1/route?key=user:42&n=3"
curl -X POST localhost:8080/api/v1/ring/nodes -d '{"id":"cache-f","zone":"zone-2","weight":2}'
curl -X PUT localhost:8080/api/v1/cache/user:42 -d '{"value":"alice"}'
curl localhost:8080/metrics | grep ringmesh
```

The full reference, with every response shape, lives in
[docs/API.md](docs/API.md).

## The RingScope dashboard

A zero-dependency dashboard embedded in the server binary - and able to run
fully client-side (the `web/` folder opens as a static site, e.g. on GitHub
Pages, with an in-browser ring simulation).

| Overview | Router |
| --- | --- |
| ![Overview](docs/images/dashboard-overview.jpeg) | ![Router](docs/images/dashboard-router.jpeg) |

| Topology | Playground |
| --- | --- |
| ![Topology](docs/images/dashboard-topology.jpeg) | ![Playground](docs/images/dashboard-playground.jpeg) |

| Cache |
| --- |
| ![Cache](docs/images/dashboard-cache.jpeg) |

- **Overview** - stat cards, animated ring canvas with hover tooltips, share
  vs ideal bars, health chips.
- **Topology** - node table with inline weight editing, fail/drain/recover
  actions, add-node form, import/export.
- **Router** - resolve any key, see the replica set and its exact position on
  the ring.
- **Playground** - simulate adding/removing a node and measure how many keys
  move against the ideal expectation, before and after rings side by side.
- **Cache** - PUT/GET/DELETE through the cluster with served-by, replica
  fallback and an operation log.

## CLI reference

```
ringctl demo       Visualise a ring as an ASCII strip with load statistics
ringctl get        Route a key to its primary and replicas
ringctl simulate   Measure key movement for an add or remove operation
ringctl bench      Micro-benchmark ring lookups
ringctl hash       Hash a key with a chosen hash function
```

```bash
ringctl demo -nodes cache-a,cache-b,cache-c -weights 2,1,1
ringctl get -nodes a,b,c -key session:991 -n 3
ringctl simulate -add cache-f -weight 2 -keys 200000
ringctl bench -nodes a,b,c,d,e -iters 2000000
ringctl hash -hasher murmur3 "user:42"
```

## Architecture

```mermaid
flowchart LR
    subgraph Clients
        UI["RingScope dashboard"]
        CLI["ringctl CLI"]
        SDK["Go library users"]
    end

    subgraph ringd["ringd - single binary"]
        direction TB
        API["HTTP API<br/>middleware: recovery, CORS,<br/>request IDs, structured logs"]
        CL["Cluster<br/>zone-aware replicas · failover<br/>bounded loads · snapshots"]
        R[("Consistent<br/>hash ring")]
        N1[("Node cache A<br/>LRU + TTL")]
        N2[("Node cache B<br/>LRU + TTL")]
        N3[("Node cache C<br/>LRU + TTL")]
        MET["Prometheus registry"]

        API --> CL
        CL --> R
        CL --> N1 & N2 & N3
        API --> MET
    end

    UI --> API
    CLI -. offline .-> R
    SDK --> R
```

- **Single writer, many readers** - the ring is guarded by a `sync.RWMutex`;
  lookups take a read lock and are allocation-free.
- **Lock hierarchy** `Cluster → Ring → Cache` - no reverse edges, so the
  system is deadlock-free by construction.
- **Failover without remapping** - health is orthogonal to ring membership;
  a recovered node immediately receives its old keys again.
- **Embedded UI** - `go:embed` ships the dashboard inside the binary.

The deep dive is in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Design principles

1. **Zero dependencies.** Only the Go standard library - easier audits,
   smaller supply-chain risk, no version conflicts for embedders.
2. **Correct concurrency first.** Every exported type documents its locking
   contract, and the entire test suite runs under `-race`.
3. **Honest statistics.** Balance is measured exactly from vnode spacing, not
   guessed from a sample; sampling-based numbers report their sample size.
4. **Deterministic placement.** Hashing is pure and salted per ring, so the
   same node set always produces the same ring - snapshots need only store
   configuration, not megabytes of positions.
5. **Observable by default.** Metrics, structured logs, request IDs and a
   dashboard are part of the product, not an afterthought.

The hashing math, balance score, chi-square and churn expectation formulas are
derived in [docs/DESIGN.md](docs/DESIGN.md).

## Performance

Apple M1, Go 1.27, ring of 5 nodes × 150 replicas (`go test -bench . -benchmem`):

| Benchmark | ns/op | allocs/op | Notes |
| --- | ---: | ---: | --- |
| `Get` | 65.9 | 0 | binary search over cached hashes |
| `Get` (parallel, 8 P) | 102.2 | 0 | read-lock contention only |
| `GetN(3)` | 128.1 | 1 | allocates the result slice |
| `Locate` | 79.7 | 0 | full geometric location |
| `AddNode` (600 → 750 vnodes) | 4.35 ms | 303 | full re-sort on membership change |
| `RemoveNode` | 3.25 µs | 1 | filter + re-sort |
| `ArcDistribution` | 7.98 µs | 2 | exact ring statistics |

Hasher throughput: Murmur3 4.8 ns/op · FNV-1a 8.6 ns/op · SHA-256 54.8 ns/op ·
Ketama/MD5 131 ns/op.

Membership changes are rare compared to lookups, so the ring deliberately
keeps lookups O(log V) and allocation-free at the cost of an O(V log V)
rebuild on mutation. Incremental vnode insertion is on the [roadmap](#roadmap).

## Testing and quality

```bash
make test     # go test ./...
make race     # go test -race ./...
make fuzz     # 10s of fuzzing per fuzz target
make bench    # benchmarks with allocation reporting
make cover    # HTML coverage report
```

- Unit tests for every package, including HTTP-level tests against the real
  handler and concurrency/churn stress tests.
- Fuzz targets for ring invariants (`FuzzRing`), snapshot round trips
  (`FuzzSnapshot`) and bounded placement (`FuzzBoundedRing`).
- A benchmark assertion pins `Get` at zero allocations.
- `go vet` and a gofmt check run in CI on every push.

## Project layout

```
consistent-hash-ring/
├── ring.go hash.go options.go stats.go churn.go bounded.go snapshot.go errors.go
├── *_test.go                 # library tests, fuzz targets, benchmarks
├── pkg/
│   ├── cluster/              # zone-aware replicated placement, failover, snapshots
│   ├── cache/                # LRU + TTL cache with statistics
│   ├── metrics/              # Prometheus-compatible registry
│   └── api/                  # HTTP server, handlers, middleware, tests
├── cmd/
│   ├── ringd/                # server daemon
│   └── ringctl/              # offline CLI
├── web/                      # RingScope dashboard (embedded, zero-dependency)
├── docs/                     # architecture, design, API reference, benchmarks
├── .github/workflows/        # CI
├── Dockerfile
└── Makefile
```

## Documentation

| Document | Contents |
| --- | --- |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Layers, packages, concurrency model, request flow |
| [docs/DESIGN.md](docs/DESIGN.md) | Consistent hashing math, vnodes, statistics, snapshots |
| [docs/API.md](docs/API.md) | Complete HTTP API reference |
| [docs/BENCHMARKS.md](docs/BENCHMARKS.md) | Benchmark methodology and results |
| [CHANGELOG.md](CHANGELOG.md) | Release history |

## Roadmap

- [ ] Incremental vnode insertion (O(log V) membership updates)
- [ ] Gossip protocol between real cluster nodes
- [ ] Persistent cache backend (WAL + snapshotting)
- [ ] Key-level TTL overrides and cache warming
- [ ] OpenTelemetry tracing
- [ ] Dashboard dark/light theme toggle

## Contributing

Contributions are welcome - see [CONTRIBUTING.md](CONTRIBUTING.md) and the
[Code of Conduct](CODE_OF_CONDUCT.md). Good first issues are labelled in the
issue tracker.

## License

MIT - see [LICENSE](LICENSE).

<div align="center">
<sub>Built with Go, the standard library, and a lot of ring diagrams.</sub>
</div>
