package main

import (
	"sort"
	"strings"
	"unicode"
)

// fuzzyScore reports whether the characters of query appear in text in order,
// ignoring case and spaces in the query. Consecutive characters and word starts
// score higher.
func fuzzyScore(query, text string) (int, bool) {
	q := []rune(strings.ToLower(strings.ReplaceAll(query, " ", "")))
	t := []rune(strings.ToLower(text))
	best, found := 0, len(q) == 0
	for start := 0; len(q) > 0 && start < len(t); start++ {
		if t[start] != q[0] {
			continue
		}
		score, n, last := 0, 0, -2
		for i := start; i < len(t) && n < len(q); i++ {
			if t[i] != q[n] {
				continue
			}
			score++
			if i == last+1 {
				score += 5
			}
			if i == 0 || !unicode.IsLetter(t[i-1]) && !unicode.IsDigit(t[i-1]) {
				score += 3
			}
			last, n = i, n+1
		}
		if n == len(q) && (!found || score > best) {
			best, found = score, true
		}
	}
	return best, found
}

// filter returns the indexes of matching rows, best first.
func filter(rows []row, query string) []int {
	var idx []int
	score := map[int]int{}
	for i, r := range rows {
		if s, ok := fuzzyScore(query, r.text); ok {
			idx = append(idx, i)
			score[i] = s
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return score[idx[a]] > score[idx[b]] })
	return idx
}
