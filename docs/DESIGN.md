# Design notes

The mathematics and engineering trade-offs behind RingMesh. For structure and
concurrency see [ARCHITECTURE.md](ARCHITECTURE.md).

## 1. Consistent hashing

Both nodes and keys are mapped onto a circular 64-bit space `[0, 2^64)`:

```
                 0
         ┌───────┴───────┐
     N_c ─               ─ N_a
         │      ○ key    │
     N_b ─               ─ N_d
         └───────────────┘
              2^64-1
```

A key belongs to the first node **clockwise** from its position. A node is
represented by many points (virtual nodes), so "first node clockwise" is
really "first *virtual node* clockwise, then its physical node".

Adding a node inserts its points; each one steals only the arc between it and
its predecessor. On average a new node of equal weight takes `1/(N+1)` of the
keyspace, and no other key changes owner. Removal is the inverse. This is the
property modulo sharding lacks, where a single change remaps nearly every key.

## 2. Virtual nodes and variance

With one point per physical node, arc lengths follow a uniform random
segmentation of the circle - the largest arc can easily be several times the
average. With `R` points per node, each node's share is a sum of `R` arcs,
so its standard deviation shrinks roughly like `1/√R`.

Measured on this implementation (exact arc shares, `R` replicas, equal
weights):

| Replicas | 5 nodes balance | 10 nodes balance | 50 nodes balance |
| ---: | ---: | ---: | ---: |
| 1 | 73.6 | 56.6 | 59.8 |
| 5 | 84.3 | 88.2 | 82.2 |
| 10 | 91.8 | 88.9 | 87.0 |
| 50 | 95.4 | 95.9 | 94.8 |
| 150 (default) | 97.3 | 96.9 | 96.5 |
| 500 | 98.0 | 97.8 | 98.5 |
| 1000 | 98.7 | 98.5 | 98.8 |

Balance score is defined in §4. Two caveats: these are single realisations
for one fixed hash function, so the sequence is not strictly monotonic
(500 replicas can beat 1000 for one particular node set); and more replicas
cost memory and rebuild time linearly. `150` is the classic sweet spot -
around 97 balance score at a few hundred vnodes per node.

## 3. Weighted nodes

A node of weight `w` owns `R × w` virtual nodes. Its expected share is
`w / Σw`, so a machine with four times the cache capacity can be given four
times the ring. Weights are metadata, not special cases: there is one vnode
loop parameterised by weight.

## 4. Arc share and the balance score

Because points are sorted, the arc ending at point `i` runs from point `i-1`
to point `i`. Summing arc lengths per node gives each node's exact share of
the circle in `O(V)` - no key sampling:

```
arc_i = hash_i - hash_{i-1}  (mod 2^64)
share(node) = Σ arc_i for vnodes of node  /  2^64
```

The balance score converts the total-variation distance to the ideal into a
0-100 quality figure:

```
TV   = ½ · Σ |share_n - ideal_n|          ∈ [0, 1]
score = 100 · (1 - TV)
```

A perfect split scores 100; one node owning everything scores 0. TV has a
clean interpretation: it is the fraction of keys that must move to reach the
ideal distribution.

## 5. Sampling statistics

For `K` sampled keys the per-node count is multinomial. Two standard
diagnostics are reported:

- **Chi-square goodness of fit**
  `χ² = Σ (observed_n - K·ideal_n)² / (K·ideal_n)`, with `N-1` degrees of
  freedom. A well-behaved ring gives `χ²` on the order of the degrees of
  freedom; huge values indicate a bad hash or too few replicas.
- **Normalised entropy**
  `H = -Σ p_n log₂ p_n / log₂ N` ∈ [0, 1]. 1 means a perfectly even split.

Sampling error decreases as `1/√K`, so a 1% deviation on 10 000 keys is
ordinary noise, while the same deviation on 1 000 000 keys is significant.

## 6. Churn expectation

When the node set changes, the unavoidable movement is the volume of arc that
changes hands. Given old ideal shares `s_n` and new ones `s'_n`, a node common
to both rings can keep at most `min(s_n, s'_n)`:

```
expected stay     = Σ_n min(s_n, s'_n)
expected movement = 1 - expected stay
```

For an equal-weight add from `N` to `N+1`: stay = `N · 1/(N+1)`, movement =
`1/(N+1)`. Measured movement over a key sample matches this within sampling
error (e.g. 8.2% measured vs 9.1% expected adding an 11th node - the new
node's actual arc share, not its ideal one, determines the realised number).

This figure is an expectation from ideal shares, **not a lower bound**:
with an imbalanced ring the observed movement can sit below it.

## 7. Hash functions

All hashers map a key to `uint64`:

| Hasher | Basis | Speed (M1) | Properties |
| --- | --- | ---: | --- |
| `SHA256` (default) | first 8 bytes of SHA-256, big-endian | 54.8 ns | cryptographic mixing, adversarial resistance |
| `Murmur3` | MurmurHash64A, optional seed | 4.8 ns | fastest here, good avalanche |
| `FNV1a` | FNV-1a 64 | 8.6 ns | simple, weaker avalanche on structured keys |
| `Ketama` | first MD5-derived 32-bit point | 131 ns | memcached/libketama interoperability |

Vnode identifiers are `"<salt>/<node>#<i>"`, so a salt isolates rings that
share node names. Deterministic hashing is what makes snapshots tiny: the
whole ring is reproducible from configuration.

Note: FNV-1a's weak high-bit diffusion shows up when vnode IDs share a long
prefix - the browser demo originally clustered badly with it, which is why
the demo mirrors MurmurHash64A instead.

## 8. Bounded loads

Consistent hashing balances *keyspaces*, not *loads*: a single hot key still
lands on one node. Consistent hashing with bounded loads (Google, 2017)
fixes this by walking clockwise past any node above

```
limit = loadFactor × (totalLoad / totalCapacity) × capacity_n
```

and falling back to the least-utilised node when all are saturated.
`loadFactor = 1.25` is the value from the paper. The implemention treats
`capacity == 0` as "no capacity data" and preserves plain ring order. When
loads are low the bound is tight relative to average utilisation, so it
should be enabled deliberately (`-load-factor`), not by default.

## 9. Snapshot determinism

A ring is a pure function of

```
(replicas, hasher, hasher seed, salt, {(node, weight)})
```

so a snapshot stores exactly those fields. Restoring re-runs the same hash
and sort. This gives:

- byte-identical routing after restore on any machine;
- tiny snapshots (kilobytes, independent of vnode count);
- trivial diffing and version control of topology.

The `version` field guards format evolution; unknown fields are rejected on
load so typos do not silently drop configuration.

## 10. Trade-offs

| Decision | Benefit | Cost |
| --- | --- | --- |
| Rebuild + sort on membership change | simple, obviously correct invariants | `O(V log V)` per mutation (4.3 ms at 750 vnodes) |
| `RWMutex` around the whole ring | easy reasoning, reads are fast | writers block readers briefly |
| Down nodes stay on the ring | lossless failover and recovery | reads must check status |
| Exact arc statistics | no sampling error for balance | only meaningful for ring share, not real traffic |
| Health/weight as metadata | no remapping on status changes | routing does more work per key |
| Browser demo re-implementation | dashboard works without a backend | two implementations to keep in sync |
| Zero dependencies | auditability, portability | some things are hand-rolled (metrics, LRU) |

## References

- Karger et al., *Consistent Hashing and Random Trees* (1997).
- DeCandia et al., *Dynamo: Amazon's Highly Available Key-value Store* (2007).
- Mirrokni, Thorup, Zadimoghaddam, *Consistent Hashing with Bounded Loads*
  (2017).
- libketama's MD5 point layout for memcached compatibility.
