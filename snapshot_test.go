package ring

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func buildSnapshotRing(t *testing.T) *Ring {
	t.Helper()
	r := NewRing(17, WithSalt("prod"), WithHasher(Murmur3{Seed: 9}), WithReplicationFactor(4))
	r.AddWeightedNode("node-a", 3)
	r.AddNode("node-b")
	r.AddWeightedNode("node-c", 2)
	return r
}

func TestSnapshotRoundTrip(t *testing.T) {
	orig := buildSnapshotRing(t)
	snap := orig.Snapshot()

	if snap.Version != SnapshotVersion || len(snap.Nodes) != 3 {
		t.Fatalf("snapshot = %+v", snap)
	}

	restored, err := Restore(snap)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got, want := restored.Config(), orig.Config(); got != want {
		t.Fatalf("config = %+v, want %+v", got, want)
	}
	for _, key := range []string{"user:1", "user:2", "tenant/x", ""} {
		a, _ := orig.Get(key)
		b, _ := restored.Get(key)
		if a != b {
			t.Fatalf("Get(%q) = %q after restore, want %q", key, b, a)
		}
	}
	if !restored.HasNode("node-a") || restored.Weight("node-a") != 3 {
		t.Fatalf("restored nodes = %v", restored.Nodes())
	}
}

func TestSnapshotJSONRoundTrip(t *testing.T) {
	orig := buildSnapshotRing(t)
	var buf bytes.Buffer
	if err := orig.WriteSnapshot(&buf); err != nil {
		t.Fatalf("WriteSnapshot: %v", err)
	}
	if !strings.Contains(buf.String(), "\"hasher\": \"murmur3\"") {
		t.Fatalf("snapshot JSON = %s", buf.String())
	}

	restored, err := LoadSnapshot(&buf)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if restored.Vnodes() != orig.Vnodes() || restored.Len() != orig.Len() {
		t.Fatalf("restored = %d vnodes / %d nodes, want %d / %d",
			restored.Vnodes(), restored.Len(), orig.Vnodes(), orig.Len())
	}
}

func TestSnapshotEmptyRing(t *testing.T) {
	r := NewRing(10)
	restored, err := Restore(r.Snapshot())
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Len() != 0 || restored.Replicas() != 10 {
		t.Fatalf("restored empty ring: %+v", restored.Config())
	}
}

func TestRestoreErrors(t *testing.T) {
	if _, err := Restore(Snapshot{Version: 99}); !errors.Is(err, ErrUnsupportedSnapshot) {
		t.Fatalf("version error = %v", err)
	}
	if _, err := Restore(Snapshot{Version: 1, Hasher: "nope"}); !errors.Is(err, ErrUnknownHasher) {
		t.Fatalf("hasher error = %v", err)
	}
	if _, err := Restore(Snapshot{Version: 1, Nodes: []NodeSnapshot{{ID: ""}}}); !errors.Is(err, ErrEmptyNodeID) {
		t.Fatalf("node error = %v", err)
	}
}

func TestRestoreVersionZeroAccepted(t *testing.T) {
	restored, err := Restore(Snapshot{Replicas: 5, Nodes: []NodeSnapshot{{ID: "a", Weight: 2}}})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Vnodes() != 10 {
		t.Fatalf("vnodes = %d, want 10", restored.Vnodes())
	}
}

func TestLoadSnapshotRejectsUnknownFields(t *testing.T) {
	_, err := LoadSnapshot(strings.NewReader(`{"version":1,"bogus":true}`))
	if err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("err = %v, want unknown field", err)
	}
}

func TestWriteSnapshotRejectsInvalidUTF8(t *testing.T) {
	r := NewRing(4)
	r.AddNode(string([]byte{0xd3}))

	var buf bytes.Buffer
	if err := r.WriteSnapshot(&buf); err == nil {
		t.Fatal("invalid UTF-8 node id accepted by WriteSnapshot")
	}

	// The in-memory snapshot is lossless for arbitrary strings.
	restored, err := Restore(r.Snapshot())
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for _, key := range []string{"", "user:1", "ünïcode"} {
		want, _ := r.Get(key)
		got, _ := restored.Get(key)
		if want != got {
			t.Fatalf("Get(%q) = %q after restore, want %q", key, got, want)
		}
	}
}

func TestLoadSnapshotRejectsMalformedJSON(t *testing.T) {
	if _, err := LoadSnapshot(strings.NewReader("{")); err == nil {
		t.Fatal("malformed JSON accepted")
	}
}
