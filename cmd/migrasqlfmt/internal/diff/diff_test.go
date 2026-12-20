// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package diff

import (
	"strings"
	"testing"
)

func TestUnified(t *testing.T) {
	cases := []struct {
		name     string
		old, new string
		want     string
	}{
		{
			name: "equal",
			old:  "a\nb\n",
			new:  "a\nb\n",
			want: "",
		},
		{
			name: "one line changed",
			old:  "a\nb\nc\n",
			new:  "a\nB\nc\n",
			want: "diff x.orig x\n--- x.orig\n+++ x\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n",
		},
		{
			name: "line added at the end",
			old:  "a\n",
			new:  "a\nb\n",
			want: "diff x.orig x\n--- x.orig\n+++ x\n@@ -1 +1,2 @@\n a\n+b\n",
		},
		{
			name: "everything replaced",
			old:  "a\n",
			new:  "b\n",
			want: "diff x.orig x\n--- x.orig\n+++ x\n@@ -1 +1 @@\n-a\n+b\n",
		},
		{
			name: "empty old",
			old:  "",
			new:  "a\n",
			want: "diff x.orig x\n--- x.orig\n+++ x\n@@ -0,0 +1 @@\n+a\n",
		},
		{
			name: "no newline at end",
			old:  "a\nb",
			new:  "a\nb\n",
			want: "diff x.orig x\n--- x.orig\n+++ x\n@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+b\n",
		},
		{
			name: "two hunks",
			old:  "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n",
			new:  "one\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\ntwelve\n",
			want: "diff x.orig x\n--- x.orig\n+++ x\n@@ -1,4 +1,4 @@\n-1\n+one\n 2\n 3\n 4\n@@ -9,4 +9,4 @@\n 9\n 10\n 11\n-12\n+twelve\n",
		},
		{
			name: "close changes share a hunk",
			old:  "1\n2\n3\n4\n5\n6\n7\n",
			new:  "one\n2\n3\n4\n5\n6\nseven\n",
			want: "diff x.orig x\n--- x.orig\n+++ x\n@@ -1,7 +1,7 @@\n-1\n+one\n 2\n 3\n 4\n 5\n 6\n-7\n+seven\n",
		},
		{
			name: "moved line",
			old:  "a\nb\nc\n",
			new:  "b\nc\na\n",
			want: "diff x.orig x\n--- x.orig\n+++ x\n@@ -1,3 +1,3 @@\n-a\n b\n c\n+a\n",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := string(Unified("x.orig", "x", []byte(tt.old), []byte(tt.new)))
			if got != tt.want {
				t.Errorf("Unified() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestUnifiedApplies checks that applying each diff to the old text gives
// the new text, for inputs with repeated lines, where the anchors run out.
func TestUnifiedApplies(t *testing.T) {
	cases := [][2]string{
		{"a\na\na\n", "a\nb\na\n"},
		{"x\ny\nx\ny\n", "y\nx\ny\nx\n"},
		{"SELECT\n    a,\n    b\nFROM\n    t;\n", "SELECT a, b FROM t;\n"},
		{"1\n2\n3\n", ""},
	}
	for _, c := range cases {
		if got := apply(c[0], edits(c[0], c[1])); got != c[1] {
			t.Errorf("applying the diff from %q gives %q, want %q", c[0], got, c[1])
		}
	}
}

func edits(old, new string) []edit {
	return diff(lines([]byte(old)), lines([]byte(new)))
}

func apply(old string, edits []edit) string {
	var out strings.Builder
	oldLines := lines([]byte(old))
	i := 0
	for _, e := range edits {
		switch e.kind {
		case ' ':
			out.WriteString(oldLines[i])
			i++
		case '-':
			i++
		case '+':
			out.WriteString(e.line)
		}
	}
	return out.String()
}
