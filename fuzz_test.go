package ring

import (
	"bytes"
	"testing"
)

// FuzzSnapshot asserts that any ring survives a JSON snapshot round trip
// with identical routing behaviour.
func FuzzSnapshot(f *testing.F) {
	f.Add("node-a", "node-b", int(8), "salt")
	f.Add("", "x", int(1), "")
	f.Fuzz(func(t *testing.T, a, b string, replicas int, salt string) {
		if replicas <= 0 {
			replicas = 1
		}
		r := NewRing(replicas, WithSalt(salt))
		r.AddNode(a)
		r.AddWeightedNode(b, 2)

		var buf bytes.Buffer
		if err := r.WriteSnapshot(&buf); err != nil {
			// JSON cannot represent non-UTF-8 node ids; WriteSnapshot
			// rejects them instead of silently changing the ring.
			return
		}
		restored, err := LoadSnapshot(&buf)
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		for _, key := range []string{"", "k", a, b, "user:42"} {
			got, gotOK := restored.Get(key)
			want, wantOK := r.Get(key)
			if got != want || gotOK != wantOK {
				t.Fatalf("Get(%q) = %q,%v after restore; want %q,%v", key, got, gotOK, want, wantOK)
			}
		}
	})
}

// FuzzBoundedRing asserts bounded placement always returns a node of the
// underlying ring when the ring is non-empty.
func FuzzBoundedRing(f *testing.F) {
	f.Add("a", "b", "key", 5, 3)
	f.Fuzz(func(t *testing.T, a, b, key string, loadA, capA int) {
		r := NewRing(4)
		r.AddNode(a)
		r.AddNode(b)
		loads := map[string]int{a: abs(loadA), b: abs(capA)}
		bound := NewBoundedRing(r, 1.25, func(node string) (int, int) {
			return loads[node], abs(capA)
		})

		got, ok := bound.Get(key)
		if r.Len() == 0 {
			if ok {
				t.Fatal("empty ring returned a node")
			}
			return
		}
		if !ok {
			t.Fatal("non-empty ring returned no node")
		}
		if !r.HasNode(got) {
			t.Fatalf("bounded ring returned unknown node %q", got)
		}
	})
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
