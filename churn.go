package ring

// NodeMovement records how a single node's ownership changed across a ring
// mutation.
type NodeMovement struct {
	// Lost is the number of sampled keys the node owned before but not
	// after.
	Lost int64 `json:"lost"`
	// Gained is the number of sampled keys the node owns after but not
	// before.
	Gained int64 `json:"gained"`
}

// ChurnReport quantifies how many keys move when a ring changes.
type ChurnReport struct {
	// Keys is the number of sampled keys.
	Keys int `json:"keys"`
	// Moved is the number of keys whose owner changed.
	Moved int `json:"moved"`
	// Stayed is the number of keys whose owner did not change.
	Stayed int `json:"stayed"`
	// Movement is Moved/Keys.
	Movement float64 `json:"movement"`
	// Theoretical is the movement expected from ideal shares alone: the
	// fraction of the ring whose ownership must change.
	Theoretical float64 `json:"theoretical"`
	// PerNode records lost and gained keys for every affected node.
	PerNode map[string]NodeMovement `json:"perNode"`
}

// MeasureChurn compares ownership of keys under two rings and reports how
// much of the keyspace moved. Both rings should be non-empty.
func MeasureChurn(before, after *Ring, keys []string) ChurnReport {
	rep := ChurnReport{Keys: len(keys), PerNode: make(map[string]NodeMovement)}
	if len(keys) == 0 {
		return rep
	}

	before.mu.RLock()
	after.mu.RLock()
	defer before.mu.RUnlock()
	defer after.mu.RUnlock()

	if len(before.ring) == 0 || len(after.ring) == 0 {
		return rep
	}

	for _, key := range keys {
		oldOwner := before.ring[before.search(before.hashKey(key))].node
		newOwner := after.ring[after.search(after.hashKey(key))].node
		if oldOwner == newOwner {
			rep.Stayed++
			continue
		}
		rep.Moved++
		om := rep.PerNode[oldOwner]
		om.Lost++
		rep.PerNode[oldOwner] = om
		nm := rep.PerNode[newOwner]
		nm.Gained++
		rep.PerNode[newOwner] = nm
	}
	rep.Movement = float64(rep.Moved) / float64(rep.Keys)
	rep.Theoretical = theoreticalMovement(before, after)
	return rep
}

// theoreticalMovement estimates unavoidable movement from ideal shares: for
// every node present in both rings only the smaller of its old and new ideal
// share can stay put.
func theoreticalMovement(before, after *Ring) float64 {
	beforeTotal, afterTotal := 0, 0
	for _, info := range before.nodes {
		beforeTotal += info.weight
	}
	for _, info := range after.nodes {
		afterTotal += info.weight
	}
	if beforeTotal == 0 || afterTotal == 0 {
		return 0
	}

	stay := 0.0
	for id, info := range before.nodes {
		other, ok := after.nodes[id]
		if !ok {
			continue
		}
		oldShare := float64(info.weight) / float64(beforeTotal)
		newShare := float64(other.weight) / float64(afterTotal)
		stay += min(oldShare, newShare)
	}
	return max(0, 1-stay)
}
