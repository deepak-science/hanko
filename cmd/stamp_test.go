package cmd

import "testing"

func TestLineDiff(t *testing.T) {
	cases := []struct{ name, before, after, want string }{
		{"no change", "a\n", "a\n", "  (no change)\n"},
		{
			"separate hunks", "a\nb\nc\nd\ne\n", "a\nB\nc\nD\nE\n",
			"--- a/f\n+++ b/f\n@@ -2 +2 @@\n-b\n+B\n@@ -4,2 +4,2 @@\n-d\n-e\n+D\n+E\n",
		},
		{"line count changes", "x\ny\n", "z\n", "--- a/f\n+++ b/f\n@@ -1,2 +1 @@\n-x\n-y\n+z\n"},
		{"from empty", "", "z\n", "--- a/f\n+++ b/f\n@@ -0,0 +1 @@\n+z\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lineDiff("f", []byte(tc.before), []byte(tc.after)); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
