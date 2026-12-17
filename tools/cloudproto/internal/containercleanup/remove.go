package containercleanup

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// Remove accepts a concurrent Docker --rm only once the daemon confirms absence.
func Remove(name, dir string, env []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		cmd := exec.CommandContext(ctx, "docker", "rm", "-f", name)
		cmd.Dir = dir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		msg := strings.ToLower(string(out))
		if strings.Contains(msg, "no such container: "+strings.ToLower(name)) {
			return nil
		}
		if !strings.Contains(msg, "already in progress") {
			return errors.New("failed to remove Docker container " + name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
	}
}
