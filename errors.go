package ring

import "errors"

var (
	// ErrUnknownHasher is returned when a snapshot names a hasher this
	// package does not know.
	ErrUnknownHasher = errors.New("ring: unknown hasher")

	// ErrUnsupportedSnapshot is returned for snapshots written by an
	// incompatible format version.
	ErrUnsupportedSnapshot = errors.New("ring: unsupported snapshot version")

	// ErrEmptyNodeID is returned when a node with an empty identifier is
	// added or restored.
	ErrEmptyNodeID = errors.New("ring: empty node id")

	// ErrNodeNotFound is returned when an operation targets a node that is
	// not on the ring.
	ErrNodeNotFound = errors.New("ring: node not found")
)
