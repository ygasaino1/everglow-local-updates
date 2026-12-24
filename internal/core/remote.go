package core

import (
	"context"
	"io"
)

// Remote is the source of a sync. It is only ever read.
type Remote interface {
	// State returns hashes.json and installed.json, or why the source is not ready.
	State(ctx context.Context) (raw, installed []byte, err error)
	// Open streams n bytes of a manifest file starting at from.
	Open(ctx context.Context, path string, from, n int64) (io.ReadCloser, error)
	// Chunks returns the chunk list of a manifest file.
	Chunks(ctx context.Context, path string) ([]Chunk, error)
}

// Fetch takes a validated snapshot of the remote's state.
func Fetch(ctx context.Context, r Remote) (*Source, error) {
	raw, inst, err := r.State(ctx)
	if err != nil {
		return nil, err
	}
	files, err := parseManifest(raw)
	if err != nil {
		return nil, err
	}
	return &Source{Remote: r, Raw: raw, Installed: inst, Files: files}, nil
}

// Reporter is a Remote that can describe what it is busy with.
type Reporter interface {
	Busy(ctx context.Context) string
}
