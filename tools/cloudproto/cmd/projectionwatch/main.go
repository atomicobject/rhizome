// Command projectionwatch runs only inside a service-owned projection.
// Its private pipe exposes the watcher barrier without starting the web server.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
)

func main() {
	if err := run(context.Background(), os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "projection watcher unavailable")
		os.Exit(1)
	}
}

func run(ctx context.Context, input io.Reader, output io.Writer) (err error) {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	rt, err := bootstrap.NewLiveRuntime(ctx, bootstrap.LiveOptions{VaultName: root, DisableSessionStore: true})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rt.Close()) }()
	if !rt.ElectionWon() {
		return bootstrap.ErrNotRuntimeOwner
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 32), 32)
	for scanner.Scan() {
		if scanner.Text() != "sync" {
			return errors.New("unknown command")
		}
		if err := syncIndex(ctx, rt); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(output, "ready"); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func syncIndex(parent context.Context, rt *bootstrap.LiveRuntime) error {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	if err := rt.WaitForCodeIndex(ctx); err != nil {
		return err
	}
	for {
		err := rt.SyncWatcher(ctx)
		if !errors.Is(err, bootstrap.ErrWatcherPending) && !errors.Is(err, lane.ErrPreempted) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
