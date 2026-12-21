package cluster

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/arnavsharma990/consistent-hash-ring/pkg/metrics"
)

func newTestCluster(t *testing.T, capacity int, nodes ...string) *Cluster {
	t.Helper()
	c := New(Config{
		Replicas:          60,
		ReplicationFactor: 3,
		NodeCapacity:      capacity,
		Registry:          metrics.NewRegistry(),
	})
	for i, id := range nodes {
		if err := c.AddNode(id, fmt.Sprintf("zone-%d", i), 1); err != nil {
			t.Fatalf("AddNode(%q): %v", id, err)
		}
	}
	return c
}

func TestAddNode(t *testing.T) {
	c := New(Config{Replicas: 10, NodeCapacity: 4})
	if err := c.AddNode("a", "z1", 3); err != nil {
		t.Fatalf("AddNode: %v", err)
	}
	info, ok := c.Node("a")
	if !ok {
		t.Fatal("Node(a) missing")
	}
	if info.Weight != 3 || info.Vnodes != 30 || info.Status != StatusUp || info.Capacity != 4 {
		t.Fatalf("node info = %+v", info)
	}

	if err := c.AddNode("a", "z1", 1); !errors.Is(err, ErrNodeExists) {
		t.Fatalf("duplicate add = %v", err)
	}
	if err := c.AddNode("", "z1", 1); !errors.Is(err, ErrInvalidNode) {
		t.Fatalf("empty id add = %v", err)
	}
}

func TestAddNodeDefaults(t *testing.T) {
	c := New(Config{})
	if err := c.AddNode("a", "", 0); err != nil {
		t.Fatalf("AddNode: %v", err)
	}
	info, _ := c.Node("a")
	if info.Zone != "default" || info.Weight != 1 {
		t.Fatalf("defaults = %+v", info)
	}
	cfg := c.Config()
	if cfg.Replicas == 0 || cfg.ReplicationFactor == 0 || cfg.NodeCapacity == 0 {
		t.Fatalf("config defaults = %+v", cfg)
	}
}

func TestNodesSorted(t *testing.T) {
	c := newTestCluster(t, 8, "c", "a", "b")
	got := c.Nodes()
	if len(got) != 3 || got[0].ID != "a" || got[1].ID != "b" || got[2].ID != "c" {
		t.Fatalf("nodes = %+v", got)
	}
}

func TestRemoveNode(t *testing.T) {
	c := newTestCluster(t, 8, "a", "b")
	if err := c.RemoveNode("a"); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
	if _, ok := c.Node("a"); ok {
		t.Fatal("a still present")
	}
	if err := c.RemoveNode("a"); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("second remove = %v", err)
	}
	for _, rep := range c.Route("key").Replicas {
		if rep.Node == "a" {
			t.Fatal("removed node still routed")
		}
	}
}

func TestSetStatusAndWeight(t *testing.T) {
	c := newTestCluster(t, 8, "a")
	if err := c.SetStatus("a", "broken"); !errors.Is(err, ErrInvalidNode) {
		t.Fatalf("bad status = %v", err)
	}
	if err := c.SetStatus("missing", StatusDown); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("missing node = %v", err)
	}
	if err := c.SetStatus("a", StatusDraining); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	if info, _ := c.Node("a"); info.Status != StatusDraining {
		t.Fatalf("status = %q", info.Status)
	}

	if err := c.SetWeight("a", 2); err != nil {
		t.Fatalf("SetWeight: %v", err)
	}
	if info, _ := c.Node("a"); info.Vnodes != 120 || info.Weight != 2 {
		t.Fatalf("after weight change = %+v", info)
	}
	if vnodes := c.Ring().Vnodes(); vnodes != 120 {
		t.Fatalf("ring vnodes = %d", vnodes)
	}
	if err := c.SetWeight("missing", 2); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("weight on missing = %v", err)
	}
}

func TestRouteEmptyCluster(t *testing.T) {
	c := New(Config{})
	route := c.Route("key")
	if route.Primary != "" || len(route.Replicas) != 0 {
		t.Fatalf("route = %+v", route)
	}
	if res := c.Get("key"); res.Found {
		t.Fatalf("get = %+v", res)
	}
}

func TestRouteReplication(t *testing.T) {
	c := newTestCluster(t, 8, "a", "b", "c", "d", "e")
	route := c.Route("user:42")
	if len(route.Replicas) != 3 {
		t.Fatalf("replicas = %d, want 3", len(route.Replicas))
	}
	if route.Primary != route.Replicas[0].Node || !route.Replicas[0].Primary {
		t.Fatalf("primary = %q, replicas = %+v", route.Primary, route.Replicas)
	}
	seen := map[string]bool{}
	for _, rep := range route.Replicas {
		if seen[rep.Node] {
			t.Fatalf("duplicate replica %q", rep.Node)
		}
		seen[rep.Node] = true
	}
	if len(route.Zones) != 3 {
		t.Fatalf("zones = %v, want 3 distinct", route.Zones)
	}

	all := c.RouteN("user:42", 99)
	if len(all.Replicas) != 5 {
		t.Fatalf("replicas with n=99 = %d, want 5", len(all.Replicas))
	}
	if n := c.RouteN("user:42", -1); len(n.Replicas) != 3 {
		t.Fatalf("replicas with n=-1 = %d, want 3", len(n.Replicas))
	}
}

func TestZoneAwareOrder(t *testing.T) {
	c := New(Config{Replicas: 30, ReplicationFactor: 3})
	// Two nodes in zone-1, one each in zone-2 and zone-3.
	mustAdd(t, c, "a", "zone-1")
	mustAdd(t, c, "b", "zone-1")
	mustAdd(t, c, "c", "zone-2")
	mustAdd(t, c, "d", "zone-3")

	for i := 0; i < 50; i++ {
		route := c.Route(fmt.Sprintf("key-%d", i))
		zones := map[string]bool{}
		for _, rep := range route.Replicas {
			zones[rep.Zone] = true
		}
		if len(zones) != 3 {
			t.Fatalf("key-%d zones = %v, want 3 distinct", i, route.Zones)
		}
	}
}

func mustAdd(t *testing.T, c *Cluster, id, zone string) {
	t.Helper()
	if err := c.AddNode(id, zone, 1); err != nil {
		t.Fatalf("AddNode(%q): %v", id, err)
	}
}

func TestFailover(t *testing.T) {
	c := newTestCluster(t, 8, "a", "b", "c")
	key := "user:42"

	ringPrimary, _ := c.Ring().Get(key)
	if ringPrimary == "" {
		t.Fatal("no ring primary")
	}
	if route := c.Route(key); route.Failover {
		t.Fatalf("healthy cluster reports failover: %+v", route)
	}

	if err := c.SetStatus(ringPrimary, StatusDown); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	route := c.Route(key)
	if !route.Failover {
		t.Fatalf("failover not reported: %+v", route)
	}
	if route.Primary == ringPrimary {
		t.Fatalf("down node %q still primary", ringPrimary)
	}
}

func TestPutGetDelete(t *testing.T) {
	c := newTestCluster(t, 8, "a", "b", "c", "d")

	route := c.Put("user:1", "alice")
	res := c.Get("user:1")
	if !res.Found || res.Value != "alice" || res.ServedBy != route.Primary {
		t.Fatalf("get = %+v (route %+v)", res, route)
	}

	// A read served by a replica after the primary missed is flagged.
	c.mu.RLock()
	primary := c.nodes[route.Primary]
	replica := c.nodes[route.Replicas[1].Node]
	c.mu.RUnlock()
	primary.Cache.Delete("user:1")
	replica.Cache.Set("user:1", "alice-replica")
	res = c.Get("user:1")
	if !res.Found || res.Value != "alice-replica" || !res.Fallback || res.ServedBy != route.Replicas[1].Node {
		t.Fatalf("fallback read = %+v", res)
	}

	if _, deleted := c.Delete("user:1"); !deleted {
		t.Fatal("Delete reported nothing")
	}
	if res := c.Get("user:1"); res.Found {
		t.Fatalf("value survived delete: %+v", res)
	}
	if _, deleted := c.Delete("user:1"); deleted {
		t.Fatal("second Delete reported a value")
	}
}

func TestGetFailsOverToReplica(t *testing.T) {
	c := newTestCluster(t, 8, "a", "b", "c")
	route := c.Put("k", "v")
	if err := c.SetStatus(route.Primary, StatusDown); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	res := c.Get("k")
	if !res.Found || res.Value != "v" {
		t.Fatalf("get after primary failure = %+v", res)
	}
	if res.Route.Failover != true {
		t.Fatalf("route = %+v, want failover", res.Route)
	}
}

func TestBoundedRouting(t *testing.T) {
	c := New(Config{
		Replicas:          10,
		ReplicationFactor: 1,
		NodeCapacity:      4,
		LoadFactor:        1.25,
	})
	mustAdd(t, c, "full", "zone-1")
	mustAdd(t, c, "free", "zone-2")

	// Saturate the cache of "full" directly.
	c.mu.RLock()
	full := c.nodes["full"]
	c.mu.RUnlock()
	for i := 0; i < 4; i++ {
		full.Cache.Set(fmt.Sprintf("fill-%d", i), "x")
	}

	// Find a key the plain ring assigns to "full".
	var key string
	for i := 0; i < 5000; i++ {
		candidate := fmt.Sprintf("key-%d", i)
		if owner, _ := c.Ring().Get(candidate); owner == "full" {
			key = candidate
			break
		}
	}
	if key == "" {
		t.Fatal("no key owned by full")
	}

	route := c.Route(key)
	if route.Primary != "free" || !route.Bounded {
		t.Fatalf("route = %+v, want bounded hop to free", route)
	}
}

func TestStats(t *testing.T) {
	c := newTestCluster(t, 8, "a", "b", "c")
	c.Put("k", "v")
	c.Get("k")
	c.Get("missing")

	stats := c.Stats()
	if stats.Nodes != 3 || stats.Healthy != 3 || stats.Down != 0 {
		t.Fatalf("health = %+v", stats)
	}
	if len(stats.Zones) != 3 || stats.Vnodes != 180 {
		t.Fatalf("zones = %v vnodes = %d", stats.Zones, stats.Vnodes)
	}
	if len(stats.Distribution.Nodes) != 3 {
		t.Fatalf("distribution = %+v", stats.Distribution)
	}
	// Put writes to 3 replicas, the read hits the primary and the missing
	// key is tried on all 3 replicas.
	if stats.Cache.Hits != 1 || stats.Cache.Misses != 3 || stats.Cache.Sets != 3 {
		t.Fatalf("cache = %+v", stats.Cache)
	}
	if len(stats.PerNode) != 3 {
		t.Fatalf("per node = %d", len(stats.PerNode))
	}
	if stats.Ring.Nodes != 3 {
		t.Fatalf("ring config = %+v", stats.Ring)
	}
}

func TestSnapshotRestore(t *testing.T) {
	c := newTestCluster(t, 8, "a", "b", "c")
	if err := c.SetStatus("b", StatusDown); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	if err := c.SetWeight("a", 2); err != nil {
		t.Fatalf("SetWeight: %v", err)
	}
	key := "user:42"
	before, _ := c.Ring().Get(key)

	snap := c.Snapshot()
	if len(snap.Nodes) != 3 {
		t.Fatalf("snapshot nodes = %d", len(snap.Nodes))
	}

	fresh := New(Config{Replicas: 60, ReplicationFactor: 3, NodeCapacity: 8})
	if err := fresh.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := len(fresh.Nodes()); got != 3 {
		t.Fatalf("restored nodes = %d", got)
	}
	if info, _ := fresh.Node("b"); info.Status != StatusDown {
		t.Fatalf("restored status = %q", info.Status)
	}
	if info, _ := fresh.Node("a"); info.Weight != 2 {
		t.Fatalf("restored weight = %d", info.Weight)
	}
	if after, _ := fresh.Ring().Get(key); after != before {
		t.Fatalf("routing changed after restore: %q != %q", after, before)
	}
}

func TestRestoreInvalid(t *testing.T) {
	c := New(Config{})
	good := c.Snapshot()

	bad := good
	bad.Nodes = []NodeSnapshot{{ID: "a", Status: "exploded"}}
	if err := c.Restore(bad); !errors.Is(err, ErrInvalidNode) {
		t.Fatalf("bad status = %v", err)
	}

	bad = good
	bad.Nodes = []NodeSnapshot{{ID: ""}}
	if err := c.Restore(bad); err == nil {
		t.Fatal("empty id accepted")
	}
}

func TestConcurrentChurn(t *testing.T) {
	c := newTestCluster(t, 16, "seed")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("node-%d", i)
			for j := 0; j < 10; j++ {
				_ = c.AddNode(id, "zone", 1)
				c.Route("key")
				c.Put("key", "value")
				c.Get("key")
				_ = c.SetStatus(id, StatusDraining)
				_ = c.SetWeight(id, 2)
				_ = c.SetStatus(id, StatusUp)
				_ = c.RemoveNode(id)
			}
		}(i)
	}
	wg.Wait()
	if got := len(c.Nodes()); got != 1 {
		t.Fatalf("nodes after churn = %d, want 1", got)
	}
}
