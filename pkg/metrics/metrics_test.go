package metrics

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

func TestCounter(t *testing.T) {
	reg := NewRegistry()
	c := reg.Counter("requests_total", "Requests")
	c.Inc()
	c.Inc()
	c.Add(5)
	if got := c.Value(); got != 7 {
		t.Fatalf("counter = %v, want 7", got)
	}
	if again := reg.Counter("requests_total", "Requests"); again != c {
		t.Fatal("Counter did not return the existing metric")
	}
}

func TestGauge(t *testing.T) {
	reg := NewRegistry()
	g := reg.Gauge("temperature", "Temperature")
	g.Set(10)
	g.Inc()
	g.Dec()
	g.Dec()
	g.Add(2.5)
	if got := g.Value(); got != 11.5 {
		t.Fatalf("gauge = %v, want 11.5", got)
	}
}

func TestHistogram(t *testing.T) {
	reg := NewRegistry()
	h := reg.Histogram("latency_seconds", "Latency", []float64{0.1, 0.5, 1})
	h.Observe(0.05)
	h.Observe(0.2)
	h.Observe(2)

	d := h.Detail()
	if d.Count != 3 {
		t.Fatalf("count = %d", d.Count)
	}
	if d.Sum < 2.24 || d.Sum > 2.26 {
		t.Fatalf("sum = %v", d.Sum)
	}
	if d.Average < 0.74 || d.Average > 0.76 {
		t.Fatalf("average = %v", d.Average)
	}
	want := []uint64{1, 2, 2}
	for i, b := range d.Buckets {
		if b.Count != want[i] {
			t.Fatalf("bucket %d (%v) = %d, want %d", i, b.Le, b.Count, want[i])
		}
	}
}

func TestHistogramDefaultBuckets(t *testing.T) {
	h := newHistogram("h", "help", nil)
	if len(h.bounds) != len(DefBuckets) {
		t.Fatalf("bounds = %d, want %d", len(h.bounds), len(DefBuckets))
	}
	unsorted := newHistogram("u", "help", []float64{1, 0.1, 0.5})
	if unsorted.bounds[0] != 0.1 || unsorted.bounds[2] != 1 {
		t.Fatalf("buckets not sorted: %v", unsorted.bounds)
	}
}

func TestPrometheusOutput(t *testing.T) {
	reg := NewRegistry()
	reg.Counter("a_total", "A counter").Add(3)
	reg.Gauge("b_current", "A gauge").Set(1.5)
	reg.Histogram("c_seconds", "A histogram", []float64{1}).Observe(0.5)
	reg.Histogram("c_seconds", "A histogram", []float64{1}).Observe(2)

	var buf bytes.Buffer
	reg.WritePrometheus(&buf)
	out := buf.String()

	for _, want := range []string{
		"# HELP a_total A counter",
		"# TYPE a_total counter",
		"a_total 3",
		"# TYPE b_current gauge",
		"b_current 1.5",
		"c_seconds_bucket{le=\"1\"} 1",
		"c_seconds_bucket{le=\"+Inf\"} 2",
		"c_seconds_count 2",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("prometheus output missing %q:\n%s", want, out)
		}
	}
}

func TestSnapshotAndNames(t *testing.T) {
	reg := NewRegistry()
	reg.Counter("z_total", "Z").Inc()
	reg.Gauge("a_gauge", "A").Set(2)
	reg.Histogram("m_seconds", "M", []float64{1}).Observe(0.5)

	names := reg.Names()
	if len(names) != 3 || names[0] != "a_gauge" || names[1] != "m_seconds" || names[2] != "z_total" {
		t.Fatalf("names = %v", names)
	}

	snap := reg.Snapshot()
	if snap["z_total"].(float64) != 1 || snap["a_gauge"].(float64) != 2 {
		t.Fatalf("snapshot = %v", snap)
	}
	if detail, ok := snap["m_seconds"].(HistogramDetail); !ok || detail.Count != 1 {
		t.Fatalf("histogram snapshot = %#v", snap["m_seconds"])
	}
}

func TestConcurrentUse(t *testing.T) {
	reg := NewRegistry()
	c := reg.Counter("c", "c")
	h := reg.Histogram("h", "h", nil)
	g := reg.Gauge("g", "g")

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				c.Inc()
				h.Observe(0.01)
				g.Inc()
				g.Dec()
				_ = reg.Snapshot()
			}
		}()
	}
	wg.Wait()

	if got := c.Value(); got != 1600 {
		t.Fatalf("counter = %v, want 1600", got)
	}
	if got := h.Count(); got != 1600 {
		t.Fatalf("histogram count = %d, want 1600", got)
	}
}
