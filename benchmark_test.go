package ring

import "testing"

func mustRing(tb testing.TB, nodes []string, replicas int) *Ring {
	tb.Helper()
	r := NewRing(replicas)
	for _, node := range nodes {
		r.AddNode(node)
	}
	return r
}

func BenchmarkGet(b *testing.B) {
	r := mustRing(b, []string{"a", "b", "c", "d", "e"}, 150)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Get("user:42")
	}
}

func BenchmarkGetParallel(b *testing.B) {
	r := mustRing(b, []string{"a", "b", "c", "d", "e"}, 150)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			r.Get("user:42")
		}
	})
}

func BenchmarkGetN(b *testing.B) {
	r := mustRing(b, []string{"a", "b", "c", "d", "e"}, 150)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.GetN("user:42", 3)
	}
}

func BenchmarkLocate(b *testing.B) {
	r := mustRing(b, []string{"a", "b", "c", "d", "e"}, 150)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Locate("user:42")
	}
}

func BenchmarkAddNode(b *testing.B) {
	r := mustRing(b, []string{"a", "b", "c"}, 150)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.AddNode("node-" + itoa(i))
	}
}

func BenchmarkRemoveNode(b *testing.B) {
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		r := mustRing(b, []string{"a", "b", "c"}, 150)
		b.StartTimer()
		r.RemoveNode("b")
	}
}

func BenchmarkArcDistribution(b *testing.B) {
	r := mustRing(b, []string{"a", "b", "c", "d", "e"}, 150)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.ArcDistribution()
	}
}

func BenchmarkHashers(b *testing.B) {
	for _, h := range []Hasher{SHA256{}, FNV1a{}, Murmur3{}, Ketama{}} {
		b.Run(h.Name(), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				h.Sum64("user:42:session")
			}
		})
	}
}

// TestGetDoesNotAllocate pins the zero-allocation promise of Get.
func TestGetDoesNotAllocate(t *testing.T) {
	r := mustRing(t, []string{"a", "b", "c"}, 150)
	if allocs := testing.AllocsPerRun(1000, func() { r.Get("user:42") }); allocs != 0 {
		t.Fatalf("Get allocates %.1f times per call, want 0", allocs)
	}
}
