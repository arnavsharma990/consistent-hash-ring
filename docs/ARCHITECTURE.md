# Architecture

How RingMesh is put together: the layers, the packages, the concurrency
model and the flow of a request. For the hashing math see
[DESIGN.md](DESIGN.md); for the HTTP surface see [API.md](API.md).

## System context

```mermaid
flowchart LR
    subgraph Clients
        UI["RingScope dashboard<br/>(browser)"]
        CLI["ringctl<br/>(offline CLI)"]
        SDK["Go library users"]
        OPS["operators / curl /<br/>Prometheus scraper"]
    end

    subgraph ringd["ringd - single Go binary"]
        direction TB
        API["HTTP API<br/>+ middleware"]
        CL["Cluster"]
        RING[("Consistent hash ring")]
        CACHES[("Per-node LRU+TTL caches")]
        REG["Metrics registry"]
    end

    UI -->|JSON over HTTP| API
    OPS -->|JSON + /metrics| API
    CLI -.->|no server needed| RING
    SDK --> RING
    API --> CL
    CL --> RING
    CL --> CACHES
    API --> REG
```

Three usage modes share one codebase:

1. **Library** - import the root `ring` package (or `pkg/cluster`) and embed it.
2. **Service** - run `ringd` for the API, dashboard and metrics.
3. **Static dashboard** - open `web/index.html` directly; the UI detects the
   missing API and runs a browser-side simulation instead.

## Package map

| Package | Responsibility | Depends on |
| --- | --- | --- |
| `ring` (root) | Hash ring, vnodes, weighted nodes, statistics, churn, bounded loads, snapshots | stdlib only |
| `pkg/cache` | Thread-safe LRU cache with TTL and counters | stdlib only |
| `pkg/metrics` | Counter/gauge/histogram registry with Prometheus text output | stdlib only |
| `pkg/cluster` | Node membership, health, zone-aware replica placement, failover, bounded routing, snapshots | `ring`, `cache`, `metrics` |
| `pkg/api` | HTTP routes, middleware, JSON encoding, embedded UI | `cluster`, `metrics`, `web` |
| `web` | Embedded dashboard assets (`go:embed`) | stdlib only |
| `cmd/ringd` | Server wiring: flags, seed topology, graceful shutdown | `api`, `cluster`, `metrics` |
| `cmd/ringctl` | Offline CLI: demo, get, simulate, bench, hash | `ring` |

The dependency graph is acyclic and points in one direction:
`cmd → api → cluster → {ring, cache, metrics}`. The root `ring` package never
imports a subpackage, so library users pay for nothing they do not use.

## Concurrency model

The system is read-mostly: routing happens per request, membership changes
happen rarely. Each exported type owns its state behind a mutex.

| Type | Lock | Operations |
| --- | --- | --- |
| `Ring` | `sync.RWMutex` | Reads (`Get`, `GetN`, `Locate`, `Nodes`, `Points`, …) share the read lock; mutations (`Add*`, `Remove*`) take the write lock and rebuild the sorted index |
| `Cluster` | `sync.RWMutex` | Routing/cache operations take the read lock; membership and health changes take the write lock |
| `Cache` | `sync.Mutex` | Every operation, including stats |
| `Counter`/`Gauge`/`Histogram` | own `sync.Mutex` | Metric updates |
| `Registry` | `sync.RWMutex` | Metric lookup vs. exposition |

**Lock hierarchy: `Cluster → Ring → Cache`.** No component ever calls
"upwards", so no cycle exists and deadlock is impossible by construction.
Two consequences shaped the code:

- Bounded-load ordering inside `Cluster` reads node cache sizes directly
  while holding the cluster read lock - it never calls back into a component
  that could take the cluster lock again.
- `Cluster.Route` computes the ring position, zone order, load order and
  status ranking in one pass under a single read lock, so a route is a
  consistent snapshot of the topology.

`Ring` methods never call user code, so a read lock is only ever held for the
duration of a hash + binary search.

## Ring invariants

Maintained by every mutation and asserted by the tests:

1. `len(hashes) == len(vnodes)` and `hashes` equals the vnode hashes in
   clockwise order.
2. Every vnode's node exists in the membership map, and the vnode count per
   node equals `replicas × weight`.
3. For any non-empty ring, `Get` returns a member node.
4. Adding or removing a node changes ownership only for keys on that node's
   arcs (verified statistically by the churn tests).
5. Snapshots round-trip to a ring with identical routing for every key.

## Placement pipeline

`Cluster.RouteN(key, n)` resolves a key in four stages:

```mermaid
sequenceDiagram
    participant C as Client
    participant A as Cluster.RouteN
    participant R as Ring
    participant Z as zone interleave
    participant B as bounded order
    participant S as status rank
    C->>A: Route(key, n)
    A->>R: Locate(key)
    R-->>A: hash, fraction, primary vnode
    A->>R: GetN(key, all nodes)
    R-->>A: candidates clockwise
    A->>Z: distinct zones first
    Z-->>A: zone-diverse order
    A->>B: nodes with spare capacity first
    B-->>A: load-aware order
    A->>S: up < draining < down
    S-->>A: final order
    A-->>C: primary + replicas + flags
```

1. **Ring order** - `GetN` yields all nodes clockwise from the key.
2. **Zone interleave** - the first occurrence of each zone is pulled forward,
   then remaining nodes; relative ring order is preserved within groups.
3. **Bounded order** (only when `LoadFactor > 1`) - nodes whose next request
   would exceed `loadFactor × average utilisation × capacity` move behind
   nodes with spare capacity.
4. **Status rank** - stable partition into `up`, `draining`, `down`.

The first `n` entries form the replica set. The first entry is the primary.
`Failover` is reported only when the raw ring primary is `down` and a
different node took over - zone reordering among healthy nodes is normal
placement, not failover.

### Why down nodes stay on the ring

Removing a failed node would remap its keys to the remaining nodes; when it
comes back, they would have to move again. Keeping it on the ring means its
keys are always *conceptually* its own - replicas serve them while it is
down, and recovery is instant and lossless. Draining is the graceful variant:
the node still serves existing keys but ranks last for new assignments.

## Cache data path

`PUT /api/v1/cache/{key}`:

```
API handler → Cluster.Put(key, value)
            → Route(key)              (placement snapshot)
            → for each healthy replica: node.Cache.Set(key, value)
            → 200 {stored:true, route}
```

`GET /api/v1/cache/{key}`:

```
API handler → Cluster.Get(key)
            → Route(key)
            → for each healthy replica in order:
                 value, hit := node.Cache.Get(key)
                 if hit: return {found, value, servedBy, fallback: rank>0}
            → 404 {found:false, route}
```

Reads fall back to replicas both when the primary misses and when it is
down, and report which replica served the read.

## HTTP layer

Middleware, outermost first:

```
recoverer → CORS → request ID → structured logging → mux
```

- **recoverer** turns panics into JSON 500s.
- **CORS** answers preflights and allows browser clients.
- **request ID** reuses an inbound `X-Request-Id` or generates one.
- **logging** emits one structured line per request with method, path,
  status, bytes, duration and request ID.

Routing uses Go 1.22 method patterns (`GET /api/v1/route`), so wrong methods
automatically produce correct 405s with `Allow` headers. Unknown `/api/`
paths return a JSON 404 instead of the SPA.

## Metrics

`pkg/metrics` is a minimal Prometheus-compatible registry:

| Metric | Type | Meaning |
| --- | --- | --- |
| `ringmesh_routes_total` | counter | Keys routed |
| `ringmesh_failovers_total` | counter | Routes where a replica took over |
| `ringmesh_bounded_skips_total` | counter | Routes reordered by bounded loads |
| `ringmesh_cache_hits_total` | counter | Cluster read hits |
| `ringmesh_cache_misses_total` | counter | Cluster read misses |
| `ringmesh_ring_mutations_total` | counter | Membership/weight/status changes |
| `ringmesh_route_duration_seconds` | histogram | Route latency |

`GET /metrics` renders them in the Prometheus text format, ready for
scraping.

## Dashboard

Single-page, zero-dependency vanilla JS (`web/app.js`) with two interchangeable
backends behind one interface:

- **LiveBackend** - `fetch` against `/api/v1/*` when served by `ringd`.
- **DemoBackend** - a browser mirror of the Go ring (MurmurHash64A in BigInt,
  virtual nodes, zone-aware routing, an in-memory replicated cache) used when
  no API is reachable, so the dashboard also works from `file://` or GitHub
  Pages.

The ring canvas draws exact ownership arcs plus the key/replica highlight;
all other panels are plain DOM updates driven by the same JSON shapes the API
returns.

## Snapshots

A ring is fully determined by `(replicas, hasher, seed, salt, nodes+weights)`.
A snapshot therefore stores configuration, not the thousands of vnode
positions:

```json
{
  "version": 1,
  "replicas": 150,
  "hasher": "sha256",
  "salt": "",
  "replicationFactor": 3,
  "nodes": [{"id": "cache-a", "weight": 1}]
}
```

A cluster snapshot embeds the ring snapshot plus node zones and health.
Restore validates the version, hasher and node IDs, then rebuilds
deterministically - the same snapshot always yields the same ring.

## Deployment

`ringd` is a single static binary; the dashboard is embedded, so nothing else
needs shipping. Configuration is flags only:

| Flag | Default | Meaning |
| --- | --- | --- |
| `-addr` | `:8080` | Listen address |
| `-replicas` | `150` | Virtual nodes per unit weight |
| `-rf` | `3` | Replication factor |
| `-capacity` | `1024` | Per-node cache capacity |
| `-ttl` | `0` | Cache entry TTL (0 = never) |
| `-load-factor` | `0` | Bounded-load factor (>1 enables) |
| `-nodes` | 5 demo nodes | Initial topology |
| `-zones` | 3 zones | Zones cycled across nodes |
| `-log-level` | `info` | `debug`/`info`/`warn`/`error` |

Graceful shutdown on SIGINT/SIGTERM drains in-flight requests with a 10 s
deadline.

## Extension points

- **Custom hashers** - implement `ring.Hasher` (or wrap a function with
  `ring.NewHasherFunc`).
- **Custom load sources** - `ring.NewBoundedRing` takes any `LoadFunc`.
- **Embedding** - `pkg/api.New` returns an `http.Handler`, so the API can be
  mounted under any path or combined with other services.
- **Alternative stores** - `cache.Cache` is the only store the cluster
  assumes; replacing it with a persistent backend is a contained change.
