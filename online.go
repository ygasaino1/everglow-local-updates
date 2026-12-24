package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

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
			dir, result := browse("Online 1/3 · Game folder on THIS PC", defaultTarget(exeDir(), cfg.Target), true, checkTarget)
			if result != "ok" {
				return "Cancelled."
			}
			cfg.Target, step = dir, 1
			saveSettings(cfg)
		case 1:
			rows := []row{{"Check   trust hashes.json for files with unchanged size and time", green},
				{"Repair  hash every game file (slow)", yellow}}
			i, k := choose([]string{bold + "Online 2/3 · Mode"}, rows, "Enter select · Backspace back · q quit", 0, "back", "q")
			switch k {
			case "back":
				step = 0
			case "enter":
				repair, step = i == 1, 2
			default:
				return "Cancelled."
			}
		case 2:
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
			fetched, err := applyOnline(plan)
			if err == nil {
				return summaryOnline(plan, fetched, time.Since(started))
			}
			var resume *online.ResumeError
			if errors.As(err, &resume) {
				drainKeys()
				_, k := choose([]string{bold + red + "Cannot resume " + resume.Path, "",
					fmt.Sprintf("Starting again downloads all %s.", size(resume.Blob.Size))},
					[]row{{"Keep the partial file and stop", green}, {"Press y to discard it and download again", yellow}},
					"Enter stop · y start again", 0, "y")
				if k != "y" {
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
			w, _ := termSize()
			mu.Lock()
			d, t, p := done, total, path
			mu.Unlock()
			spin++
			draw(bold+"Online 3/3 · Checking "+string(`|/-\`[spin%4]), "",
				bar(int64(d), int64(max(t, 1)), 40)+fmt.Sprintf(" %d/%d", d, t), dim+fit(p, w-1), "",
				"Elapsed "+time.Since(start).Round(time.Second).String(), dim+"Esc cancel")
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
			text := fmt.Sprintf("%s %10s  %s", sign, size(c.OldSize), c.Path)
			if kind != core.Delete {
				how := "full"
				if c.Delta != nil {
					how = "diff"
				}
				text = fmt.Sprintf("%s %10s  %s %10s  %s", sign, size(c.File.Size), how, size(c.Blob().Size), c.Path)
			}
			rows = append(rows, row{text, color})
		}
	}
	fullSize, download, space := p.Totals()
	w, _ := termSize()
	header := []string{bold + "Release " + p.Release.Version,
		dim + fit(strings.ReplaceAll(p.Release.Notes, "\n", " "), w-1),
		fmt.Sprintf("%s+%d add  %s~%d replace  %s-%d delete%s  %d unchanged", green, count[0], yellow, count[1], red, count[2], reset,
			len(p.Release.Files)-count[0]-count[1]),
		bold + fmt.Sprintf("To download: %s", size(download)) + reset +
			fmt.Sprintf("  (files changing: %s) · space needed %s", size(fullSize), size(space)),
		dim + fmt.Sprintf("Release list received now: %s", size(received))}
	if p.Stale > 0 {
		header = append(header, yellow+size(p.Stale)+" of earlier downloads no longer match and will be removed")
	}
	free, known := freeSpace(p.Game)
	short := known && free < space+256<<20
	if short {
		header = append(header, red+"Not enough free space: "+size(free)+" available")
	}
	if len(rows) == 0 {
		rows = []row{{"Already up to date. Accept to record the release.", green}}
	}
	drainKeys()
	at := 0
	for {
		i, k := choose(header, rows, "↑↓ scroll · y accept · Backspace back · q quit", at, "y", "back", "q")
		at = max(i, 0)
		switch {
		case k == "y" && !short:
			return "go"
		case k == "back":
			return "back"
		case k == "q" || k == "quit":
			return "quit"
		}
	}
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
			w, _ := termSize()
			lines := []string{bold + c.Phase, "", fmt.Sprintf("File %d/%d", c.Index, c.Count), fit(c.Path, w-1),
				bar(c.FileDone, c.FileAll, 40) + " " + size(c.FileDone) + " / " + size(c.FileAll)}
			if c.Phase == "Downloading" {
				eta := "--"
				if speed > 1024 {
					eta = time.Duration(float64(c.All-c.Done) / speed * float64(time.Second)).Round(time.Second).String()
				}
				lines = append(lines, "", "Total", bar(c.Done, c.All, 40)+" "+size(c.Done)+" / "+size(c.All),
					size(int64(speed))+"/s · left "+eta)
			}
			draw(append(lines, "", yellow+fit(c.Status, w-1), dim+"Esc pause and exit (downloads resume next run)")...)
		}
	}
}

func summaryOnline(p *online.Plan, fetched int64, took time.Duration) string {
	msg := fmt.Sprintf("Done. %d changes; the game is at release %s.", len(p.Changes), p.Release.Version)
	drainKeys()
	draw(bold+green+"✓ Completed", "", msg, "",
		fmt.Sprintf("%s received, in %s", size(fetched), took.Round(time.Second)),
		"Start the game with Wow.exe.", "", dim+"Press Enter to close")
	for {
		switch <-keys {
		case "enter", "esc", "q", "quit":
			return msg
		}
	}
}
