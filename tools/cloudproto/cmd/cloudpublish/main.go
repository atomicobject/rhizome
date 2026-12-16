package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

type probeEntry struct {
	Query string `json:"query"`
	Body  string `json:"body"`
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

var errUsage = errors.New("usage: cloudpublish --cli PATH --vault ID --revision ID --count N --out DIR")

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("cloudpublish", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var cliPath, vault, revision, outDir string
	var count int
	fs.StringVar(&cliPath, "cli", "", "path to rzm binary")
	fs.StringVar(&vault, "vault", "", "vault ID")
	fs.StringVar(&revision, "revision", "", "revision ID")
	fs.IntVar(&count, "count", 0, "synthetic note count")
	fs.StringVar(&outDir, "out", "", "new output directory")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("%w: unexpected positional arguments", errUsage)
	}
	if cliPath == "" || vault == "" || revision == "" || outDir == "" || count <= 0 {
		return fmt.Errorf("%w: all flags (--cli, --vault, --revision, --count, --out) are required", errUsage)
	}
	if err := confidential.ValidateLabel(vault); err != nil {
		return fmt.Errorf("%w: invalid vault", errUsage)
	}
	if err := confidential.ValidateLabel(revision); err != nil {
		return fmt.Errorf("%w: invalid revision", errUsage)
	}

	absCLI, err := filepath.Abs(cliPath)
	if err != nil {
		return fmt.Errorf("cloudpublish: resolve cli path: %w", err)
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return fmt.Errorf("cloudpublish: resolve output dir: %w", err)
	}

	if err := os.Mkdir(absOut, 0o700); err != nil {
		return fmt.Errorf("cloudpublish: create output directory: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(absOut)
		}
	}()
	if err := os.Chmod(absOut, 0o700); err != nil {
		return fmt.Errorf("cloudpublish: secure output directory: %w", err)
	}

	key, ciphertext, err := snapshot.Build(ctx, absCLI, vault, revision, count)
	if err != nil {
		return fmt.Errorf("cloudpublish: build snapshot: %w", err)
	}
	defer confidential.ZeroBytes(key[:])

	probes := make([]probeEntry, count)
	for i := range count {
		query, body := snapshot.Fixture(vault, revision, i)
		if query == "" || len(body) == 0 {
			return fmt.Errorf("cloudpublish: fixture generation failed at index %d", i)
		}
		probes[i] = probeEntry{
			Query: query,
			Body:  base64.StdEncoding.EncodeToString(body),
		}
	}
	probesJSON, err := json.Marshal(probes)
	if err != nil {
		return fmt.Errorf("cloudpublish: encode probes: %w", err)
	}
	probesJSON = append(probesJSON, '\n')

	if err := writePrivateFile(filepath.Join(absOut, "key.bin"), key[:]); err != nil {
		return fmt.Errorf("cloudpublish: write key.bin: %w", err)
	}
	if err := writePrivateFile(filepath.Join(absOut, "ciphertext.bin"), ciphertext); err != nil {
		return fmt.Errorf("cloudpublish: write ciphertext.bin: %w", err)
	}
	if err := writePrivateFile(filepath.Join(absOut, "probes.json"), probesJSON); err != nil {
		return fmt.Errorf("cloudpublish: write probes.json: %w", err)
	}

	cleanup = false
	return nil
}

func writePrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}
