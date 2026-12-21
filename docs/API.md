# HTTP API reference

`ringd` serves this JSON API alongside the dashboard and metrics on the same
port (default `:8080`). All request and response bodies are JSON unless noted.

```bash
go run ./cmd/ringd -addr :8080
# or
make run
```

## Conventions

- Timestamps are RFC 3339. Durations that appear in JSON are strings such as
  `"1h2m3s"`; numeric durations end in `Seconds`.
- 64-bit ring positions are emitted as JSON numbers plus their `[0,1)`
  fraction (`keyFraction`) for clients whose numbers are 53-bit floats.
- Errors use this envelope with a matching HTTP status:

```json
{"error": {"code": "not_found", "message": "cluster: node not found: cache-z"}}
```

| Code | Status | Meaning |
| --- | --- | --- |
| `invalid_request` | 400 | Malformed JSON, unknown field, bad parameter |
| `invalid_snapshot` | 400 | Snapshot version/hasher/node validation failed |
| `not_found` | 404 | Unknown API path or missing resource |
| `conflict` | 409 | Duplicate node |
| `internal` | 500 | Unexpected server error |

Every response carries `X-Request-Id` (echoed from the request if provided).

---

## Health and metadata

### `GET /api/v1/health`

```json
{
  "status": "ok",
  "version": "0.3.0",
  "commit": "dd78b03",
  "uptime": "1h2m3s",
  "mode": "live"
}
```

### `GET /api/v1/info`

Runtime configuration of the process.

```json
{
  "version": "0.3.0",
  "commit": "dd78b03",
  "started": "2026-12-21T10:00:00Z",
  "uptimeSeconds": 3723.5,
  "replicas": 150,
  "replicationFactor": 3,
  "nodeCapacity": 1024,
  "loadFactor": 0
}
```

---

## Ring administration

### `GET /api/v1/ring`

Ring configuration plus every node.

```json
{
  "config": {
    "replicas": 150,
    "hasher": "sha256",
    "salt": "",
    "replicationFactor": 3,
    "nodes": 5,
    "vnodes": 750
  },
  "nodes": [
    {
      "id": "cache-a",
      "zone": "zone-1",
      "weight": 1,
      "status": "up",
      "vnodes": 150,
      "items": 12,
      "capacity": 1024,
      "stats": {
        "hits": 41, "misses": 9, "sets": 12, "deletes": 0,
        "evictions": 0, "expirations": 0,
        "items": 12, "capacity": 1024, "hitRate": 0.82
      }
    }
  ]
}
```

### `GET /api/v1/ring/points`

Every virtual node in clockwise order - used by the dashboard's ring canvas.
`fraction` is the position in `[0, 1)`.

```json
{
  "points": [
    {"node": "cache-c", "fraction": 0.00123, "index": 0},
    {"node": "cache-a", "fraction": 0.00456, "index": 1}
  ],
  "vnodes": 750
}
```

### `POST /api/v1/ring/nodes`

Adds a node. `weight` defaults to 1, `zone` to `"default"`.

```bash
curl -X POST localhost:8080/api/v1/ring/nodes \
  -H 'content-type: application/json' \
  -d '{"id":"cache-f","zone":"zone-2","weight":2}'
```

`201 Created` with the new node object (same shape as an element of `nodes`).
`409` if the node already exists, `400` for an empty id.

### `PATCH /api/v1/ring/nodes/{id}`

Changes weight and/or health status. At least one field is required.

```bash
curl -X PATCH localhost:8080/api/v1/ring/nodes/cache-a \
  -d '{"status":"down"}'

curl -X PATCH localhost:8080/api/v1/ring/nodes/cache-a \
  -d '{"weight":3}'
```

`status` is one of `up`, `draining`, `down`. Returns the updated node (`200`),
`404` for unknown nodes, `400` for an invalid status.

### `DELETE /api/v1/ring/nodes/{id}`

Removes the node and its virtual nodes. `204 No Content` on success, `404`
when absent.

### `GET /api/v1/nodes`

The node list alone (`[]NodeInfo`), handy for polling.

---

## Routing and analysis

### `GET /api/v1/route?key=...&n=...`

Placement for a key. `n` defaults to the configured replication factor.

```bash
curl 'localhost:8080/api/v1/route?key=user:42&n=3'
```

```json
{
  "key": "user:42",
  "primary": "cache-b",
  "replicas": [
    {"node": "cache-b", "zone": "zone-2", "status": "up", "primary": true},
    {"node": "cache-a", "zone": "zone-1", "status": "up", "primary": false},
    {"node": "cache-c", "zone": "zone-3", "status": "up", "primary": false}
  ],
  "zones": ["zone-2", "zone-1", "zone-3"],
  "keyHash": 16879443282065980770,
  "keyFraction": 0.9150364538380895,
  "failover": false,
  "bounded": false
}
```

`key` is required (`400` otherwise).

### `GET /api/v1/distribution?samples=...`

Empirical key distribution over `samples` synthetic keys (default 10 000,
capped at 1 000 000).

```json
{
  "samples": 10000,
  "nodes": [
    {
      "node": "cache-a", "weight": 1, "vnodes": 150, "keys": 1980,
      "share": 0.198, "ideal": 0.2, "error": -0.002, "arc": 0.1965
    }
  ],
  "stdDev": 0.0078,
  "maxDeviation": 0.0123,
  "balanceScore": 98.4,
  "chiSquare": 75.7,
  "dof": 4,
  "entropy": 0.9996
}
```

### `GET /api/v1/simulate?mode=add|remove&node=...&weight=...&keys=...`

Applies a hypothetical mutation to a **clone** of the ring and reports key
movement. The live cluster is untouched. `keys` defaults to 50 000
(capped at 1 000 000), `weight` to 1.

```json
{
  "mode": "add",
  "node": "cache-f",
  "weight": 1,
  "keys": 50000,
  "churn": {
    "keys": 50000,
    "moved": 8651,
    "stayed": 41349,
    "movement": 0.17302,
    "theoretical": 0.16667,
    "perNode": {
      "cache-f": {"lost": 0, "gained": 8651},
      "cache-a": {"lost": 1691, "gained": 0}
    }
  },
  "before": {"nodes": ["cache-a"], "points": [], "distribution": {}},
  "after": {"nodes": ["cache-a", "cache-f"], "points": [], "distribution": {}}
}
```

`theoretical` is the movement expected from ideal shares - an expectation,
not a lower bound. `before`/`after` are complete ring views (points and exact
arc distribution) for visualisation. `409` when adding an existing node,
`404` when removing a missing one, `400` for a bad mode.

### `GET /api/v1/stats`

Aggregate cluster health, exact arc distribution, ring config and cache
statistics, including per-node entries.

```json
{
  "nodes": 5, "healthy": 4, "down": 1, "draining": 0,
  "zones": ["zone-1", "zone-2", "zone-3"],
  "vnodes": 750,
  "distribution": {"balanceScore": 97.3, "maxDeviation": 0.0267, "entropy": 0.9986},
  "ring": {"replicas": 150, "hasher": "sha256", "nodes": 5, "vnodes": 750},
  "cache": {"hits": 120, "misses": 30, "items": 48, "capacity": 5120, "hitRate": 0.8},
  "perNode": []
}
```

### `GET /api/v1/bench?iters=...`

Times `iters` ring lookups in-process (default 1 000 000, clamped to
[1 000, 50 000 000]).

```json
{"iters": 1000000, "duration": "65.2ms", "nsPerOp": 65.2, "opsPerSec": 15337423}
```

---

## Cache operations

Keys may contain slashes (`/api/v1/cache/{key...}`). Writes are replicated to
every healthy replica; reads try the primary first and fall back to replicas.

### `PUT /api/v1/cache/{key}`

```bash
curl -X PUT localhost:8080/api/v1/cache/user:42 \
  -d '{"value":"alice"}'
```

```json
{"stored": true, "route": {"primary": "cache-b", "replicas": []}}
```

### `GET /api/v1/cache/{key}`

`200` with the value on a hit, `404` on a miss (both return the full result).

```json
{
  "key": "user:42",
  "value": "alice",
  "found": true,
  "servedBy": "cache-b",
  "fallback": false,
  "route": {"primary": "cache-b", "replicas": []}
}
```

### `DELETE /api/v1/cache/{key}`

```json
{"deleted": true, "route": {"primary": "cache-b"}}
```

---

## Snapshots

### `GET /api/v1/export`

Downloads the cluster snapshot as `ring-snapshot.json`.

```json
{
  "ring": {
    "version": 1,
    "replicas": 150,
    "hasher": "sha256",
    "replicationFactor": 3,
    "nodes": [{"id": "cache-a", "weight": 1}]
  },
  "nodes": [{"id": "cache-a", "zone": "zone-1", "weight": 1, "status": "up"}]
}
```

### `POST /api/v1/import`

Replaces the ring and node set with a snapshot (cached values are dropped;
the cluster starts cold).

```bash
curl -X POST localhost:8080/api/v1/import -d @ring-snapshot.json
# {"restored": true, "nodes": 5}
```

The ring is rebuilt from the snapshot's node list, so hand-edited imports
stay consistent. Unknown fields are rejected.

---

## Metrics

### `GET /metrics`

Prometheus text exposition (`text/plain; version=0.0.4`).

```
# HELP ringmesh_routes_total Total keys routed
# TYPE ringmesh_routes_total counter
ringmesh_routes_total 42
# HELP ringmesh_route_duration_seconds Route latency
# TYPE ringmesh_route_duration_seconds histogram
ringmesh_route_duration_seconds_bucket{le="0.0001"} 20
...
ringmesh_route_duration_seconds_sum 0.0031
ringmesh_route_duration_seconds_count 42
```

Scrape it with:

```yaml
scrape_configs:
  - job_name: ringmesh
    static_configs:
      - targets: ["localhost:8080"]
```

---

## Dashboard

`GET /` serves the RingScope single-page app; `GET /styles.css`, `/app.js`
and `/favicon.svg` serve its assets. Everything is embedded in the binary.
