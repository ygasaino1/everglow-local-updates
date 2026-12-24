package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
	"github.com/ygasaino1/everglow-local-updates/internal/online"
)

// updateOnline updates this PC from the official server.
func updateOnline() string {
	cfg := loadSettings()
	server := online.Official()
	step := 0
	repair := false
	var plan *online.Plan
	var received int64
	for {
		switch step {
		case 0:
			dir, result := browse("Online update · 1/3 Game folder on this PC", defaultTarget(exeDir(), cfg.Target), true, checkTarget)
			if result != "ok" {
				return "Cancelled."
			}
			cfg.Target, step = dir, 1
			saveSettings(cfg)
		case 1:
			section = "Online update · 2/3 Mode"
			rows := []row{item("c", "Check", "hash only files whose size or time changed"),
				item("r", "Repair", "hash every game file (slow)")}
			i, k := choose([]string{field("Game folder", fit(cfg.Target, frameWidth()-16)),
				field("Release", installedRelease(cfg.Target))}, rows,
				"Enter select · Backspace back · q quit", 0, "back", "q")
			switch k {
			case "back":
				step = 0
			case "enter":
				repair, step = i == 1, 2
			default:
				return "Cancelled."
			}
		case 2:
			section = "Online update · 3/3 Checking"
			var err error
			plan, received, err = scanOnline(server, cfg.Target, repair)
			if errors.Is(err, context.Canceled) {
				step = 1
				continue
			}
			if err != nil {
				if !notice(red+"Check failed", err.Error()) {
					return "Stopped: " + err.Error()
				}
				step = 1
				continue
			}
			step = 3
		case 3:
			section = "Online update · Report"
			switch reportOnline(plan, received) {
			case "back":
				step = 1
				continue
			case "quit":
				return "Nothing in the game was changed."
			}
			if gameRunning() {
				notice(red+"The game or launcher is running", "Close it, then accept again.")
				continue
			}
			started := time.Now()
			section = "Online update · Transfer"
			fetched, err := applyOnline(plan)
			if err == nil {
				return summaryOnline(plan, fetched, time.Since(started))
			}
			var resume *online.ResumeError
			if errors.As(err, &resume) {
				drainKeys()
				i, k := choose([]string{
					" " + bold + red + "Cannot resume " + fit(resume.Path, frameWidth()-16),
					fmt.Sprintf(" Starting again downloads all %s.", size(resume.Blob.Size))},
					[]row{item("k", "Keep", "the partial file and stop"), item("y", "Download again", "discard the partial file")},
					"Enter select · q quit", 0, "q")
				if k != "enter" || i != 1 {
					return "Stopped. The partial download was kept."
				}
				online.Discard(plan.Game, resume.Blob)
				step = 2
				continue
			}
			if !notice(red+"Stopped before finishing", err.Error(), "Downloads are kept. Press Enter to check again, q to quit.") {
				return "Stopped: " + err.Error() + "\nRun again to continue; downloads are resumed."
			}
			step = 2
		}
	}
}

func scanOnline(server online.Server, game string, repair bool) (*online.Plan, int64, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer keepAwake()()
	var mu sync.Mutex
	var done, total int
	path := "fetching the release list"
	var plan *online.Plan
	var received int64
	result := make(chan error, 1)
	go func() {
		release, n, err := server.Manifest(ctx, game)
		received = n
		if err == nil {
			plan, err = online.Scan(ctx, server, release, game, repair, func(d, t int, p string) {
				mu.Lock()
				done, total, path = d, t, p
				mu.Unlock()
			})
		}
		result <- err
	}()
	clock := time.NewTicker(100 * time.Millisecond)
	defer clock.Stop()
	start, spin := time.Now(), 0
	for {
		select {
		case err := <-result:
			return plan, received, err
		case k := <-keys:
			if k == "esc" || k == "quit" {
				cancel()
			}
		case <-clock.C:
			mu.Lock()
			d, t, p := done, total, path
			mu.Unlock()
			spin++
			show(checking(d, t, p, spin, time.Since(start)), "Esc cancel")
		}
	}
}

// reportOnline returns "go", "back" or "quit".
func reportOnline(p *online.Plan, received int64) string {
	var count [3]int
	var rows []row
	for _, kind := range []core.Kind{core.Add, core.Replace, core.Delete} {
		for _, c := range p.Changes {
			if c.Kind != kind {
				continue
			}
			count[kind]++
			color, sign := [3]string{green, yellow, red}[kind], [3]string{"+", "~", "-"}[kind]
			path := fit(c.Path, frameWidth()-32)
			text := fmt.Sprintf("%s %10s  %-14s %s", sign, size(c.OldSize), "", path)
			if kind != core.Delete {
				how := "full"
				if c.Delta != nil {
					how = "diff " + size(c.Blob().Size)
				}
				text = fmt.Sprintf("%s %10s  %-14s %s", sign, size(c.File.Size), how, path)
			}
			rows = append(rows, row{text: text, color: color})
		}
	}
	fullSize, download, space := p.Totals()
	changes := []string{
		field("Changes", fmt.Sprintf("%s+%d add  %s~%d replace  %s-%d delete%s  %d unchanged", green, count[0], yellow, count[1], red, count[2], reset,
			len(p.Release.Files)-count[0]-count[1])),
		field("To download", bold+size(download)+reset+"  (files changing: "+size(fullSize)+")"),
		field("Space needed", size(space))}
	if p.Stale > 0 {
		changes = append(changes, field("Old downloads", yellow+size(p.Stale)+" no longer match; will be removed"))
	}
	free, known := freeSpace(p.Game)
	short := known && free < space+256<<20
	if short {
		changes = append(changes, field("Problem", red+"not enough free space, "+size(free)+" available"))
	}
	if len(rows) == 0 {
		rows = []row{{text: "Already up to date. Accept to record the release.", color: green}}
	}
	drainKeys()
	at := 0
	_, h := termSize()
	// Details are shown when they leave room for the file list.
	details := h-len(releaseInfo(p.Release, received, frameWidth()))-len(changes) >= 12
	for {
		header := []string{field("Release", p.Release.Version)}
		if details {
			header = releaseInfo(p.Release, received, frameWidth())
		}
		i, k := choose(append(header, changes...), rows,
			"↑↓ scroll · y accept · i release details · Backspace back · q quit", at, "y", "i", "back", "q")
		at = max(i, 0)
		switch {
		case k == "i":
			details = !details
		case k == "y" && !short:
			return "go"
		case k == "back":
			return "back"
		case k == "q" || k == "quit":
			return "quit"
		}
	}
}

// releaseInfo describes a release, with its notes in full.
func releaseInfo(r *online.Release, received int64, width int) []string {
	var total int64
	count, bytes := map[string]int{}, map[string]int64{}
	for _, f := range r.Files {
		total += f.Size
		count[f.Kind]++
		bytes[f.Kind] += f.Size
	}
	list := "unchanged since the last check"
	if received > 0 {
		list = size(received) + " received"
	}
	lines := []string{
		field("Release", bold+r.Version+reset),
		field("Client", fmt.Sprintf("%s, build %d", r.Realm, r.ClientBuild)),
		field("Signature", fmt.Sprintf("OK (RSA-%d) · payload %.16s", r.KeyBits, r.PayloadSHA256)),
		field("Release list", list),
		field("Total", fmt.Sprintf("%s in %d files", size(total), len(r.Files))),
	}
	kinds := make([]string, 0, len(count))
	for k := range count {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		lines = append(lines, field("  "+k, fmt.Sprintf("%4d files  %10s", count[k], size(bytes[k]))))
	}
	lines = append(lines, field("Launcher", fmt.Sprintf("%s · storefront %s", r.Launcher.Version, r.Storefront.Version)),
		field("Shadowlands", fmt.Sprintf("%s (%d files)", r.Shadowlands.Version, len(r.Shadowlands.Files))))
	for i, l := range wrap(r.Notes, width-17) {
		label := ""
		if i == 0 {
			label = "Notes"
		}
		lines = append(lines, field(label, l))
	}
	return lines
}

// wrap breaks text into lines of at most width characters, dropping control
// characters so that server text cannot drive the terminal.
func wrap(text string, width int) []string {
	width = max(width, 20)
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, text)
	var out []string
	line := ""
	for _, word := range strings.Fields(text) {
		for r := []rune(word); len(r) > width; r = []rune(word) {
			if line != "" {
				out, line = append(out, line), ""
			}
			out, word = append(out, string(r[:width])), string(r[width:])
		}
		switch {
		case line == "":
			line = word
		case len([]rune(line))+1+len([]rune(word)) <= width:
			line += " " + word
		default:
			out, line = append(out, line), word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func applyOnline(p *online.Plan) (int64, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer keepAwake()()
	var mu sync.Mutex
	var cur online.Progress
	done := make(chan error, 1)
	go func() {
		done <- online.Apply(ctx, p, func(pr online.Progress) {
			mu.Lock()
			cur = pr
			mu.Unlock()
		})
	}()
	clock := time.NewTicker(200 * time.Millisecond)
	defer clock.Stop()
	var last int64
	var speed float64
	then := time.Now()
	for {
		select {
		case err := <-done:
			if errors.Is(err, context.Canceled) {
				err = errors.New("paused by you")
			}
			return cur.Fetched, err
		case k := <-keys:
			if k == "esc" || k == "quit" {
				cancel()
			}
		case now := <-clock.C:
			mu.Lock()
			c := cur
			mu.Unlock()
			if dt := now.Sub(then).Seconds(); dt >= 1 {
				speed = 0.7*speed + 0.3*float64(max(c.Fetched-last, 0))/dt
				last, then = c.Fetched, now
			}
			lines := []string{
				field("Step", c.Phase),
				field("File", fmt.Sprintf("%d of %d", c.Index, c.Count)),
				field("Name", fit(c.Path, frameWidth()-16)),
				field("", bar(c.FileDone, c.FileAll, 40)+" "+size(c.FileDone)+" / "+size(c.FileAll))}
			if c.Phase == "Downloading" {
				eta := "--"
				if speed > 1024 {
					eta = time.Duration(float64(c.All-c.Done) / speed * float64(time.Second)).Round(time.Second).String()
				}
				lines = append(lines, rule(), field("Total", bar(c.Done, c.All, 40)+" "+size(c.Done)+" / "+size(c.All)),
					field("Speed", size(int64(speed))+"/s · left "+eta))
			}
			show(append(lines, " "+yellow+fit(c.Status, frameWidth()-2)), "Esc pause and exit (downloads resume next run)")
		}
	}
}

func summaryOnline(p *online.Plan, fetched int64, took time.Duration) string {
	msg := fmt.Sprintf("Done. %d changes; the game is at release %s.", len(p.Changes), p.Release.Version)
	drainKeys()
	section = "Online update · Done"
	show([]string{" " + bold + green + "✓ Completed", "",
		field("Changes", fmt.Sprintf("%d", len(p.Changes))),
		field("Release", p.Release.Version),
		field("Received", size(fetched)),
		field("Time", took.Round(time.Second).String()), "",
		" Start the game with Wow.exe."}, "Press Enter to close")
	for {
		switch <-keys {
		case "enter", "esc", "q", "quit":
			return msg
		}
	}
}
