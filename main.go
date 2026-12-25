// everglow-sync updates a game folder from another PC on the LAN. One PC runs
// it in serve mode; the other pulls only what differs.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
	"github.com/ygasaino1/everglow-local-updates/internal/lan"
	"github.com/ygasaino1/everglow-local-updates/internal/selfupdate"
)

// version is set by the release build.
var version = "dev"

func main() {
	// Used by the updater to check that a downloaded build starts.
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if exe, err := os.Executable(); err == nil {
		selfupdate.Cleanup(exe)
	}
	restore, err := initConsole()
	if err != nil {
		fmt.Fprintln(os.Stderr, "needs an interactive terminal:", err)
		fmt.Fprintln(os.Stderr, "Press Enter to close.")
		fmt.Scanln()
		os.Exit(1)
	}
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l")
	go readKeys()
	if w := loadConfig(configPath()); len(w) > 0 {
		section = "Settings"
		notice(yellow+"Problems in "+configName, w...)
	}
	var msg string
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		dir := ""
		if len(os.Args) > 2 {
			dir = os.Args[2]
		}
		msg = serve(dir)
	} else {
		msg = start()
	}
	os.Stdout.WriteString("\x1b[?25h\x1b[?1049l")
	restore()
	fmt.Println(msg)
}

type settings struct {
	Host, Code, Target, Shared string
	// Results of the last app update check.
	Stable, Experimental, Checked string
}

func settingsPath() string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "everglow-sync.json")
}

func loadSettings() (s settings) {
	b, _ := os.ReadFile(settingsPath())
	_ = json.Unmarshal(b, &s)
	return
}

func saveSettings(s settings) {
	b, _ := json.Marshal(s)
	_ = os.WriteFile(settingsPath(), b, 0o600)
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

func start() string {
	for {
		switch mainMenu() {
		case "o":
			return updateOnline()
		case "l":
			return pull()
		case "s":
			return serve("")
		case "u":
			if msg, replaced := updateApp(); replaced {
				return msg
			}
		default:
			return "Cancelled."
		}
	}
}

func pull() string {
	cfg := loadSettings()
	step := 0
	var client *lan.Client
	var plan *core.Plan
	repair := false
	for {
		switch step {
		case 0: // the other PC
			section = "LAN update · 1/4 The other PC"
			c, ok := connect(&cfg)
			if !ok {
				return "Cancelled."
			}
			client, step = c, 1
		case 1: // target folder
			dir, result := browse("LAN update · 2/4 Game folder on this PC", defaultTarget(exeDir(), cfg.Target), true, checkTarget)
			if result == "quit" {
				return "Cancelled."
			}
			if result == "leave" {
				step = 0
				continue
			}
			cfg.Target, step = dir, 2
			saveSettings(cfg)
		case 2: // mode
			section = "LAN update · 3/4 Mode"
			rows := []row{item("s", "Sync", "trust this PC's manifest, hash only doubtful files"),
				item("r", "Repair", "hash every file against the source (slow)")}
			has := core.HasManifest(cfg.Target)
			if !has {
				rows = []row{item("f", "Full copy", "no manifest here: check every file")}
			}
			i, k := choose([]string{field("Game folder", fit(cfg.Target, frameWidth()-16))}, rows,
				"Enter select · Backspace back · q quit", 0, "back", "q")
			switch k {
			case "back":
				step = 1
			case "enter":
				repair, step = !has || i == 1, 3
			default:
				return "Cancelled."
			}
		case 3: // scan
			section = "LAN update · 4/4 Checking"
			var err error
			plan, err = scan(client, cfg.Target, repair)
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
			section = "LAN update · Report"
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
			section = "LAN update · Transfer"
			fetched, err := transfer(plan)
			if err == nil {
				return summary(plan, fetched, time.Since(started))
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
func summary(p *core.Plan, fetched int64, took time.Duration) string {
	var count [3]int
	for _, c := range p.Changes {
		count[c.Kind]++
	}
	download, _ := p.Totals()
	msg := fmt.Sprintf("Done. %d changes applied; this PC now matches the source.", len(p.Changes))
	drainKeys()
	section = "LAN update · Done"
	show([]string{" " + bold + green + "✓ Completed", "",
		field("Changes", fmt.Sprintf("%s+%d added  %s~%d replaced  %s-%d deleted", green, count[0], yellow, count[1], red, count[2])),
		field("Updated", size(download)),
		field("Over network", size(fetched)),
		field("Time", took.Round(time.Second).String()), "",
		" This PC now matches the source."}, "Press Enter to close")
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
	if strings.HasPrefix(title, red) {
		logError(section, strings.TrimPrefix(title, red)+": "+strings.Join(text, " "))
	}
	lines := []string{" " + bold + title, ""}
	for _, t := range text {
		for _, l := range wrap(t, frameWidth()-2) {
			lines = append(lines, " "+l)
		}
	}
	drainKeys()
	show(lines, "Enter continue · q quit")
	for {
		switch <-keys {
		case "enter":
			return true
		case "q", "quit":
			return false
		}
	}
}

// connect asks which PC to pull from until one answers.
func connect(cfg *settings) (*lan.Client, bool) {
	for {
		section = "LAN update · 1/4 The other PC"
		var rows []row
		if cfg.Host != "" {
			rows = append(rows, item("u", "Last used", cfg.Host))
		}
		n := len(rows)
		rows = append(rows, item("s", "Search", "find PCs on the LAN"), item("t", "Type", "a name or IP address"))
		i, k := choose([]string{` It must be running everglow-sync in "serve" mode.`},
			rows, "Enter select · q quit", 0, "q")
		if k != "enter" {
			return nil, false
		}
		host, code := cfg.Host, cfg.Code
		switch i - n {
		case 0:
			var ok bool
			if host, ok = search(); !ok {
				continue
			}
		case 1:
			v, ok := input("Name or IP address of the other PC", "")
			if !ok {
				continue
			}
			host = v
		}
		if host != cfg.Host || code == "" {
			v, ok := input("Pairing code shown on "+host, "")
			if !ok {
				continue
			}
			code = v
		}
		c := &lan.Client{Host: host, Code: code}
		show([]string{" Connecting to " + host + " …"}, "please wait")
		if _, err := core.Fetch(context.Background(), c); err != nil {
			cfg.Code = "" // ask again next time
			if !notice(red+"Could not use "+host, err.Error()) {
				return nil, false
			}
			continue
		}
		cfg.Host, cfg.Code = host, code
		saveSettings(*cfg)
		// Older servers have no status; there is nothing to compare then.
		if st, err := c.Status(context.Background()); err == nil && st.DeltaMin != core.DeltaMin {
			if !notice(yellow+"delta_min_mb differs",
				fmt.Sprintf("Other PC: %d MB. This PC: %d MB.", st.DeltaMin>>20, core.DeltaMin>>20),
				"This PC's value decides which files are fetched as a delta. The other PC's value decides which are indexed in advance; others are indexed when asked for, which means waiting.") {
				return nil, false
			}
		}
		return c, true
	}
}

func search() (string, bool) {
	show([]string{" Searching the LAN for PCs in serve mode …"}, "please wait")
	found := lan.Discover(2 * time.Second)
	if len(found) == 0 {
		notice("Nothing found", "Start everglow-sync in serve mode on the other PC and allow it through the firewall, or type its IP address.")
		return "", false
	}
	var rows []row
	for _, f := range found {
		rows = append(rows, row{text: padRight(f.Name, 24) + f.Addr})
	}
	i, k := choose([]string{" PCs sharing a game"}, rows, "Enter select · Backspace back", 0, "back")
	if k != "enter" {
		return "", false
	}
	return found[i].Addr, true
}

// serve shares a game folder until the user stops it.
func serve(dir string) string {
	cfg := loadSettings()
	valid := func(d string) error {
		_, err := core.LoadSource(d)
		return err
	}
	if dir == "" || valid(dir) != nil {
		if dir == "" {
			dir = exeDir()
			if valid(dir) != nil && cfg.Shared != "" {
				dir = cfg.Shared
			}
		}
		var result string
		if dir, result = browse("Serve · Game folder to share", dir, false, valid); result != "ok" {
			return "Cancelled."
		}
	}
	cfg.Shared = dir
	saveSettings(cfg)

	code, err := lan.LoadCode(dir)
	if err != nil {
		return "Cannot create a pairing code: " + err.Error()
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", lan.Port))
	if err != nil {
		notice(red+"Cannot start serving", err.Error())
		return "Stopped: " + err.Error()
	}
	defer keepAwake()()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var logs []string
	server := &lan.Server{Root: dir, Code: code, Fail: func(m string) { logError("Serve", m) }, Log: func(m string) {
		mu.Lock()
		defer mu.Unlock()
		logs = append(logs, time.Now().Format("15:04:05 ")+m)
		logs = logs[max(0, len(logs)-10):]
	}}
	web := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go web.Serve(listener)
	defer web.Close()
	go func() {
		if err := lan.Answer(ctx); ctx.Err() == nil {
			server.Log("LAN search unavailable: " + err.Error())
		}
	}()
	go server.Prepare(ctx)

	var ips []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsPrivate() && n.IP.To4() != nil {
			ips = append(ips, n.IP.String())
		}
	}
	clock := time.NewTicker(300 * time.Millisecond)
	defer clock.Stop()
	drainKeys()
	section = "Serve"
	for {
		select {
		case k := <-keys:
			if k == "q" || k == "esc" || k == "quit" {
				return "Stopped serving."
			}
		case <-clock.C:
			w := frameWidth()
			lines := []string{
				field("Status", green+"● serving, read-only"),
				field("Game folder", fit(dir, w-16)),
				field("Address", bold+strings.Join(ips, ", ")),
				field("Pairing code", bold+code),
				field("Delta from", fmt.Sprintf("%d MB", core.DeltaMin>>20)),
				rule()}
			if st := server.Status(); st.File != "" {
				lines = append(lines, field("Indexing", fit(st.File, w-16)),
					field("", bar(st.Done, st.Size, 40)+fmt.Sprintf(" %d%%", st.Done*100/max(st.Size, 1))))
				if st.Left > 0 {
					left := fmt.Sprintf("%d of %d large files (%s)", st.Left, st.Total, size(st.LeftBytes))
					if st.ETA > 0 {
						left += ", about " + (time.Duration(st.ETA) * time.Second).String()
					}
					lines = append(lines, field("Left", left))
				}
			} else {
				lines = append(lines, field("Indexing", "nothing left"))
			}
			lines = append(lines, rule(), dim+" Keep this open while the other PC updates. Do not run the launcher.")
			mu.Lock()
			for _, l := range logs {
				lines = append(lines, " "+fit(l, w-1))
			}
			mu.Unlock()
			show(lines, "q stop serving")
		}
	}
}

// defaultTarget prefers the folder the updater sits in.
func defaultTarget(exeDir, last string) string {
	if exeDir != "" && (last == "" || checkTarget(exeDir) == nil) {
		return exeDir
	}
	return last
}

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

func checkTarget(dir string) error {
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, marker := range []string{core.StateDir, "Wow.exe", core.StageDir} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return nil
		}
	}
	for _, e := range list {
		ours := dir == exeDir() && (e.Name() == configName || e.Name() == logName)
		if !ours && !isSelf(filepath.Join(dir, e.Name())) {
			return errors.New("not a game folder and not empty")
		}
	}
	return nil
}

// browse lets the user walk folders and continue only from a valid one.
// With override, a readable folder that fails check can still be chosen. The result is "ok", "leave" or "quit".
func browse(title, dir string, override bool, check func(string) error) (string, string) {
	section = title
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
			show([]string{" Reading " + dir + " …"}, "please wait")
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
			case override && readable:
				valid = true
				status = yellow + "● " + err.Error() + ": press c to use it anyway"
			default:
				status = yellow + "● Not usable: " + err.Error()
			}
		}
		var rows []row
		for _, n := range names {
			rows = append(rows, row{text: n})
		}
		i, k := choose([]string{field("Folder", fit(dir, frameWidth()-16)), " " + status}, rows,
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

func scan(client *lan.Client, target string, repair bool) (*core.Plan, error) {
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
		src, err := core.Fetch(ctx, client)
		if err != nil {
			done <- err
			return
		}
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
			mu.Lock()
			now := t
			mu.Unlock()
			spin++
			show(checking(now.n, now.total, now.path, spin, time.Since(start)), "Esc cancel")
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
				rows = append(rows, row{text: fmt.Sprintf("%s %10s  %s", sign, size(c.Entry.Size), fit(c.Path, frameWidth()-17)), color: color})
			}
		}
	}
	download, peak := p.Totals()
	header := []string{
		field("Changes", fmt.Sprintf("%s+%d add  %s~%d replace  %s-%d delete%s  %d unchanged", green, count[0], yellow, count[1], red, count[2], reset,
			len(p.Source.Files)-count[0]-count[1])),
		field("To update", bold+size(download)+reset+" (large files fetch only what differs)"),
		field("Space needed", size(peak))}
	free, known := freeSpace(p.Target)
	// Partial downloads already on disk are counted in free space, so this errs on the safe side.
	short := known && free < peak+256<<20
	if short {
		header = append(header, field("Problem", red+"not enough free space, "+size(free)+" available"))
	}
	if len(rows) == 0 {
		rows = []row{{text: "Already up to date. Accept to record the source's version.", color: green}}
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

func transfer(p *core.Plan) (int64, error) {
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
				err = errors.New("paused by you")
			}
			mu.Lock()
			defer mu.Unlock()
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
				speed = 0.7*speed + 0.3*float64(max(c.Done-last, 0))/dt
				last, then = c.Done, now
			}
			eta := "--"
			if speed > 1024 {
				eta = time.Duration(float64(c.All-c.Done) / speed * float64(time.Second)).Round(time.Second).String()
			}
			show([]string{
				field("File", fmt.Sprintf("%d of %d", c.Index, c.Count)),
				field("Name", fit(c.Path, frameWidth()-16)),
				field("", bar(c.FileDone, c.FileAll, 40)+" "+size(c.FileDone)+" / "+size(c.FileAll)),
				rule(),
				field("Total", bar(c.Done, c.All, 40)+" "+size(c.Done)+" / "+size(c.All)),
				field("Speed", size(int64(speed))+"/s · left "+eta),
				field("From network", size(c.Fetched)),
				" " + yellow + fit(c.Status, frameWidth()-2)},
				"Esc pause and exit (safe; resumes next run)")
		}
	}
}

// checking is the body of both scan screens.
func checking(done, total int, path string, spin int, took time.Duration) []string {
	return []string{
		field("Checking", string(`|/-\`[spin%4])),
		field("", bar(int64(done), int64(max(total, 1)), 40)+fmt.Sprintf(" %d/%d", done, total)),
		field("File", dim+fit(path, frameWidth()-16)),
		field("Elapsed", took.Round(time.Second).String()),
	}
}
