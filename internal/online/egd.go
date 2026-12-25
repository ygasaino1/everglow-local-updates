package online

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

var errBadDelta = errors.New("invalid update diff")

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (c cancelReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// rebuild applies an EGD1 diff to old and writes the result to out, returning
// its SHA-256. The format is "EGD1", the new size, then spans until that size
// is reached: an operation byte, a length, and either an offset in the old file
// (0, copy) or the literal bytes (1). Integers are little-endian int64.
func rebuild(ctx context.Context, old, diff, out string, size int64, tick func(int64)) (string, error) {
	src, err := os.Open(old)
	if err != nil {
		return "", err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return "", err
	}
	d, err := os.Open(diff)
	if err != nil {
		return "", err
	}
	defer d.Close()
	r := bufio.NewReaderSize(d, 1<<20)
	bad := func(format string, a ...any) (string, error) {
		return "", fmt.Errorf("%w: "+format, append([]any{errBadDelta}, a...)...)
	}
	var head [12]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return bad("shorter than its header")
	}
	if string(head[:4]) != "EGD1" {
		return bad("format is %q, only \"EGD1\" is supported", head[:4])
	}
	if n := int64(binary.LittleEndian.Uint64(head[4:])); n != size {
		return bad("builds %d bytes, the manifest says %d", n, size)
	}
	dst, err := os.Create(out)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	h := sha256.New()
	w := io.MultiWriter(dst, h)
	buf := make([]byte, 1<<20)
	int64le := func() (int64, error) {
		var b [8]byte
		_, err := io.ReadFull(r, b[:])
		return int64(binary.LittleEndian.Uint64(b[:])), err
	}
	for done := int64(0); done < size; {
		op, err := r.ReadByte()
		if err != nil {
			return bad("ends after %d of %d bytes", done, size)
		}
		n, err := int64le()
		if err != nil || n <= 0 || n > size-done {
			return bad("invalid span length %d at output byte %d", n, done)
		}
		var from io.Reader = r
		if op == 0 {
			off, err := int64le()
			if err != nil || off < 0 || off > st.Size() || n > st.Size()-off {
				return bad("copies %d bytes at %d from an old file of %d bytes", n, off, st.Size())
			}
			from = io.NewSectionReader(src, off, n)
		} else if op != 1 {
			return bad("unknown operation %d at output byte %d", op, done)
		}
		for left := n; left > 0; {
			m, err := io.ReadFull(cancelReader{ctx, from}, buf[:min(left, int64(len(buf)))])
			if err != nil {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				return bad("data ends early at output byte %d", done)
			}
			if _, err := w.Write(buf[:m]); err != nil {
				return "", err
			}
			left -= int64(m)
			done += int64(m)
			tick(done)
		}
	}
	if _, err := r.ReadByte(); err != io.EOF {
		return bad("has extra data after the last span")
	}
	if err := dst.Sync(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), dst.Close()
}
