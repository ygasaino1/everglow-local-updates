package core

import (
	"context"
	"io"
	"os"
)

// segment is a run of the new file: either copied from the old file at off, or
// fetched from the source.
type segment struct {
	at, n int64 // position and length in the new file
	off   int64 // position in the old file; -1 means fetch
}

// plan lays out the new file, merging neighboring runs.
func segments(old, new []Chunk) []segment {
	at := map[string]int64{}
	var off int64
	for _, c := range old {
		at[string(c.ID)] = off
		off += int64(c.N)
	}
	var out []segment
	var pos int64
	for _, c := range new {
		s := segment{at: pos, n: int64(c.N), off: -1}
		if o, ok := at[string(c.ID)]; ok {
			s.off = o
		}
		pos += s.n
		if k := len(out) - 1; k >= 0 {
			p := &out[k]
			if p.off < 0 && s.off < 0 || p.off >= 0 && s.off == p.off+p.n {
				p.n += s.n
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// opener returns the new file's bytes starting at offset from.
type opener func(ctx context.Context, from int64) (io.ReadCloser, error)

type deltaReader struct {
	ctx     context.Context
	segs    []segment
	pos     int64
	old     string
	fetch   func(ctx context.Context, from, n int64) (io.ReadCloser, error)
	fetched func(int)
	cur     io.ReadCloser
	remote  bool
	left    int64
}

func (d *deltaReader) Read(p []byte) (int, error) {
	for d.left == 0 {
		d.Close()
		for len(d.segs) > 0 && d.segs[0].at+d.segs[0].n <= d.pos {
			d.segs = d.segs[1:]
		}
		if len(d.segs) == 0 {
			return 0, io.EOF
		}
		s := d.segs[0]
		skip := d.pos - s.at
		n := s.n - skip
		if s.off < 0 {
			r, err := d.fetch(d.ctx, d.pos, n)
			if err != nil {
				return 0, err
			}
			d.cur, d.remote = r, true
		} else {
			f, err := os.Open(d.old)
			if err != nil {
				return 0, err
			}
			d.cur, d.remote = struct {
				io.Reader
				io.Closer
			}{io.NewSectionReader(f, s.off+skip, n), f}, false
		}
		d.left = n
	}
	n, err := d.cur.Read(p[:min(int64(len(p)), d.left)])
	d.pos += int64(n)
	d.left -= int64(n)
	if d.remote {
		d.fetched(n)
	}
	if err == io.EOF {
		err = nil
		if d.left > 0 {
			err = io.ErrUnexpectedEOF
		}
	}
	return n, err
}

func (d *deltaReader) Close() error {
	if d.cur == nil {
		return nil
	}
	err := d.cur.Close()
	d.cur, d.left = nil, 0
	return err
}
