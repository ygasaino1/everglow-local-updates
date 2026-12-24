package main

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	dim    = "\x1b[2m"
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	invert = "\x1b[7m"
)

var keys = make(chan string, 64)

func readKeys() {
	names := map[string]string{"\x1b[A": "up", "\x1b[B": "down", "\x1b[C": "right", "\x1b[D": "left",
		"\x1b[5~": "pgup", "\x1b[6~": "pgdn", "\r": "enter", "\n": "enter", "\x7f": "back", "\b": "back",
		"\x03": "quit", "\x1b": "esc", "\t": "tab"}
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			keys <- "quit"
			return
		}
		s := string(buf[:n])
		for s != "" {
			size := 0
			for seq := range names {
				if len(seq) > size && strings.HasPrefix(s, seq) {
					size = len(seq)
				}
			}
			if size > 0 {
				keys <- names[s[:size]]
			} else {
				_, size = utf8.DecodeRuneInString(s)
				keys <- s[:size]
			}
			s = s[size:]
		}
	}
}

// fit truncates plain text to width, keeping the end of long paths.
func fit(s string, width int) string {
	r := []rune(s)
	if len(r) <= width || width < 2 {
		return s
	}
	return "…" + string(r[len(r)-width+1:])
}

// draw repaints the whole screen in place, without flicker.
func draw(lines ...string) {
	var b strings.Builder
	b.WriteString("\x1b[H")
	for _, l := range lines {
		b.WriteString(l + reset + "\x1b[K\r\n")
	}
	b.WriteString("\x1b[J")
	os.Stdout.WriteString(b.String())
}

type row struct{ text, color, key string }

// item is a menu choice with a shortcut key.
func item(key, name, about string) row {
	return row{text: "[" + strings.ToUpper(key) + "]  " + padRight(name, 17) + about, key: key}
}

func padRight(s string, n int) string { return s + strings.Repeat(" ", max(n-len([]rune(s)), 1)) }

// section names the current screen in the title bar.
var section string

func frameWidth() int {
	w, _ := termSize()
	return max(min(w-1, 90), 40)
}

func rule() string { return dim + strings.Repeat("─", frameWidth()) }

// show draws the layout every screen shares: title, body and key hints.
func show(body []string, footer string) {
	width := frameWidth()
	title := "EVERGLOW SYNC"
	if section != "" {
		title += " · " + section
	}
	gap := strings.Repeat(" ", max(width-len([]rune(title))-len(version), 1))
	lines := append([]string{bold + title + reset + dim + gap + version, rule()}, body...)
	draw(append(lines, rule(), dim+fit(footer, width))...)
}

// field is a labelled status line.
func field(label, value string) string { return fmt.Sprintf(" %-15s%s", label, value) }

// choose shows status lines above a scrollable list. It returns the selected
// row's index (-1 if there is none) and the key pressed: "enter" (also for a
// row's shortcut key), "quit" or one of extra. "/" starts a fuzzy filter,
// during which typed characters go to the query.
func choose(info []string, rows []row, footer string, start int, extra ...string) (int, string) {
	sel, top := start, 0
	filtering, query := false, ""
	for {
		_, h := termSize()
		height := max(h-len(info)-7, 3)
		shown := filter(rows, query)
		sel = max(0, min(sel, len(shown)-1))
		if sel < top {
			top = sel
		}
		if sel >= top+height {
			top = sel - height + 1
		}
		top = max(0, min(top, len(shown)-1))
		lines := append([]string{}, info...)
		if len(info) > 0 {
			lines = append(lines, rule())
		}
		if filtering {
			lines = append(lines, fmt.Sprintf("%s /%s_%s  %d/%d", bold, query, reset, len(shown), len(rows)))
		}
		for i := top; i < min(top+height, len(shown)); i++ {
			mark, style := "  ", rows[shown[i]].color
			if i == sel {
				mark, style = "> ", style+invert
			}
			lines = append(lines, mark+style+fit(rows[shown[i]].text, frameWidth()-2))
		}
		help := footer
		if len(rows) > 5 {
			help += " · / filter"
		}
		if filtering {
			help = "type to filter · ↑↓ move · Enter select · Esc clear"
		}
		show(lines, help)

		current := -1
		if sel < len(shown) {
			current = shown[sel]
		}
		switch k := <-keys; {
		case k == "up":
			sel--
		case k == "down":
			sel++
		case k == "pgup":
			sel -= height
		case k == "pgdn":
			sel += height
		case k == "quit":
			return current, k
		case k == "enter":
			if current >= 0 || !filtering {
				return current, k
			}
		case filtering:
			switch {
			case k == "esc" || k == "back" && query == "":
				filtering, query, sel = false, "", max(current, 0)
			case k == "back":
				r := []rune(query)
				query, sel = string(r[:len(r)-1]), 0
			case utf8.RuneCountInString(k) == 1 && k >= " ":
				query, sel = query+k, 0
			}
		case k == "/":
			filtering, sel = true, 0
		default:
			for i, r := range rows {
				if r.key != "" && strings.ToLower(k) == r.key {
					return i, "enter"
				}
			}
			for _, e := range extra {
				if k == e {
					return current, k
				}
			}
		}
	}
}

// input reads one line of text; ok is false if the user cancels.
func input(prompt, value string) (string, bool) {
	for {
		show([]string{" " + prompt, "", " > " + value + "_"}, "Enter confirm · Esc cancel")
		switch k := <-keys; k {
		case "enter":
			return strings.Trim(strings.TrimSpace(value), `"`), value != ""
		case "esc", "quit":
			return "", false
		case "back":
			if r := []rune(value); len(r) > 0 {
				value = string(r[:len(r)-1])
			}
		default:
			if utf8.RuneCountInString(k) == 1 {
				value += k
			}
		}
	}
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f KB", float64(n)/1024)
}

func bar(done, total int64, width int) string {
	n := width
	if total > 0 {
		n = int(float64(done) / float64(total) * float64(width))
	}
	n = max(0, min(n, width))
	return "[" + green + strings.Repeat("█", n) + reset + strings.Repeat("·", width-n) + "]"
}
