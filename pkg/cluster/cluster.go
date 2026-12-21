// Package cluster models a sharded, replicated in-memory cache cluster
// built on a consistent hashing ring. It adds zone-aware replica placement,
// health-aware failover, bounded-load routing and per-node LRU stores on top
// of the ring primitives.
package cluster

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	ring "github.com/arnavsharma990/consistent-hash-ring"
	"github.com/arnavsharma990/consistent-hash-ring/pkg/cache"
	"github.com/arnavsharma990/consistent-hash-ring/pkg/metrics"
)

// Status is a node's health state.
type Status string

const (
	// StatusUp means the node serves reads and writes.
	StatusUp Status = "up"
	// StatusDown means the node is unreachable; its keys fail over to
	// replicas but it stays on the ring so recovery needs no remapping.
	StatusDown Status = "down"
	// StatusDraining means the node serves existing keys but is last in
	// line for new assignments.
	StatusDraining Status = "draining"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	switch s {
	case StatusUp, StatusDown, StatusDraining:
		return true
	}
	return false
}

// Cluster errors.
var (
	ErrNodeExists   = errors.New("cluster: node already exists")
	ErrNodeNotFound = errors.New("cluster: node not found")
	ErrInvalidNode  = errors.New("cluster: invalid node")
)

// Config controls a Cluster.
type Config struct {
	// Replicas is the number of virtual nodes per unit of weight.
	Replicas int
	// ReplicationFactor is the number of copies kept per key.
	ReplicationFactor int
	// Hasher overrides the ring hasher; nil means SHA-256.
	Hasher ring.Hasher
	// NodeCapacity bounds each node's local cache. Default 1024.
	NodeCapacity int
	// NodeTTL expires cached values. Zero disables expiry.
	NodeTTL time.Duration
	// LoadFactor enables bounded-load routing when > 1: a node at more
	// than LoadFactor times the average utilisation is skipped.
	LoadFactor float64
	// Registry receives runtime metrics; nil disables them.
	Registry *metrics.Registry
}

func (c Config) withDefaults() Config {
	if c.Replicas <= 0 {
		c.Replicas = ring.DefaultReplicas
	}
	if c.ReplicationFactor <= 0 {
		c.ReplicationFactor = ring.DefaultReplicationFactor
	}
	if c.NodeCapacity <= 0 {
		c.NodeCapacity = 1024
	}
	return c
}

// Node is one cache server in the cluster.
type Node struct {
	ID     string       `json:"id"`
	Zone   string       `json:"zone"`
	Weight int          `json:"weight"`
	Status Status       `json:"status"`
	Cache  *cache.Cache `json:"-"`
}

// NodeInfo is the JSON-friendly view of a Node.
type NodeInfo struct {
	ID       string      `json:"id"`
	Zone     string      `json:"zone"`
	Weight   int         `json:"weight"`
	Status   Status      `json:"status"`
	Vnodes   int         `json:"vnodes"`
	Items    int         `json:"items"`
	Capacity int         `json:"capacity"`
	Stats    cache.Stats `json:"stats"`
}

// Replica is one placement of a key.
type Replica struct {
	Node    string `json:"node"`
	Zone    string `json:"zone"`
	Status  Status `json:"status"`
	Primary bool   `json:"primary"`
}

// Route is the placement decision for a key.
type Route struct {
	Key      string    `json:"key"`
	Primary  string    `json:"primary"`
	Replicas []Replica `json:"replicas"`
	Zones    []string  `json:"zones"`
	// KeyHash is the key's ring position and KeyFraction its [0,1)
	// projection, included so clients can visualise the key.
	KeyHash     uint64  `json:"keyHash"`
	KeyFraction float64 `json:"keyFraction"`
	// Failover is true when the ring's first choice was unhealthy and a
	// replica took over.
	Failover bool `json:"failover"`
	// Bounded is true when bounded-load routing reordered the candidates.
	Bounded bool `json:"bounded"`
}

// CacheResult is the outcome of a cluster read.
type CacheResult struct {
	Key      string `json:"key"`
	Value    string `json:"value,omitempty"`
	Found    bool   `json:"found"`
	ServedBy string `json:"servedBy,omitempty"`
	Fallback bool   `json:"fallback"`
	Route    Route  `json:"route"`
}

// Cluster is a set of nodes arranged on a consistent hashing ring. It is
// safe for concurrent use.
type Cluster struct {
	mu       sync.RWMutex
	cfg      Config
	ring     *ring.Ring
	nodes    map[string]*Node
	registry *metrics.Registry

	routes     *metrics.Counter
	failovers  *metrics.Counter
	boundedHit *metrics.Counter
	cacheHits  *metrics.Counter
	cacheMiss  *metrics.Counter
	mutations  *metrics.Counter
	routeLat   *metrics.Histogram
}

// New returns an empty cluster.
func New(cfg Config) *Cluster {
	cfg = cfg.withDefaults()

	opts := []ring.Option{ring.WithReplicationFactor(cfg.ReplicationFactor)}
	if cfg.Hasher != nil {
		opts = append(opts, ring.WithHasher(cfg.Hasher))
	}
	c := &Cluster{
		cfg:      cfg,
		ring:     ring.NewRing(cfg.Replicas, opts...),
		nodes:    make(map[string]*Node),
		registry: cfg.Registry,
	}

	if reg := cfg.Registry; reg != nil {
		c.routes = reg.Counter("ringmesh_routes_total", "Total keys routed")
		c.failovers = reg.Counter("ringmesh_failovers_total", "Routes served by a replica after primary failure")
		c.boundedHit = reg.Counter("ringmesh_bounded_skips_total", "Assignments moved by bounded-load routing")
		c.cacheHits = reg.Counter("ringmesh_cache_hits_total", "Cluster cache hits")
		c.cacheMiss = reg.Counter("ringmesh_cache_misses_total", "Cluster cache misses")
		c.mutations = reg.Counter("ringmesh_ring_mutations_total", "Ring membership or weight changes")
		c.routeLat = reg.Histogram("ringmesh_route_duration_seconds", "Route latency", nil)
	}
	return c
}

// Ring returns the underlying consistent hashing ring.
func (c *Cluster) Ring() *ring.Ring {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ring
}

// Config returns the effective configuration.
func (c *Cluster) Config() Config { return c.cfg }

// AddNode inserts a node with the given zone and weight. An empty zone
// defaults to "default"; weights below 1 become 1.
func (c *Cluster) AddNode(id, zone string, weight int) error {
	if id == "" {
		return fmt.Errorf("%w: empty id", ErrInvalidNode)
	}
	if zone == "" {
		zone = "default"
	}
	if weight < 1 {
		weight = 1
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.nodes[id]; ok {
		return fmt.Errorf("%w: %s", ErrNodeExists, id)
	}
	c.nodes[id] = &Node{
		ID:     id,
		Zone:   zone,
		Weight: weight,
		Status: StatusUp,
		Cache:  cache.New(c.cfg.NodeCapacity, c.cfg.NodeTTL),
	}
	c.ring.AddWeightedNode(id, weight)
	if c.mutations != nil {
		c.mutations.Inc()
	}
	return nil
}

// RemoveNode deletes a node and all of its virtual nodes.
func (c *Cluster) RemoveNode(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.nodes[id]; !ok {
		return fmt.Errorf("%w: %s", ErrNodeNotFound, id)
	}
	delete(c.nodes, id)
	c.ring.RemoveNode(id)
	if c.mutations != nil {
		c.mutations.Inc()
	}
	return nil
}

// SetStatus updates a node's health state.
func (c *Cluster) SetStatus(id string, status Status) error {
	if !status.Valid() {
		return fmt.Errorf("%w: bad status %q", ErrInvalidNode, status)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	node, ok := c.nodes[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNodeNotFound, id)
	}
	node.Status = status
	if c.mutations != nil {
		c.mutations.Inc()
	}
	return nil
}

// SetWeight changes a node's weight by rebuilding its virtual nodes.
func (c *Cluster) SetWeight(id string, weight int) error {
	if weight < 1 {
		weight = 1
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	node, ok := c.nodes[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNodeNotFound, id)
	}
	if node.Weight == weight {
		return nil
	}
	node.Weight = weight
	c.ring.RemoveNode(id)
	c.ring.AddWeightedNode(id, weight)
	if c.mutations != nil {
		c.mutations.Inc()
	}
	return nil
}

// Node returns a copy of a node's metadata.
func (c *Cluster) Node(id string) (NodeInfo, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	node, ok := c.nodes[id]
	if !ok {
		return NodeInfo{}, false
	}
	return c.nodeInfoLocked(node), true
}

// Nodes returns every node sorted by ID.
func (c *Cluster) Nodes() []NodeInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()

	out := make([]NodeInfo, 0, len(c.nodes))
	for _, node := range c.nodes {
		out = append(out, c.nodeInfoLocked(node))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// nodeInfoLocked builds a NodeInfo. Callers must hold at least a read lock.
func (c *Cluster) nodeInfoLocked(node *Node) NodeInfo {
	return NodeInfo{
		ID:       node.ID,
		Zone:     node.Zone,
		Weight:   node.Weight,
		Status:   node.Status,
		Vnodes:   c.ring.NodeVnodes(node.ID),
		Items:    node.Cache.Len(),
		Capacity: node.Cache.Capacity(),
		Stats:    node.Cache.Stats(),
	}
}

// Route places key on the ring using the configured replication factor.
func (c *Cluster) Route(key string) Route { return c.RouteN(key, 0) }

// RouteN places key on the ring with n replicas. Zone diversity is
// preferred, healthy nodes outrank drained ones, and bounded-load ordering
// applies when LoadFactor > 1.
func (c *Cluster) RouteN(key string, n int) Route {
	start := time.Now()
	defer func() {
		if c.routeLat != nil {
			c.routeLat.Observe(time.Since(start).Seconds())
		}
	}()

	c.mu.RLock()
	defer c.mu.RUnlock()

	if n <= 0 {
		n = c.cfg.ReplicationFactor
	}
	route := Route{Key: key}
	if len(c.nodes) == 0 {
		return route
	}
	n = min(n, len(c.nodes))
	route.Replicas = make([]Replica, 0, n)

	ringPrimary, _ := c.ring.Get(key)
	if loc, ok := c.ring.Locate(key); ok {
		route.KeyHash = loc.KeyHash
		route.KeyFraction = loc.KeyFraction
	}
	ordered := c.zoneAwareOrder(c.ring.GetN(key, len(c.nodes)))

	if c.cfg.LoadFactor > 1 {
		bounded := c.boundedOrderLocked(ordered)
		if len(bounded) > 0 && len(ordered) > 0 && bounded[0] != ordered[0] {
			route.Bounded = true
			if c.boundedHit != nil {
				c.boundedHit.Inc()
			}
		}
		ordered = bounded
	}
	ordered = c.rankByStatusLocked(ordered)

	for _, id := range ordered {
		if len(route.Replicas) == n {
			break
		}
		node := c.nodes[id]
		route.Replicas = append(route.Replicas, Replica{
			Node: id, Zone: node.Zone, Status: node.Status,
		})
	}

	if len(route.Replicas) > 0 {
		route.Replicas[0].Primary = true
		route.Primary = route.Replicas[0].Node
		// Failover only when the ring's first choice was down and a
		// different node took over; zone-aware reordering among healthy
		// nodes is normal placement, not failover.
		if ringPrimary != "" && route.Primary != ringPrimary {
			if node, ok := c.nodes[ringPrimary]; ok && node.Status == StatusDown {
				route.Failover = true
			}
		}
		for _, rep := range route.Replicas {
			route.Zones = append(route.Zones, rep.Zone)
		}
		route.Zones = dedupe(route.Zones)
	}

	if c.routes != nil {
		c.routes.Inc()
	}
	if route.Failover && c.failovers != nil {
		c.failovers.Inc()
	}
	return route
}

// zoneAwareOrder interleaves candidates so distinct zones come first,
// preserving clockwise ring order within each group.
func (c *Cluster) zoneAwareOrder(candidates []string) []string {
	seenZones := make(map[string]bool, len(candidates))
	primary := make([]string, 0, len(candidates))
	rest := make([]string, 0, len(candidates))
	for _, id := range candidates {
		node, ok := c.nodes[id]
		if !ok {
			continue
		}
		if !seenZones[node.Zone] {
			seenZones[node.Zone] = true
			primary = append(primary, id)
		} else {
			rest = append(rest, id)
		}
	}
	return append(primary, rest...)
}

// boundedOrderLocked moves nodes with spare capacity ahead of saturated
// ones, preserving relative order. Callers must hold at least a read lock.
func (c *Cluster) boundedOrderLocked(ordered []string) []string {
	totalLoad, totalCapacity := 0, 0
	loads := make(map[string]int, len(ordered))
	for _, id := range ordered {
		load := c.nodes[id].Cache.Len()
		loads[id] = load
		totalLoad += load
		totalCapacity += c.cfg.NodeCapacity
	}
	if totalCapacity == 0 || len(ordered) == 0 {
		return ordered
	}

	avgUtil := float64(totalLoad+1) / float64(totalCapacity)
	within := make([]string, 0, len(ordered))
	over := make([]string, 0)
	for _, id := range ordered {
		allowance := c.cfg.LoadFactor * avgUtil * float64(c.cfg.NodeCapacity)
		if float64(loads[id]+1) <= allowance {
			within = append(within, id)
		} else {
			over = append(over, id)
		}
	}
	return append(within, over...)
}

// rankByStatusLocked stably orders candidates up < draining < down.
// Callers must hold at least a read lock.
func (c *Cluster) rankByStatusLocked(ordered []string) []string {
	rank := func(st Status) int {
		switch st {
		case StatusUp:
			return 0
		case StatusDraining:
			return 1
		default:
			return 2
		}
	}
	out := make([]string, 0, len(ordered))
	for want := 0; want <= 2; want++ {
		for _, id := range ordered {
			if rank(c.nodes[id].Status) == want {
				out = append(out, id)
			}
		}
	}
	return out
}

// dedupe removes duplicates from in, allocating only when needed.
func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// Put stores value on every healthy replica of key and returns the route.
func (c *Cluster) Put(key, value string) Route {
	route := c.Route(key)
	c.mu.RLock()
	defer c.mu.RUnlock()

	for _, rep := range route.Replicas {
		node, ok := c.nodes[rep.Node]
		if !ok || node.Status == StatusDown {
			continue
		}
		node.Cache.Set(key, value)
	}
	return route
}

// Get reads key from its primary, falling back to replicas on a miss or an
// unhealthy primary.
func (c *Cluster) Get(key string) CacheResult {
	route := c.Route(key)
	res := CacheResult{Key: key, Route: route}

	c.mu.RLock()
	defer c.mu.RUnlock()

	for i, rep := range route.Replicas {
		node, ok := c.nodes[rep.Node]
		if !ok || node.Status == StatusDown {
			continue
		}
		if value, hit := node.Cache.Get(key); hit {
			res.Found = true
			res.Value = value
			res.ServedBy = rep.Node
			res.Fallback = i > 0
			if c.cacheHits != nil {
				c.cacheHits.Inc()
			}
			return res
		}
	}
	if c.cacheMiss != nil {
		c.cacheMiss.Inc()
	}
	return res
}

// Delete removes key from all replicas and reports whether any had it.
func (c *Cluster) Delete(key string) (Route, bool) {
	route := c.Route(key)
	c.mu.RLock()
	defer c.mu.RUnlock()

	deleted := false
	for _, rep := range route.Replicas {
		if node, ok := c.nodes[rep.Node]; ok && node.Cache.Delete(key) {
			deleted = true
		}
	}
	return route, deleted
}

// NodeStats summarises one node for dashboards.
type NodeStats struct {
	NodeInfo
	Hits    uint64  `json:"hits"`
	Misses  uint64  `json:"misses"`
	HitRate float64 `json:"hitRate"`
}

// ClusterStats aggregates cluster health, placement quality and cache
// activity.
type ClusterStats struct {
	Nodes        int               `json:"nodes"`
	Healthy      int               `json:"healthy"`
	Down         int               `json:"down"`
	Draining     int               `json:"draining"`
	Zones        []string          `json:"zones"`
	Vnodes       int               `json:"vnodes"`
	Distribution ring.Distribution `json:"distribution"`
	Ring         ring.RingConfig   `json:"ring"`
	Cache        cache.Stats       `json:"cache"`
	PerNode      []NodeStats       `json:"perNode"`
}

// Stats computes an aggregate view. Arc-based distribution is exact and
// cheap, so it is used instead of key sampling.
func (c *Cluster) Stats() ClusterStats {
	c.mu.RLock()
	defer c.mu.RUnlock()

	s := ClusterStats{
		Distribution: c.ring.ArcDistribution(),
		Ring:         c.ring.Config(),
		Zones:        []string{},
	}
	zoneSet := make(map[string]bool)
	var hits, misses, sets, evictions, expirations uint64
	var items int

	for _, node := range c.nodes {
		info := c.nodeInfoLocked(node)
		stats := info.Stats
		s.PerNode = append(s.PerNode, NodeStats{
			NodeInfo: info,
			Hits:     stats.Hits,
			Misses:   stats.Misses,
			HitRate:  stats.HitRate,
		})
		switch node.Status {
		case StatusUp:
			s.Healthy++
		case StatusDown:
			s.Down++
		case StatusDraining:
			s.Draining++
		}
		if !zoneSet[node.Zone] {
			zoneSet[node.Zone] = true
			s.Zones = append(s.Zones, node.Zone)
		}
		hits += stats.Hits
		misses += stats.Misses
		sets += stats.Sets
		evictions += stats.Evictions
		expirations += stats.Expirations
		items += stats.Items
	}
	sort.Slice(s.PerNode, func(i, j int) bool { return s.PerNode[i].ID < s.PerNode[j].ID })
	sort.Strings(s.Zones)
	s.Nodes = len(c.nodes)
	s.Vnodes = c.ring.Vnodes()
	s.Cache = cache.Stats{
		Hits: hits, Misses: misses, Sets: sets, Evictions: evictions,
		Expirations: expirations, Items: items, Capacity: len(c.nodes) * c.cfg.NodeCapacity,
	}
	if total := hits + misses; total > 0 {
		s.Cache.HitRate = float64(hits) / float64(total)
	}
	return s
}

// Snapshot is the serialisable state of a cluster.
type Snapshot struct {
	Ring  ring.Snapshot  `json:"ring"`
	Nodes []NodeSnapshot `json:"nodes"`
}

// NodeSnapshot is one node inside a cluster Snapshot.
type NodeSnapshot struct {
	ID     string `json:"id"`
	Zone   string `json:"zone"`
	Weight int    `json:"weight"`
	Status Status `json:"status"`
}

// Snapshot captures ring settings plus node metadata. Cached values are not
// included; a restored cluster starts cold.
func (c *Cluster) Snapshot() Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	s := Snapshot{Ring: c.ring.Snapshot(), Nodes: make([]NodeSnapshot, 0, len(c.nodes))}
	for _, node := range c.nodes {
		s.Nodes = append(s.Nodes, NodeSnapshot{
			ID: node.ID, Zone: node.Zone, Weight: node.Weight, Status: node.Status,
		})
	}
	sort.Slice(s.Nodes, func(i, j int) bool { return s.Nodes[i].ID < s.Nodes[j].ID })
	return s
}

// Restore replaces the cluster's ring and nodes with a snapshot. The ring is
// rebuilt from the snapshot's node list so ring and cluster metadata always
// agree, even for hand-edited imports.
func (c *Cluster) Restore(s Snapshot) error {
	ringSnap := s.Ring
	ringSnap.Nodes = make([]ring.NodeSnapshot, 0, len(s.Nodes))
	for _, ns := range s.Nodes {
		if ns.ID == "" {
			return ring.ErrEmptyNodeID
		}
		if !ns.Status.Valid() {
			return fmt.Errorf("%w: bad status %q", ErrInvalidNode, ns.Status)
		}
		ringSnap.Nodes = append(ringSnap.Nodes, ring.NodeSnapshot{ID: ns.ID, Weight: max(1, ns.Weight)})
	}
	r, err := ring.Restore(ringSnap)
	if err != nil {
		return err
	}

	nodes := make(map[string]*Node, len(s.Nodes))
	for _, ns := range s.Nodes {
		zone := ns.Zone
		if zone == "" {
			zone = "default"
		}
		nodes[ns.ID] = &Node{
			ID: ns.ID, Zone: zone, Weight: max(1, ns.Weight), Status: ns.Status,
			Cache: cache.New(c.cfg.NodeCapacity, c.cfg.NodeTTL),
		}
	}

	c.mu.Lock()
	c.ring = r
	c.nodes = nodes
	c.mu.Unlock()
	return nil
}
