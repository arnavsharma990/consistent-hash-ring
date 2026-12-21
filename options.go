package ring

// Option customises a Ring at construction time.
type Option func(*Ring)

// WithHasher overrides the default SHA-256 hasher. A nil hasher is ignored.
func WithHasher(h Hasher) Option {
	return func(r *Ring) {
		if h != nil {
			r.hasher = h
		}
	}
}

// WithReplicas overrides the replicas argument of NewRing. Non-positive
// values are ignored.
func WithReplicas(n int) Option {
	return func(r *Ring) {
		if n > 0 {
			r.replicas = n
		}
	}
}

// WithSalt namespaces the ring: virtual node identifiers become
// "salt/node#i", so two rings with different salts share no points even for
// the same node names. Useful for isolating tenants or environments.
func WithSalt(salt string) Option {
	return func(r *Ring) {
		r.salt = salt
	}
}

// WithReplicationFactor records the intended number of replicas per key. It
// is informational metadata used by GetN callers and by Cluster; lookups are
// unaffected.
func WithReplicationFactor(n int) Option {
	return func(r *Ring) {
		if n > 0 {
			r.replicationFactor = n
		}
	}
}
