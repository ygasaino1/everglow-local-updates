package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// DeltaMin is the smallest file worth transferring as a delta.
var DeltaMin int64 = 64 << 20

// Chunk sizes. Changing these or the gear table requires a new cacheDir name.
const (
	chunkBits = 18 // about 256 KB
	chunkMin  = 1 << (chunkBits - 2)
	chunkMax  = 1 << (chunkBits + 2)
	cacheDir  = "chunks"
)

// Chunk is a content-defined piece of a file.
type Chunk struct {
	N  int    `json:"n"`
	ID []byte `json:"id"` // SHA-256
}

var gear [256]uint64

func init() { // fixed pseudo-random table (splitmix64)
	x := uint64(1)
	for i := range gear {
		x += 0x9e3779b97f4a7c15
		z := (x ^ x>>30) * 0xbf58476d1ce4e5b9
		z = (z ^ z>>27) * 0x94d049bb133111eb
		gear[i] = z ^ z>>31
	}
}

type chunker struct {
	n    int
	roll uint64
	h    hash.Hash
	out  []Chunk
}

func (c *chunker) cut() {
	if c.n > 0 {
		c.out = append(c.out, Chunk{c.n, c.h.Sum(nil)})
		c.h.Reset()
		c.n, c.roll = 0, 0
	}
}

func (c *chunker) Write(p []byte) (int, error) {
	const mask = uint64(1<<chunkBits-1) << (64 - chunkBits)
	from := 0
	for i, b := range p {
		c.roll = c.roll<<1 + gear[b]
		c.n++
		if c.n >= chunkMax || c.n >= chunkMin && c.roll&mask == 0 {
			c.h.Write(p[from : i+1])
			from = i + 1
			c.cut()
		}
	}
	c.h.Write(p[from:])
	return len(p), nil
}

type meter struct {
	n    int64
	tick func(int64)
}

func (m *meter) Write(p []byte) (int, error) {
	m.n += int64(len(p))
	if m.tick != nil {
		m.tick(m.n)
	}
	return len(p), nil
}

// ChunkFile splits a file and returns the pieces and the whole file's SHA-256.
// progress, if not nil, receives the number of bytes read so far.
func ChunkFile(ctx context.Context, path string, progress func(int64)) ([]Chunk, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	c := &chunker{h: sha256.New()}
	whole := sha256.New()
	if _, err := io.CopyBuffer(io.MultiWriter(c, whole, &meter{tick: progress}), ctxReader{ctx, f}, make([]byte, 1<<20)); err != nil {
		return nil, "", err
	}
	c.cut()
	return c.out, hex.EncodeToString(whole.Sum(nil)), nil
}

func total(list []Chunk) (n int64) {
	for _, c := range list {
		n += int64(c.N)
	}
	return
}

// ValidChunks reports whether list can describe a file of the given size.
func ValidChunks(list []Chunk, size int64) bool {
	for _, c := range list {
		if c.N <= 0 || c.N > chunkMax || len(c.ID) != sha256.Size {
			return false
		}
	}
	return total(list) == size
}

func cachePath(root, sha string) string {
	return filepath.Join(root, StageDir, cacheDir, strings.ToLower(sha)+".idx")
}

// ReadCache returns the cached chunk list for a file with this hash and size.
func ReadCache(root, sha string, size int64) ([]Chunk, bool) {
	b, err := os.ReadFile(cachePath(root, sha))
	if err != nil {
		return nil, false
	}
	var list []Chunk
	if json.NewDecoder(bytes.NewReader(b)).Decode(&list) != nil || !ValidChunks(list, size) {
		return nil, false
	}
	return list, true
}

// WriteCache stores a chunk list under the file's hash.
func WriteCache(root, sha string, list []Chunk) error {
	p := cachePath(root, sha)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return writeAtomic(p, b)
}

// PruneCache removes entries for hashes that the manifest no longer lists.
func PruneCache(root string, m Manifest) {
	keep := map[string]bool{}
	for _, e := range m {
		keep[strings.ToLower(e.SHA256)+".idx"] = true
	}
	dir := filepath.Join(root, StageDir, cacheDir)
	list, _ := os.ReadDir(dir)
	for _, f := range list {
		if !keep[f.Name()] {
			_ = os.Remove(filepath.Join(dir, f.Name()))
		}
	}
}

// Index returns the chunk list of a file in root, using the cache. A list is
// cached and returned only if the file still matches the manifest entry.
func Index(ctx context.Context, root, rel string, e Entry, progress func(int64)) ([]Chunk, error) {
	if list, ok := ReadCache(root, e.SHA256, e.Size); ok {
		return list, nil
	}
	list, sum, err := ChunkFile(ctx, full(root, rel), progress)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(sum, e.SHA256) {
		return nil, errors.New("file does not match hashes.json: " + rel)
	}
	// An unwritable cache only costs time later.
	_ = WriteCache(root, e.SHA256, list)
	return list, nil
}
