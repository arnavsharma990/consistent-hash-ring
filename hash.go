package ring

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"hash/fnv"
)

// Hasher maps an arbitrary key onto the 64-bit ring space. Implementations
// must be deterministic and safe for concurrent use.
type Hasher interface {
	// Sum64 returns the 64-bit ring position for key.
	Sum64(key string) uint64
	// Name identifies the hasher in configuration and snapshots.
	Name() string
}

// HasherFunc adapts a plain function to the Hasher interface.
type HasherFunc struct {
	name string
	fn   func(string) uint64
}

// NewHasherFunc wraps fn as a Hasher with the given name.
func NewHasherFunc(name string, fn func(string) uint64) HasherFunc {
	return HasherFunc{name: name, fn: fn}
}

// Sum64 calls the wrapped function.
func (h HasherFunc) Sum64(key string) uint64 { return h.fn(key) }

// Name returns the wrapped function's name.
func (h HasherFunc) Name() string { return h.name }

// SHA256 is the default Hasher: SHA-256 of the key, first 8 bytes read
// big-endian. Cryptographic mixing gives an even spread over the ring.
type SHA256 struct{}

// Sum64 implements Hasher.
func (SHA256) Sum64(key string) uint64 {
	sum := sha256.Sum256([]byte(key))
	return binary.BigEndian.Uint64(sum[:8])
}

// Name implements Hasher.
func (SHA256) Name() string { return "sha256" }

// FNV1a is a fast, non-cryptographic Hasher built on FNV-1a 64-bit. Prefer it
// when hashing throughput matters more than adversarial resistance.
type FNV1a struct{}

// Sum64 implements Hasher.
func (FNV1a) Sum64(key string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return h.Sum64()
}

// Name implements Hasher.
func (FNV1a) Name() string { return "fnv1a" }

// Murmur3 is Hasher over MurmurHash64A, a fast non-cryptographic hash with
// good avalanche behaviour.
type Murmur3 struct {
	// Seed mixes into every result. Zero is a fine default.
	Seed uint64
}

// Sum64 implements Hasher.
func (m Murmur3) Sum64(key string) uint64 {
	return murmur64A([]byte(key), m.Seed)
}

// Name implements Hasher.
func (m Murmur3) Name() string { return "murmur3" }

// Ketama is the classic memcached Hasher: MD5 of the key, sliced into four
// little-endian 32-bit points. It is provided for interoperability with
// existing memcached deployments.
//
// A single Sum64 call returns the first of the four points; use
// KetamaPoints when you need all four.
type Ketama struct{}

// Sum64 implements Hasher.
func (Ketama) Sum64(key string) uint64 {
	return ketamaPoints(key)[0]
}

// Name implements Hasher.
func (Ketama) Name() string { return "ketama" }

// ketamaPoints returns the four 32-bit points derived from the MD5 digest of
// key, matching libketama's layout.
func ketamaPoints(key string) [4]uint64 {
	sum := md5.Sum([]byte(key))
	return [4]uint64{
		uint64(sum[3])<<24 | uint64(sum[2])<<16 | uint64(sum[1])<<8 | uint64(sum[0]),
		uint64(sum[7])<<24 | uint64(sum[6])<<16 | uint64(sum[5])<<8 | uint64(sum[4]),
		uint64(sum[11])<<24 | uint64(sum[10])<<16 | uint64(sum[9])<<8 | uint64(sum[8]),
		uint64(sum[15])<<24 | uint64(sum[14])<<16 | uint64(sum[13])<<8 | uint64(sum[12]),
	}
}

const (
	murmurM = 0xc6a4a7935bd1e995
	murmurR = 47
)

// murmur64A is MurmurHash64A.
func murmur64A(data []byte, seed uint64) uint64 {
	h := seed ^ uint64(len(data))*murmurM
	for len(data) >= 8 {
		k := binary.LittleEndian.Uint64(data)
		k *= murmurM
		k ^= k >> murmurR
		k *= murmurM
		h ^= k
		h *= murmurM
		data = data[8:]
	}
	switch len(data) {
	case 7:
		h ^= uint64(data[6]) << 48
		fallthrough
	case 6:
		h ^= uint64(data[5]) << 40
		fallthrough
	case 5:
		h ^= uint64(data[4]) << 32
		fallthrough
	case 4:
		h ^= uint64(data[3]) << 24
		fallthrough
	case 3:
		h ^= uint64(data[2]) << 16
		fallthrough
	case 2:
		h ^= uint64(data[1]) << 8
		fallthrough
	case 1:
		h ^= uint64(data[0])
		h *= murmurM
	}
	h ^= h >> murmurR
	h *= murmurM
	h ^= h >> murmurR
	return h
}

// hasherByName resolves a hasher name from a snapshot. Unknown names return
// ErrUnknownHasher.
func hasherByName(name string) (Hasher, error) {
	switch name {
	case "sha256", "":
		return SHA256{}, nil
	case "fnv1a":
		return FNV1a{}, nil
	case "murmur3":
		return Murmur3{}, nil
	case "ketama":
		return Ketama{}, nil
	default:
		return nil, ErrUnknownHasher
	}
}
