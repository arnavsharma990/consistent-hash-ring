package ring

import (
	"math"
	"sort"
)

// NodeLoad describes one node's share of the keyspace.
type NodeLoad struct {
	// Node is the physical node identifier.
	Node string `json:"node"`
	// Weight is the configured weight.
	Weight int `json:"weight"`
	// Vnodes is the number of virtual nodes owned.
	Vnodes int `json:"vnodes"`
	// Keys is the number of sampled keys owned (0 for arc analysis).
	Keys int64 `json:"keys"`
	// Share is the observed fraction of keys (or ring arc) owned.
	Share float64 `json:"share"`
	// Ideal is the weight-proportional expectation.
	Ideal float64 `json:"ideal"`
	// Error is Share - Ideal.
	Error float64 `json:"error"`
	// Arc is the exact fraction of the ring circle owned, derived from
	// virtual node spacing.
	Arc float64 `json:"arc"`
}

// Distribution summarises how evenly a ring spreads its keyspace.
type Distribution struct {
	// Samples is the number of keys sampled (0 for arc analysis).
	Samples int64 `json:"samples"`
	// Nodes holds per-node loads, sorted by node identifier.
	Nodes []NodeLoad `json:"nodes"`
	// StdDev is the standard deviation of per-node share error.
	StdDev float64 `json:"stdDev"`
	// MaxDeviation is the largest absolute share error.
	MaxDeviation float64 `json:"maxDeviation"`
	// BalanceScore is a 0-100 quality score where 100 is a perfect split.
	BalanceScore float64 `json:"balanceScore"`
	// ChiSquare measures sample deviation from the ideal multinomial
	// split; its expectation is DOF for a well-behaved ring.
	ChiSquare float64 `json:"chiSquare"`
	// DOF is the chi-square degrees of freedom (nodes - 1).
	DOF int `json:"dof"`
	// Entropy is normalised Shannon entropy of the shares, in [0, 1].
	Entropy float64 `json:"entropy"`
}

// Distribution resolves every key and reports per-node ownership. It is the
// empirical counterpart of ArcDistribution.
func (r *Ring) Distribution(keys []string) Distribution {
	r.mu.RLock()
	defer r.mu.RUnlock()

	counts := make(map[string]int64, len(r.nodes))
	if len(r.ring) > 0 {
		for _, key := range keys {
			owner := r.ring[r.search(r.hashKey(key))].node
			counts[owner]++
		}
	}
	return r.distributionLocked(counts, int64(len(keys)))
}

// SampleDistribution resolves n synthetic keys ("sample#0" ... "sample#n-1")
// and reports per-node ownership.
func (r *Ring) SampleDistribution(n int) Distribution {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = "sample#" + itoa(i)
	}
	return r.Distribution(keys)
}

// ArcDistribution reports per-node ownership computed exactly from the
// spacing of virtual nodes around the circle, with no key sampling. With
// enough replicas this converges to the weight-proportional ideal.
func (r *Ring) ArcDistribution() Distribution {
	r.mu.RLock()
	defer r.mu.RUnlock()

	arcs := make(map[string]uint64, len(r.nodes))
	n := len(r.ring)
	if n > 0 {
		for i := range r.ring {
			prev := r.ring[(i-1+n)%n].hash
			arcs[r.ring[i].node] += r.ring[i].hash - prev
		}
	}
	return r.distributionLocked(nil, 0, arcs)
}

// distributionLocked builds a Distribution from ownership counts and/or arc
// lengths. Exactly one of counts or arcs is non-nil. Callers must hold at
// least a read lock.
func (r *Ring) distributionLocked(counts map[string]int64, samples int64, arcs ...map[string]uint64) Distribution {
	var arcLengths map[string]uint64
	if len(arcs) > 0 {
		arcLengths = arcs[0]
	}

	totalWeight := 0
	for _, info := range r.nodes {
		totalWeight += info.weight
	}

	ids := make([]string, 0, len(r.nodes))
	for id := range r.nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	d := Distribution{Samples: samples, Nodes: make([]NodeLoad, 0, len(ids))}
	if len(ids) == 0 {
		return d
	}

	total := float64(samples)
	if arcLengths != nil {
		total = float64(1<<63) * 2 // 2^64 represented in float
	}

	var sumSqErr, sumAbsErr, chi, entropy float64
	for _, id := range ids {
		info := r.nodes[id]
		load := NodeLoad{
			Node:   id,
			Weight: info.weight,
			Vnodes: info.vnodes,
			Ideal:  float64(info.weight) / float64(totalWeight),
		}
		if samples > 0 && counts != nil {
			load.Keys = counts[id]
			load.Share = float64(load.Keys) / total
		}
		if arcLengths != nil {
			// Compute in float halves to avoid uint64 overflow.
			load.Arc = float64(arcLengths[id]>>1)/float64(uint64(1)<<63) + float64(arcLengths[id]&1)/total
			load.Share = load.Arc
		}
		load.Error = load.Share - load.Ideal
		sumSqErr += load.Error * load.Error
		sumAbsErr += math.Abs(load.Error)
		if samples > 0 && load.Ideal > 0 {
			chi += math.Pow(load.Share-load.Ideal, 2) / load.Ideal * total
		}
		if load.Share > 0 {
			entropy -= load.Share * math.Log2(load.Share)
		}
		d.Nodes = append(d.Nodes, load)
	}

	d.StdDev = math.Sqrt(sumSqErr / float64(len(ids)))
	for _, load := range d.Nodes {
		d.MaxDeviation = math.Max(d.MaxDeviation, math.Abs(load.Error))
	}
	d.BalanceScore = math.Max(0, 100*(1-sumAbsErr/2))
	d.ChiSquare = chi
	d.DOF = len(ids) - 1
	if len(ids) > 1 {
		d.Entropy = entropy / math.Log2(float64(len(ids)))
	} else {
		d.Entropy = 1
	}
	return d
}

// RingConfig is a point-in-time view of ring settings.
type RingConfig struct {
	Replicas          int    `json:"replicas"`
	Hasher            string `json:"hasher"`
	Salt              string `json:"salt"`
	ReplicationFactor int    `json:"replicationFactor"`
	Nodes             int    `json:"nodes"`
	Vnodes            int    `json:"vnodes"`
}

// Config returns the ring's current settings and size.
func (r *Ring) Config() RingConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return RingConfig{
		Replicas:          r.replicas,
		Hasher:            r.hasher.Name(),
		Salt:              r.salt,
		ReplicationFactor: r.replicationFactor,
		Nodes:             len(r.nodes),
		Vnodes:            len(r.ring),
	}
}

// itoa is a tiny dependency-free int formatter for hot sampling loops.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[pos:])
}
