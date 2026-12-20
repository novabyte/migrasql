// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Package diff computes line based unified diffs.
package diff

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
)

const context = 3

// edit is one line of a diff: kept (' '), deleted ('-') or inserted ('+').
type edit struct {
	kind byte
	line string
}

// Unified returns a unified diff from old to new, with three lines of
// context, or nil if they are equal.
func Unified(oldName, newName string, old, new []byte) []byte {
	if bytes.Equal(old, new) {
		return nil
	}
	edits := diff(lines(old), lines(new))
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "diff %s %s\n--- %s\n+++ %s\n", oldName, newName, oldName, newName)
	// Find the hunks: runs of changes with their context, merging runs whose
	// context touches.
	for i := 0; i < len(edits); {
		if edits[i].kind == ' ' {
			i++
			continue
		}
		start := max(i-context, 0)
		end := i
		for end < len(edits) {
			if edits[end].kind != ' ' {
				end++
				continue
			}
			next := end
			for next < len(edits) && edits[next].kind == ' ' {
				next++
			}
			if next == len(edits) || next-end > 2*context {
				end = min(end+context, len(edits))
				break
			}
			end = next
		}
		writeHunk(&buf, edits, start, end)
		i = end
	}
	return buf.Bytes()
}

func writeHunk(buf *bytes.Buffer, edits []edit, start, end int) {
	oldLine, newLine := 1, 1
	for _, e := range edits[:start] {
		if e.kind != '+' {
			oldLine++
		}
		if e.kind != '-' {
			newLine++
		}
	}
	oldCount, newCount := 0, 0
	for _, e := range edits[start:end] {
		if e.kind != '+' {
			oldCount++
		}
		if e.kind != '-' {
			newCount++
		}
	}
	fmt.Fprintf(buf, "@@ -%s +%s @@\n", hunkRange(oldLine, oldCount), hunkRange(newLine, newCount))
	for _, e := range edits[start:end] {
		buf.WriteByte(e.kind)
		buf.WriteString(e.line)
		if !strings.HasSuffix(e.line, "\n") {
			buf.WriteString("\n\\ No newline at end of file\n")
		}
	}
}

func hunkRange(line, count int) string {
	if count == 0 {
		line-- // an empty range names the line before it
	}
	if count == 1 {
		return fmt.Sprint(line)
	}
	return fmt.Sprintf("%d,%d", line, count)
}

// lines splits text into lines, each with its newline.
func lines(text []byte) []string {
	s := strings.SplitAfter(string(text), "\n")
	if len(s) > 0 && s[len(s)-1] == "" {
		s = s[:len(s)-1]
	}
	return s
}

// diff returns the edits from a to b. It matches the lines which appear
// exactly once in both, in order, as anchors, as patience diff does, and
// compares what lies between them recursively.
func diff(a, b []string) []edit {
	var out []edit
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	for _, l := range a[:prefix] {
		out = append(out, edit{' ', l})
	}
	out = append(out, middle(a[prefix:len(a)-suffix], b[prefix:len(b)-suffix])...)
	for _, l := range a[len(a)-suffix:] {
		out = append(out, edit{' ', l})
	}
	return out
}

func middle(a, b []string) []edit {
	if len(a) == 0 || len(b) == 0 {
		return replace(a, b)
	}
	anchors := uniqueAnchors(a, b)
	if len(anchors) == 0 {
		if len(a)*len(b) <= 1<<20 {
			return lcs(a, b)
		}
		return replace(a, b)
	}
	var out []edit
	i, j := 0, 0
	for _, p := range anchors {
		out = append(out, diff(a[i:p[0]], b[j:p[1]])...)
		out = append(out, edit{' ', a[p[0]]})
		i, j = p[0]+1, p[1]+1
	}
	return append(out, diff(a[i:], b[j:])...)
}

func replace(a, b []string) []edit {
	out := make([]edit, 0, len(a)+len(b))
	for _, l := range a {
		out = append(out, edit{'-', l})
	}
	for _, l := range b {
		out = append(out, edit{'+', l})
	}
	return out
}

// uniqueAnchors returns the longest increasing sequence of index pairs of
// lines which appear exactly once in each of a and b.
func uniqueAnchors(a, b []string) [][2]int {
	type count struct{ a, b, ai, bi int }
	counts := make(map[string]*count)
	for i, l := range a {
		c := counts[l]
		if c == nil {
			c = &count{}
			counts[l] = c
		}
		c.a++
		c.ai = i
	}
	for i, l := range b {
		if c := counts[l]; c != nil {
			c.b++
			c.bi = i
		}
	}
	var pairs [][2]int
	for _, c := range counts {
		if c.a == 1 && c.b == 1 {
			pairs = append(pairs, [2]int{c.ai, c.bi})
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i][0] < pairs[j][0] })
	// Patience sorting finds the longest run of pairs increasing in b.
	var (
		tails []int // index into pairs of the last pair of each pile
		prev  = make([]int, len(pairs))
	)
	for k, p := range pairs {
		pile := sort.Search(len(tails), func(t int) bool { return pairs[tails[t]][1] > p[1] })
		prev[k] = -1
		if pile > 0 {
			prev[k] = tails[pile-1]
		}
		if pile == len(tails) {
			tails = append(tails, k)
		} else {
			tails[pile] = k
		}
	}
	if len(tails) == 0 {
		return nil
	}
	out := make([][2]int, len(tails))
	for k, n := tails[len(tails)-1], len(tails)-1; k >= 0; k, n = prev[k], n-1 {
		out[n] = pairs[k]
	}
	return out
}

// lcs returns the edits from a to b which keep a longest common subsequence
// of lines.
func lcs(a, b []string) []edit {
	n, m := len(a), len(b)
	table := make([]int32, (n+1)*(m+1))
	at := func(i, j int) *int32 { return &table[i*(m+1)+j] }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				*at(i, j) = *at(i+1, j+1) + 1
			case *at(i+1, j) >= *at(i, j+1):
				*at(i, j) = *at(i+1, j)
			default:
				*at(i, j) = *at(i, j+1)
			}
		}
	}
	var out []edit
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			out = append(out, edit{' ', a[i]})
			i++
			j++
		case *at(i+1, j) >= *at(i, j+1):
			out = append(out, edit{'-', a[i]})
			i++
		default:
			out = append(out, edit{'+', b[j]})
			j++
		}
	}
	return append(out, replace(a[i:], b[j:])...)
}
