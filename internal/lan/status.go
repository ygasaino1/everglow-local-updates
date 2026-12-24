package lan

import (
	"fmt"
	"sync"
	"time"
)

// Status is what a server reports about itself.
type Status struct {
	DeltaMin int64  `json:"delta_min"`
	File     string `json:"file"` // being indexed now, empty when idle
	Done     int64  `json:"done"`
	Size     int64  `json:"size"`

	Left      int   `json:"left"`  // files still to index, including File
	Total     int   `json:"total"` // files the background pass started with
	LeftBytes int64 `json:"left_bytes"`
	ETA       int64 `json:"eta_s"` // seconds, 0 if not yet known
}

// Text describes the indexing in one line.
func (s Status) Text() string {
	if s.File == "" {
		return ""
	}
	t := fmt.Sprintf("indexing %s %d%%", s.File, s.Done*100/max(s.Size, 1))
	if s.Left > 0 {
		t += fmt.Sprintf(" · %d of %d large files left", s.Left, s.Total)
		if s.ETA > 0 {
			t += ", about " + (time.Duration(s.ETA) * time.Second).String()
		}
	}
	return t
}

type tracker struct {
	mu         sync.Mutex
	file       string
	done, size int64
	pending    map[string]int64 // not yet indexed by the background pass
	total      int
	read       int64 // bytes and time spent indexing, for the estimate
	spent      time.Duration
	started    time.Time
}

func (t *tracker) queue(pending map[string]int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pending, t.total = pending, len(pending)
}

func (t *tracker) begin(file string, size int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.file, t.size, t.done, t.started = file, size, 0, time.Now()
}

func (t *tracker) progress(done int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done = done
}

func (t *tracker) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.read += t.done
	t.spent += time.Since(t.started)
	t.file, t.done, t.size = "", 0, 0
}

func (t *tracker) finish(file string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.pending, file)
}

func (t *tracker) status() Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := Status{File: t.file, Done: t.done, Size: t.size, Left: len(t.pending), Total: t.total}
	for p, n := range t.pending {
		s.LeftBytes += n
		if p == t.file {
			s.LeftBytes -= t.done
		}
	}
	read, spent := t.read+t.done, t.spent
	if t.file != "" {
		spent += time.Since(t.started)
	}
	if read > 0 && spent > time.Second {
		s.ETA = int64(float64(s.LeftBytes) / float64(read) * spent.Seconds())
	}
	return s
}
