package paths

import "testing"

func TestRelFromDir(t *testing.T) {
	for _, tc := range []struct{ dir, target, want string }{
		{".", "a/B.md", "a/B.md"},
		{"a", "a/B.md", "B.md"},
		{"a", "B.md", "../B.md"},
		{"a/deep", "a/b/C.md", "../b/C.md"},
		{"a", "ab/C.md", "../ab/C.md"},
		{"c", "../x.go", "../../x.go"},
		{"a/b", "a", ".."},
		{"a", "a", "."},
		{".", ".", "."},
	} {
		if got := RelFromDir(tc.dir, tc.target); got != tc.want {
			t.Errorf("RelFromDir(%q, %q) = %q, want %q", tc.dir, tc.target, got, tc.want)
		}
	}
}
