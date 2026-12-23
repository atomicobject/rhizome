//go:build e2efake

package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/indexprogress"
)

// paceOntologyWrite lets a browser test hold a real ontology write open. The
// file RHIZOME_E2E_ONTOLOGY_PACE names is read after each written batch: "hold"
// waits for it to change, "fail" fails the write, and a duration slows it.
// Only an index run is paced, not the small saves other background work makes.
func paceOntologyWrite(ctx context.Context) error {
	path := os.Getenv("RHIZOME_E2E_ONTOLOGY_PACE")
	if path == "" || !indexprogress.Tracked(ctx) {
		return nil
	}
	for {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		wait := 50 * time.Millisecond
		pace := strings.TrimSpace(string(raw))
		switch pace {
		case "":
			return nil
		case "fail":
			return errors.New("the test failed this ontology write")
		case "hold":
		default:
			if wait, err = time.ParseDuration(pace); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		if pace != "hold" {
			return nil
		}
	}
}
