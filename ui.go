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

type row struct{ text, color string }

// choose shows a scrollable list. It returns the selected index and the key
// that was pressed, which is "enter" or one of extra.
func choose(header []string, rows []row, footer string, start int, extra ...string) (int, string) {
	sel, top := start, 0
	for {
		w, h := termSize()
		height := max(h-len(header)-4, 3)
		sel = max(0, min(sel, len(rows)-1))
		if sel < top {
			top = sel
		}
		if sel >= top+height {
			top = sel - height + 1
		}
		lines := append(append([]string{}, header...), "")
		for i := top; i < min(top+height, len(rows)); i++ {
			mark := "  "
			style := rows[i].color
			if i == sel {
				mark, style = "> ", style+invert
			}
			lines = append(lines, mark+style+fit(rows[i].text, w-3))
		}
		draw(append(lines, "", dim+fit(footer, w-1))...)
		switch k := <-keys; k {
		case "up":
			sel--
		case "down":
			sel++
		case "pgup":
			sel -= height
		case "pgdn":
			sel += height
		case "enter":
			return sel, k
		case "quit":
			return sel, k
		default:
			for _, e := range extra {
				if k == e {
					return sel, k
				}
			}
		}
	}
}

// input reads one line of text; ok is false if the user cancels.
func input(prompt, value string) (string, bool) {
	for {
		draw(bold+prompt, "", "> "+value+"_", "", dim+"Enter confirm · Esc cancel")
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
