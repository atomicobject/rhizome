package main

import (
	"bytes"
	"errors"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/experiment"
	"strings"
	"testing"
)

func TestOfflineDefaultAndIncompleteArguments(t *testing.T) {
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent/no-config")
	t.Setenv("AWS_PROFILE", "nonexistent")
	var out bytes.Buffer
	if err := execute(t.Context(), nil, &out); err != nil || !strings.Contains(out.String(), "forecast") {
		t.Fatal(err, out.String())
	}
	for _, args := range [][]string{{"run"}, {"clean"}, {"live"}, {"run", "--allow-ecs-compute-role", "--runtime", "direct", "--account", "000000000000", "--artifacts", "."}, {"check", "--account", "000000000000", "--runtime", "direct"}, {"clean", "--run-id", "id"}, {"run", "--run-id", "id", "--runtime", "direct"}} {
		if err := execute(t.Context(), args, &out); !errors.Is(err, experiment.ErrSafety) {
			t.Fatal(args, err)
		}
	}
}
