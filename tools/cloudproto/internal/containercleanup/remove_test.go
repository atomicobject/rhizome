//go:build unix

package containercleanup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemovalNeedsSuccessOrConfirmedAbsence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\necho \"$RESULT\" >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		result string
		ok     bool
	}{
		{"permission denied", false}, {"No such container: other", false}, {"Error response from daemon: No such container: test-name", true},
	} {
		if err := Remove("test-name", dir, []string{"RESULT=" + tc.result}); (err == nil) != tc.ok {
			t.Fatalf("%s: %v", tc.result, err)
		}
	}
}
