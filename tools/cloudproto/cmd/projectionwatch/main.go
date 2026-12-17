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
)

const defaultSyncTimeout = time.Minute

func main() {
	if err := run(context.Background(), os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "projection watcher unavailable")
		os.Exit(1)
	}
}

func run(ctx context.Context, input io.Reader, output io.Writer) error {
	return runWithTimeout(ctx, input, output, defaultSyncTimeout)
}

func runWithTimeout(ctx context.Context, input io.Reader, output io.Writer, syncTimeout time.Duration) (err error) {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	w, err := openProjectionWatcher(ctx, root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, w.Close()) }()

	if syncTimeout <= 0 {
		syncTimeout = defaultSyncTimeout
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 32), 32)
	var resume chan struct{}
	for scanner.Scan() {
		switch scanner.Text() {
		case "begin":
			if resume != nil {
				return errors.New("batch already started")
			}
			resume = make(chan struct{})
			select {
			case w.pause <- resume:
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(syncTimeout):
				return context.DeadlineExceeded
			}
			if _, err := fmt.Fprintln(output, "paused"); err != nil {
				return err
			}
			continue
		case "sync":
			if resume != nil {
				close(resume)
				resume = nil
			}
		default:
			return errors.New("unknown command")
		}
		if err := syncIndex(ctx, w, syncTimeout); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(output, "ready"); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func syncIndex(parent context.Context, w *projectionWatcher, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	return w.Sync(ctx)
}
