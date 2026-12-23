// everglow-sync updates a game folder from another PC on the LAN.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

// version is set by the release build.
var version = "dev"

func main() {
	restore, err := initConsole()
	if err != nil {
		fmt.Fprintln(os.Stderr, "needs an interactive terminal:", err)
		fmt.Fprintln(os.Stderr, "Press Enter to close.")
		fmt.Scanln()
		os.Exit(1)
	}
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l")
	go readKeys()
	msg := run()
	os.Stdout.WriteString("\x1b[?25h\x1b[?1049l")
	restore()
	fmt.Println(msg)
}

type settings struct{ Source, Target string }

func settingsPath() string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "everglow-sync.txt")
}

func loadSettings() (s settings) {
	b, _ := os.ReadFile(settingsPath())
	s.Source, s.Target, _ = strings.Cut(strings.TrimSpace(string(b)), "\n")
	return
}

func run() string {
	cfg := loadSettings()
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	step := 0
	var src *core.Source
	var plan *core.Plan
	repair := false
	for {
		switch step {
		case 0: // source folder
			dir, ok := pickSource(cfg.Source)
			if !ok {
				return "Cancelled."
			}
			cfg.Source, step = dir, 1
		case 1: // target folder
			dir, result := browse("Step 2/4 · Game folder on THIS PC", defaultTarget(cfg.Source, exeDir, cfg.Target), true, func(d string) error { return checkTarget(cfg.Source, d) })
			if result == "quit" {
				return "Cancelled."
			}
			if result == "leave" {
				step = 0
				continue
			}
			cfg.Target, step = dir, 2
			_ = os.WriteFile(settingsPath(), []byte(cfg.Source+"\n"+cfg.Target), 0o600)
		case 2: // mode
			rows := []row{{"Sync    trust this PC's manifest, check sizes, hash only what is doubtful", green},
				{"Repair  hash every file on this PC against the source (slow)", yellow}}
			has := core.HasManifest(cfg.Target)
			if !has {
				rows = []row{{"Full copy  no usable manifest here: check every file and copy what differs", yellow}}
			}
			i, k := choose([]string{bold + "Step 3/4 · Mode"}, rows, "Enter select · Backspace back · q quit", 0, "back", "q")
			switch k {
			case "back":
				step = 1
			case "enter":
				repair, step = !has || i == 1, 3
			default:
				return "Cancelled."
			}
		case 3: // scan
			var err error
			if src, err = core.LoadSource(cfg.Source); err == nil {
				plan, err = scan(src, cfg.Target, repair)
			}
			if errors.Is(err, context.Canceled) {
				step = 2
				continue
			}
			if err != nil {
				if !notice(red+"Scan failed", err.Error()) {
					return "Stopped: " + err.Error()
				}
				step = 0
				continue
			}
			step = 4
		case 4: // report and transfer
			switch report(plan) {
			case "back":
				step = 2
				continue
			case "quit":
				return "Nothing was changed."
			}
			if gameRunning() {
				notice(red+"The game or launcher is running", "Close it, then accept again.")
				continue
			}
			started := time.Now()
			err := transfer(plan)
			if err == nil {
				return summary(plan, time.Since(started))
			}
			if !notice(red+"Stopped before finishing", err.Error(), "Finished files are kept. Press Enter to scan again, q to quit.") {
				return "Stopped: " + err.Error() + "\nRun again to continue; partial downloads are resumed."
			}
			step = 3
		}
	}
}

// summary stays on screen until dismissed, so that a double-clicked window
// does not vanish on completion.
func summary(p *core.Plan, took time.Duration) string {
	var count [3]int
	for _, c := range p.Changes {
		count[c.Kind]++
	}
	download, _ := p.Totals()
	msg := fmt.Sprintf("Done. %d changes applied; this PC now matches the source.", len(p.Changes))
	drainKeys()
	draw(bold+green+"✓ Completed", "", msg, "",
		fmt.Sprintf("%s+%d added  %s~%d replaced  %s-%d deleted", green, count[0], yellow, count[1], red, count[2]),
		fmt.Sprintf("%s in %s", size(download), took.Round(time.Second)),
		"", dim+"Press Enter to close")
	for {
		switch <-keys {
		case "enter", "esc", "q", "quit":
			return msg
		}
	}
}

// drainKeys discards keys pressed before a screen was shown.
func drainKeys() {
	for {
		select {
		case <-keys:
		default:
			return
		}
	}
}

// notice shows a message; it returns false if the user wants to quit.
func notice(title string, text ...string) bool {
	w, _ := termSize()
	lines := []string{bold + title, ""}
	for _, t := range text {
		for r := []rune(t); len(r) > 0; {
			n := min(len(r), max(w-1, 20))
			lines = append(lines, string(r[:n]))
			r = r[n:]
		}
	}
	drainKeys()
	draw(append(lines, "", dim+"Enter continue · q quit")...)
	for {
		switch <-keys {
		case "enter":
			return true
		case "q", "quit":
			return false
		}
	}
}

func pickSource(last string) (string, bool) {
	for {
		var rows []row
		if last != "" {
			rows = append(rows, row{"Last used: " + last, green})
		}
		n := len(rows)
		rows = append(rows, row{"Search the LAN for shared folders", ""}, row{`Type a path (like \\PC1\Everglow)`, ""})
		i, k := choose([]string{bold + "everglow-sync " + version + " · Step 1/4 · Source folder on the other PC"}, rows, "Enter select · q quit", 0, "q")
		if k != "enter" {
			return "", false
		}
		start := last
		switch i - n {
		case 0:
			var ok bool
			if start, ok = findShare(); !ok {
				continue
			}
		case 1:
			v, ok := input("Path of the shared game folder", `\\`)
			if !ok {
				continue
			}
			start = v
		}
		dir, result := browse("Step 1/4 · Source folder", start, false, func(d string) error {
			_, err := core.LoadSource(d)
			return err
		})
		if result == "ok" {
			return dir, true
		}
		if result == "quit" {
			return "", false
		}
	}
}

// scanHosts returns LAN addresses that accept SMB connections (port 445).
func scanHosts() []string {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var found []string
	addrs, _ := net.InterfaceAddrs()
	seen := map[string]bool{}
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || !ipn.IP.IsPrivate() || ipn.IP.To4() == nil {
			continue
		}
		base := ipn.IP.To4()
		for i := 1; i < 255; i++ { // the local /24 only
			ip := net.IPv4(base[0], base[1], base[2], byte(i)).String()
			if ip == base.String() || seen[ip] {
				continue
			}
			seen[ip] = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, "445"), 1500*time.Millisecond)
				if err != nil {
					return
				}
				c.Close()
				name := ip
				if n, err := net.LookupAddr(ip); err == nil && len(n) > 0 {
					name = strings.TrimSuffix(n[0], ".")
				}
				mu.Lock()
				found = append(found, name)
				mu.Unlock()
			}()
		}
	}
	wg.Wait()
	sort.Strings(found)
	return found
}

func findShare() (string, bool) {
	draw(bold+"Searching the LAN…", "", "Looking for PCs with file sharing.")
	hosts := scanHosts()
	if len(hosts) == 0 {
		notice("No PCs found", "Check that both PCs are on the same network and sharing is on, or type the path.")
		return "", false
	}
	var rows []row
	for _, h := range hosts {
		rows = append(rows, row{h, ""})
	}
	i, k := choose([]string{bold + "PCs on the LAN"}, rows, "Enter open · Backspace back", 0, "back")
	if k != "enter" {
		return "", false
	}
	draw(bold + "Listing shares…")
	list, err := shares(hosts[i])
	if err != nil || len(list) == 0 {
		return input("Could not list shares (open the PC in Explorer once to sign in). Path:", `\\`+hosts[i]+`\`)
	}
	rows = nil
	for _, s := range list {
		rows = append(rows, row{s, ""})
	}
	j, k := choose([]string{bold + "Shares on " + hosts[i]}, rows, "Enter open · Backspace back", 0, "back")
	if k != "enter" {
		return "", false
	}
	return `\\` + hosts[i] + `\` + list[j], true
}

// defaultTarget prefers the folder the updater sits in.
func defaultTarget(source, exeDir, last string) string {
	if exeDir != "" && (last == "" || checkTarget(source, exeDir) == nil) {
		return exeDir
	}
	return last
}

var errSameFolder = errors.New("this is the source folder")

// isSelf reports whether path is the running updater.
func isSelf(path string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	a, e1 := os.Stat(exe)
	b, e2 := os.Stat(path)
	return e1 == nil && e2 == nil && os.SameFile(a, b)
}

func checkTarget(source, dir string) error {
	a, e1 := os.Stat(source)
	b, e2 := os.Stat(dir)
	if e2 != nil {
		return e2
	}
	if e1 == nil && os.SameFile(a, b) || strings.EqualFold(filepath.Clean(source), filepath.Clean(dir)) {
		return errSameFolder
	}
	for _, marker := range []string{core.StateDir, "Wow.exe", core.StageDir} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return nil
		}
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range list {
		if !isSelf(filepath.Join(dir, e.Name())) {
			return errors.New("not a game folder and not empty")
		}
	}
	return nil
}

// browse lets the user walk folders and continue only from a valid one.
// With override, a readable folder that fails check can still be chosen,
// except the source itself. The result is "ok", "leave" or "quit".
func browse(title, dir string, override bool, check func(string) error) (string, string) {
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	sel := 0
	for {
		var names []string
		status := yellow + "Pick a drive, or press p to type a path"
		valid := false // whether c continues
		if dir == "" {
			names = drives()
		} else {
			draw(bold+title, "Reading "+dir+" …")
			list, err := os.ReadDir(dir)
			for _, e := range list {
				if e.IsDir() {
					names = append(names, e.Name())
				}
			}
			readable := err == nil
			if readable {
				err = check(dir)
			}
			switch {
			case err == nil:
				valid = true
				status = green + "● Ready: press c to continue with this folder"
			case override && readable && !errors.Is(err, errSameFolder):
				valid = true
				status = yellow + "● " + err.Error() + ": press c to use it anyway"
			default:
				status = yellow + "● Not usable: " + err.Error()
			}
		}
		var rows []row
		for _, n := range names {
			rows = append(rows, row{n, ""})
		}
		i, k := choose([]string{bold + title, "Folder: " + dir, status}, rows,
			"Enter open · Backspace up · c continue · p type path · r recheck · q quit", sel, "back", "c", "p", "r", "q")
		sel = 0
		switch k {
		case "enter":
			if i >= 0 && i < len(names) {
				dir = filepath.Join(dir, names[i])
			}
		case "back":
			if dir == "" {
				return "", "leave"
			}
			if parent := filepath.Dir(dir); parent != dir && parent != "." && parent != `\` {
				dir = parent
			} else {
				dir = ""
			}
		case "c":
			if valid {
				return dir, "ok"
			}
		case "p":
			if v, ok := input("Folder path", dir); ok {
				dir = filepath.Clean(v)
			}
		case "r":
			sel = max(i, 0)
		default:
			return "", "quit"
		}
	}
}

func scan(src *core.Source, target string, repair bool) (*core.Plan, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer keepAwake()()
	type tick struct {
		n, total int
		path     string
	}
	var mu sync.Mutex
	var t tick
	done := make(chan error, 1)
	var plan *core.Plan
	go func() {
		p, err := core.Scan(ctx, src, target, repair, func(n, total int, path string) {
			mu.Lock()
			t = tick{n, total, path}
			mu.Unlock()
		})
		plan = p
		done <- err
	}()
	clock := time.NewTicker(100 * time.Millisecond)
	defer clock.Stop()
	start, spin := time.Now(), 0
	for {
		select {
		case err := <-done:
			return plan, err
		case k := <-keys:
			if k == "esc" || k == "quit" {
				cancel()
			}
		case <-clock.C:
			w, _ := termSize()
			mu.Lock()
			now := t
			mu.Unlock()
			spin++
			draw(bold+"Step 4/4 · Checking files "+string(`|/-\`[spin%4]), "",
				bar(int64(now.n), int64(now.total), 40)+fmt.Sprintf(" %d/%d", now.n, now.total),
				dim+fit(now.path, w-1), "", "Elapsed "+time.Since(start).Round(time.Second).String(), dim+"Esc cancel")
		}
	}
}

// report returns "go", "back" or "quit".
func report(p *core.Plan) string {
	var count [3]int
	var rows []row
	for _, c := range p.Changes {
		count[c.Kind]++
	}
	for _, kind := range []core.Kind{core.Add, core.Replace, core.Delete} {
		for _, c := range p.Changes {
			if c.Kind == kind {
				color, sign := [3]string{green, yellow, red}[kind], [3]string{"+", "~", "-"}[kind]
				rows = append(rows, row{fmt.Sprintf("%s %10s  %s", sign, size(c.Entry.Size), c.Path), color})
			}
		}
	}
	download, peak := p.Totals()
	header := []string{bold + "Report",
		fmt.Sprintf("%s+%d add  %s~%d replace  %s-%d delete%s  %d unchanged", green, count[0], yellow, count[1], red, count[2], reset,
			len(p.Source.Files)-count[0]-count[1]),
		fmt.Sprintf("Download %s · extra disk space needed %s", size(download), size(peak))}
	free, known := freeSpace(p.Target)
	// Partial downloads already on disk are counted in free space, so this errs on the safe side.
	short := known && free < peak+256<<20
	if short {
		header = append(header, red+"Not enough free space: "+size(free)+" available")
	}
	if len(rows) == 0 {
		rows = []row{{"Already up to date. Accept to record the source's version.", green}}
	}
	at := 0
	for {
		i, k := choose(header, rows, "↑↓ PgUp PgDn scroll · y accept · Backspace back · q quit", at, "y", "back", "q")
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

func transfer(p *core.Plan) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer keepAwake()()
	var mu sync.Mutex
	var cur core.Progress
	done := make(chan error, 1)
	go func() {
		done <- core.Apply(ctx, p, func(pr core.Progress) {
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
				return errors.New("paused by you")
			}
			return err
		case k := <-keys:
			if k == "esc" || k == "quit" {
				cancel()
			}
		case now := <-clock.C:
			mu.Lock()
			c := cur
			mu.Unlock()
			if dt := now.Sub(then).Seconds(); dt >= 1 {
				speed = 0.7*speed + 0.3*float64(max(c.Done-last, 0))/dt
				last, then = c.Done, now
			}
			eta := "--"
			if speed > 1024 {
				eta = time.Duration(float64(c.All-c.Done) / speed * float64(time.Second)).Round(time.Second).String()
			}
			w, _ := termSize()
			draw(bold+"Transferring", "",
				fmt.Sprintf("File %d/%d", c.Index, c.Count), fit(c.Path, w-1),
				bar(c.FileDone, c.FileAll, 40)+" "+size(c.FileDone)+" / "+size(c.FileAll), "",
				"Total", bar(c.Done, c.All, 40)+" "+size(c.Done)+" / "+size(c.All),
				size(int64(speed))+"/s · left "+eta, "", yellow+fit(c.Status, w-1),
				dim+"Esc pause and exit (safe; resumes next run)")
		}
	}
}
