package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/emulator"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "INVALID run, failures >= 1:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) (err error) {
	if len(args) == 1 && args[0] == "reader" {
		return readerMain(ctx)
	}
	if len(args) != 5 || (args[0] != "smoke" && args[0] != "bench") {
		return errors.New("use tools/cloudproto/run.sh smoke or bench")
	}
	mode, cli, path, normal, hostile := args[0], args[1], args[2], args[3], args[4]
	store, err := emulator.Start(ctx, path)
	if err != nil {
		return fmt.Errorf("start local emulator: %w", err)
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	fmt.Printf("runtime=%s os=%s arch=%s CPUs=%d mode=%s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), mode)
	if err = exercise(ctx, store, cli, normal, hostile); err != nil {
		return err
	}
	fmt.Println("PASS publication, two-vault retrieval, stale revision, independent denial and revocation")
	if mode == "smoke" {
		return nil
	}
	for _, n := range []int{16, 4000} {
		if err := benchmark(ctx, store, cli, normal, n); err != nil {
			return err
		}
	}
	return nil
}
