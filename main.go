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
	if w := loadConfig(configPath()); len(w) > 0 {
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

type settings struct{ Host, Code, Target, Shared string }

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
	rows := []row{{"Update this PC from another PC (LAN, offline)", green},
		{"Share this PC's game folder (serve)", ""},
		{"Update this PC from the Everglow server (online, experimental)", yellow}}
	i, k := choose([]string{bold + "everglow-sync " + version}, rows, "Enter select · q quit", 0, "q")
	switch {
	case k != "enter":
		return "Cancelled."
	case i == 1:
		return serve("")
	case i == 2:
		return updateOnline()
	}
	return pull()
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
			c, ok := connect(&cfg)
			if !ok {
				return "Cancelled."
			}
			client, step = c, 1
		case 1: // target folder
			dir, result := browse("Step 2/4 · Game folder on THIS PC", defaultTarget(exeDir(), cfg.Target), true, checkTarget)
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
	draw(bold+green+"✓ Completed", "", msg, "",
		fmt.Sprintf("%s+%d added  %s~%d replaced  %s-%d deleted", green, count[0], yellow, count[1], red, count[2]),
		fmt.Sprintf("%s updated, %s over the network, in %s", size(download), size(fetched), took.Round(time.Second)),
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

// connect asks which PC to pull from until one answers.
func connect(cfg *settings) (*lan.Client, bool) {
	for {
		var rows []row
		if cfg.Host != "" {
			rows = append(rows, row{"Last used: " + cfg.Host, green})
		}
		n := len(rows)
		rows = append(rows, row{"Search the LAN", ""}, row{"Type the other PC's name or IP address", ""})
		i, k := choose([]string{bold + "Step 1/4 · The other PC", dim + `It must be running everglow-sync in "serve" mode.`},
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
		draw(bold + "Connecting to " + host + " …")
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
	draw(bold+"Searching the LAN…", "", "Waiting for PCs running serve mode.")
	found := lan.Discover(2 * time.Second)
	if len(found) == 0 {
		notice("Nothing found", "Start everglow-sync in serve mode on the other PC and allow it through the firewall, or type its IP address.")
		return "", false
	}
	var rows []row
	for _, f := range found {
		rows = append(rows, row{f.Name + "  " + f.Addr, ""})
	}
	i, k := choose([]string{bold + "PCs sharing a game"}, rows, "Enter select · Backspace back", 0, "back")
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
		if dir, result = browse("Game folder to share", dir, false, valid); result != "ok" {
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
	server := &lan.Server{Root: dir, Code: code, Log: func(m string) {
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
	for {
		select {
		case k := <-keys:
			if k == "q" || k == "esc" || k == "quit" {
				return "Stopped serving."
			}
		case <-clock.C:
			w, _ := termSize()
			lines := []string{bold + green + "Serving (read-only)", fit(dir, w-1), "",
				"Address:      " + bold + strings.Join(ips, ", "),
				"Pairing code: " + bold + code, "",
				dim + "Keep this open while the other PC updates. Do not run the launcher meanwhile.", "",
				fmt.Sprintf("Delta threshold: %d MB", core.DeltaMin>>20)}
			if st := server.Status(); st.File != "" {
				lines = append(lines, "Indexing "+fit(st.File, w-10),
					bar(st.Done, st.Size, 40)+fmt.Sprintf(" %d%%", st.Done*100/max(st.Size, 1)))
				if st.Left > 0 {
					left := fmt.Sprintf("%d of %d large files left (%s)", st.Left, st.Total, size(st.LeftBytes))
					if st.ETA > 0 {
						left += ", about " + (time.Duration(st.ETA) * time.Second).String()
					}
					lines = append(lines, left)
				}
			} else {
				lines = append(lines, green+"Idle: nothing left to index")
			}
			lines = append(lines, "")
			mu.Lock()
			for _, l := range logs {
				lines = append(lines, fit(l, w-1))
			}
			mu.Unlock()
			draw(append(lines, "", dim+"q stop")...)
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
		if p := filepath.Join(dir, e.Name()); !isSelf(p) && !(e.Name() == configName && dir == exeDir()) {
			return errors.New("not a game folder and not empty")
		}
	}
	return nil
}

// browse lets the user walk folders and continue only from a valid one.
// With override, a readable folder that fails check can still be chosen. The result is "ok", "leave" or "quit".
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
			case override && readable:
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
		fmt.Sprintf("%s to update · extra disk space needed %s", size(download), size(peak)),
		dim + "Large changed files fetch only the parts that differ."}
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
			w, _ := termSize()
			draw(bold+"Transferring", "",
				fmt.Sprintf("File %d/%d", c.Index, c.Count), fit(c.Path, w-1),
				bar(c.FileDone, c.FileAll, 40)+" "+size(c.FileDone)+" / "+size(c.FileAll), "",
				"Total", bar(c.Done, c.All, 40)+" "+size(c.Done)+" / "+size(c.All),
				size(int64(speed))+"/s · left "+eta, "From the network: "+size(c.Fetched), yellow+fit(c.Status, w-1),
				dim+"Esc pause and exit (safe; resumes next run)")
		}
	}
}
