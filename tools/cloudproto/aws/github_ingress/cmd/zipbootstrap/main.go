package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <bootstrap-binary> <output-zip>\n", os.Args[0])
		os.Exit(2)
	}
	binPath, outPath := os.Args[1], os.Args[2]
	raw, err := os.ReadFile(binPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read bootstrap binary: %v\n", err)
		os.Exit(1)
	}
	if len(raw) == 0 {
		fmt.Fprintln(os.Stderr, "bootstrap binary is empty")
		os.Exit(1)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{
		Name:           "bootstrap",
		Method:         zip.Deflate,
		Modified:       time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		CreatorVersion: 3 << 8,
	}
	hdr.SetMode(0o755)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create zip header: %v\n", err)
		os.Exit(1)
	}
	if _, err := w.Write(raw); err != nil {
		fmt.Fprintf(os.Stderr, "write zip body: %v\n", err)
		os.Exit(1)
	}
	if err := zw.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "close zip writer: %v\n", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "create output directory: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write output zip: %v\n", err)
		os.Exit(1)
	}
}
