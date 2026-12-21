# Benchmarks

Measured numbers and how to reproduce them. Treat absolute values as
indicative: your hardware, Go version and ring size will differ.

## Environment

| | |
| --- | --- |
| CPU | Apple M1 (8 cores) |
| OS | macOS (darwin/arm64) |
| Go | 1.27.4 |
| Ring | 5 nodes × 150 replicas = 750 vnodes, SHA-256 hasher |
| Command | `go test -run '^$' -bench . -benchmem -benchtime=300ms` |

## Lookup hot path

```
BenchmarkGet-8               5469726    65.86 ns/op    0 B/op    0 allocs/op
BenchmarkGetParallel-8       3357990   102.2  ns/op    0 B/op    0 allocs/op
BenchmarkGetN-8              2830515   128.1  ns/op   48 B/op    1 allocs/op
BenchmarkLocate-8            4961604    79.68 ns/op    0 B/op    0 allocs/op
```

`Get` is a hash plus a binary search over the cached, sorted vnode hashes:
`O(log V)`, zero allocations. `GetN` allocates only its result slice. Parallel
throughput is limited by the shared read lock on the ring, not by the search.

## Ring maintenance

```
BenchmarkAddNode-8               505   4347417 ns/op   336452 B/op   303 allocs/op
BenchmarkRemoveNode-8         110379      3251 ns/op     2688 B/op     1 allocs/op
BenchmarkArcDistribution-8     45319      7975 ns/op      464 B/op     2 allocs/op
```

Membership changes re-sort every vnode (`O(V log V)`); at 750 vnodes that is
~4 ms. This is a deliberate trade-off: mutations are rare compared to lookups.
Incremental insertion is on the roadmap.

`RemoveNode` is cheaper than `AddNode` in this run because the benchmark
removes one node from a three-node ring and measures the filter + sort of the
remaining points.

## Hash functions

```
BenchmarkHashers/sha256-8     6577359    54.84 ns/op    0 B/op    0 allocs/op
BenchmarkHashers/fnv1a-8     43998574     8.611 ns/op   0 B/op    0 allocs/op
BenchmarkHashers/murmur3-8   66423727     4.755 ns/op   0 B/op    0 allocs/op
BenchmarkHashers/ketama-8     3005265   131.0  ns/op    0 B/op    0 allocs/op
```

SHA-256 dominates the `Get` cost; if you need maximum throughput and trust
your key space, `WithHasher(Murmur3{})` cuts lookup cost roughly tenfold.

## Distribution quality by replica count

Exact arc-based balance score (100 = perfect), 5 equal-weight nodes, SHA-256:

| Replicas | Vnodes | Balance | Max deviation |
| ---: | ---: | ---: | ---: |
| 1 | 5 | 73.6 | 16.9 pp |
| 10 | 50 | 91.8 | 4.6 pp |
| 50 | 250 | 95.4 | 4.6 pp |
| 150 | 750 | 97.3 | 2.7 pp |
| 500 | 2500 | 98.0 | 1.1 pp |
| 1000 | 5000 | 98.7 | 1.2 pp |

Single realisations are noisy; the trend is what matters. See
[DESIGN.md](DESIGN.md#2-virtual-nodes-and-variance).

## Churn accuracy

10 nodes, 150 replicas, adding an 11th node:

| Keys sampled | Measured movement | Expected (ideal shares) |
| ---: | ---: | ---: |
| 1 000 | 8.5% | 9.1% |
| 10 000 | 8.2% | 9.1% |
| 100 000 | 7.9% | 9.1% |

Measured movement reflects the new node's actual arc share (~8%), while the
expectation assumes perfectly equal shares (1/11). More samples do not move
the number toward the expectation - they reduce noise around the realised
value. See [DESIGN.md](DESIGN.md#6-churn-expectation).

## API overhead

`GET /api/v1/route?key=...` end to end is dominated by JSON encoding and
logging rather than hashing. Use `GET /api/v1/bench` on a running server to
measure the in-process lookup cost in your environment.

## Reproducing

```bash
make bench                 # library benchmarks
go test -run '^$' -bench . -benchmem ./...   # every package
go run ./cmd/ringctl bench -iters 2000000    # CLI measurement
curl 'localhost:8080/api/v1/bench?iters=5000000'  # through the API
```
