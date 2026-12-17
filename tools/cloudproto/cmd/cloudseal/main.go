package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

var errUsage = errors.New("usage: cloudseal --root PATH --manifest PATH --vault ID --revision SHA --out NEWDIR")

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("cloudseal", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var rootDir, manifestPath, vault, revision, outDir string
	fs.StringVar(&rootDir, "root", "", "projection root directory containing .rhizome/db.sqlite and notes/")
	fs.StringVar(&manifestPath, "manifest", "", "path to JSON manifest file")
	fs.StringVar(&vault, "vault", "", "vault ID")
	fs.StringVar(&revision, "revision", "", "revision SHA")
	fs.StringVar(&outDir, "out", "", "new output directory")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("%w: unexpected positional arguments", errUsage)
	}
	if rootDir == "" || manifestPath == "" || vault == "" || revision == "" || outDir == "" {
		return fmt.Errorf("%w: all flags (--root, --manifest, --vault, --revision, --out) are required", errUsage)
	}
	if err := confidential.ValidateLabel(vault); err != nil {
		return fmt.Errorf("%w: invalid vault", errUsage)
	}
	if err := confidential.ValidateLabel(revision); err != nil {
		return fmt.Errorf("%w: invalid revision", errUsage)
	}

	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return fmt.Errorf("cloudseal: resolve root path: %w", err)
	}
	absManifest, err := filepath.Abs(manifestPath)
	if err != nil {
		return fmt.Errorf("cloudseal: resolve manifest path: %w", err)
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return fmt.Errorf("cloudseal: resolve output dir: %w", err)
	}

	if err := os.Mkdir(absOut, 0o700); err != nil {
		return fmt.Errorf("cloudseal: create output directory: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(absOut)
		}
	}()
	if err := os.Chmod(absOut, 0o700); err != nil {
		return fmt.Errorf("cloudseal: secure output directory: %w", err)
	}

	manifest, err := snapshot.ReadManifestFile(absManifest)
	if err != nil {
		return fmt.Errorf("cloudseal: read manifest: %w", err)
	}

	key, ciphertext, err := snapshot.SealProjection(ctx, absRoot, vault, revision, manifest)
	if err != nil {
		return fmt.Errorf("cloudseal: seal projection: %w", err)
	}
	defer confidential.ZeroBytes(key[:])

	if err := writePrivateFile(filepath.Join(absOut, "key.bin"), key[:]); err != nil {
		return fmt.Errorf("cloudseal: write key.bin: %w", err)
	}
	if err := writePrivateFile(filepath.Join(absOut, "ciphertext.bin"), ciphertext); err != nil {
		return fmt.Errorf("cloudseal: write ciphertext.bin: %w", err)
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
