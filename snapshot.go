package ring

import (
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf8"
)

// SnapshotVersion is the current on-disk snapshot format version.
const SnapshotVersion = 1

// NodeSnapshot is one node inside a Snapshot.
type NodeSnapshot struct {
	ID     string `json:"id"`
	Weight int    `json:"weight"`
}

// Snapshot is a serialisable description of a Ring: enough state to rebuild
// it exactly, since virtual node positions are derived deterministically
// from node identifiers, weights, salt and hasher.
type Snapshot struct {
	Version           int            `json:"version"`
	Replicas          int            `json:"replicas"`
	Hasher            string         `json:"hasher"`
	Seed              uint64         `json:"seed,omitempty"`
	Salt              string         `json:"salt,omitempty"`
	ReplicationFactor int            `json:"replicationFactor,omitempty"`
	Nodes             []NodeSnapshot `json:"nodes"`
}

// Snapshot captures the ring's configuration and node set.
func (r *Ring) Snapshot() Snapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()

	s := Snapshot{
		Version:           SnapshotVersion,
		Replicas:          r.replicas,
		Hasher:            r.hasher.Name(),
		Salt:              r.salt,
		ReplicationFactor: r.replicationFactor,
		Nodes:             make([]NodeSnapshot, 0, len(r.nodes)),
	}
	if m, ok := r.hasher.(Murmur3); ok {
		s.Seed = m.Seed
	}
	for _, node := range r.Nodes() {
		info := r.nodes[node]
		s.Nodes = append(s.Nodes, NodeSnapshot{ID: node, Weight: info.weight})
	}
	return s
}

// Restore rebuilds a ring from a snapshot. It returns ErrUnsupportedSnapshot
// for unknown format versions, ErrUnknownHasher for unknown hash functions
// and ErrEmptyNodeID for blank node identifiers.
func Restore(s Snapshot) (*Ring, error) {
	if s.Version != 0 && s.Version != SnapshotVersion {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedSnapshot, s.Version)
	}
	hasher, err := hasherByName(s.Hasher)
	if err != nil {
		return nil, err
	}
	if m, ok := hasher.(Murmur3); ok {
		m.Seed = s.Seed
		hasher = m
	}
	for _, node := range s.Nodes {
		if node.ID == "" {
			return nil, ErrEmptyNodeID
		}
	}

	r := NewRing(s.Replicas,
		WithHasher(hasher),
		WithSalt(s.Salt),
		WithReplicationFactor(s.ReplicationFactor),
	)
	for _, node := range s.Nodes {
		r.AddWeightedNode(node.ID, node.Weight)
	}
	return r, nil
}

// WriteSnapshot serialises the ring as indented JSON. It returns an error
// when the salt or a node identifier is not valid UTF-8: JSON cannot
// represent such a string without replacing bytes, which would change the
// ring. The in-memory Snapshot/Restore pair has no such limitation.
func (r *Ring) WriteSnapshot(w io.Writer) error {
	snap := r.Snapshot()
	if !utf8.ValidString(snap.Salt) {
		return fmt.Errorf("ring: salt is not valid UTF-8")
	}
	for _, node := range snap.Nodes {
		if !utf8.ValidString(node.ID) {
			return fmt.Errorf("ring: node id %q is not valid UTF-8", node.ID)
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(snap)
}

// LoadSnapshot reads a JSON snapshot and restores the ring it describes.
func LoadSnapshot(rd io.Reader) (*Ring, error) {
	var s Snapshot
	dec := json.NewDecoder(rd)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("ring: decode snapshot: %w", err)
	}
	return Restore(s)
}
