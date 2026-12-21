package ring

import "testing"

func TestSHA256KnownValue(t *testing.T) {
	// sha256("hello") starts with 2cf24dba5fb0a30e.
	if got, want := (SHA256{}).Sum64("hello"), uint64(0x2cf24dba5fb0a30e); got != want {
		t.Fatalf("SHA256.Sum64(hello) = %#x, want %#x", got, want)
	}
}

func TestFNV1aKnownValue(t *testing.T) {
	// FNV-1a 64-bit of "hello".
	if got, want := (FNV1a{}).Sum64("hello"), uint64(0xa430d84680aabd0b); got != want {
		t.Fatalf("FNV1a.Sum64(hello) = %#x, want %#x", got, want)
	}
}

func TestKetamaKnownValue(t *testing.T) {
	// MD5("") = d41d8cd98f00b204e9800998ecf8427e; the first point is the
	// first four bytes read little-endian.
	if got, want := (Ketama{}).Sum64(""), uint64(0xd98c1dd4); got != want {
		t.Fatalf("Ketama.Sum64(empty) = %#x, want %#x", got, want)
	}
	points := ketamaPoints("")
	if points[1] != 0x04b2008f || points[2] != 0x980980e9 || points[3] != 0x7e42f8ec {
		t.Fatalf("ketamaPoints(empty) = %#x", points)
	}
}

func TestHashersDeterministic(t *testing.T) {
	hashers := []Hasher{SHA256{}, FNV1a{}, Murmur3{}, Murmur3{Seed: 42}, Ketama{}}
	for _, h := range hashers {
		for _, key := range []string{"", "a", "user:42", "the quick brown fox"} {
			if h.Sum64(key) != h.Sum64(key) {
				t.Fatalf("%s is not deterministic for %q", h.Name(), key)
			}
		}
		if h.Name() == "" {
			t.Fatal("hasher has empty name")
		}
	}
}

func TestMurmurSeedChangesOutput(t *testing.T) {
	if (Murmur3{}).Sum64("key") == (Murmur3{Seed: 1}).Sum64("key") {
		t.Fatal("seed did not change murmur3 output")
	}
}

// TestHasherSpread checks coarse uniformity: with keys hashed into 64
// buckets every bucket should receive a reasonable share.
func TestHasherSpread(t *testing.T) {
	const (
		keys    = 20000
		buckets = 64
	)
	for _, h := range []Hasher{SHA256{}, FNV1a{}, Murmur3{}, Ketama{}} {
		counts := make([]int, buckets)
		for i := 0; i < keys; i++ {
			counts[h.Sum64("spread:"+itoa(i))%buckets]++
		}
		want := float64(keys) / buckets
		for b, got := range counts {
			if float64(got) < want*0.6 || float64(got) > want*1.4 {
				t.Fatalf("%s bucket %d = %d, want near %.0f", h.Name(), b, got, want)
			}
		}
	}
}

func TestHasherFunc(t *testing.T) {
	h := NewHasherFunc("constant", func(string) uint64 { return 7 })
	if h.Sum64("anything") != 7 || h.Name() != "constant" {
		t.Fatalf("HasherFunc = %d, %q", h.Sum64("anything"), h.Name())
	}
}

func TestWithHasher(t *testing.T) {
	r := NewRing(4, WithHasher(FNV1a{}))
	if r.HasherName() != "fnv1a" {
		t.Fatalf("HasherName() = %q", r.HasherName())
	}
	r = NewRing(4, WithHasher(nil)) // ignored
	if r.HasherName() != "sha256" {
		t.Fatalf("HasherName() after nil = %q", r.HasherName())
	}
}
