package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/decision"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

type config struct {
	Selected         selection
	Image            string
	Notes, Run, Size int
}

// The child asks for the one selected ciphertext only after authorization.
// The runner retains the SDK connection and all emulator credentials.
type pipeSource struct {
	in      io.ReadCloser
	out     io.Writer
	object  string
	size    int
	fetched bool
}

func (src *pipeSource) Get(ctx context.Context, id string) ([]byte, error) {
	if id != src.object || src.fetched || src.size < 1 || src.size > snapshot.MaxCiphertextBytes {
		return nil, errors.New("unexpected object request")
	}
	src.fetched = true
	if _, err := fmt.Fprintln(src.out, "fetch"); err != nil {
		return nil, err
	}
	data := make([]byte, src.size)
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(src.in, data); done <- err }()
	select {
	case <-ctx.Done():
		_ = src.in.Close()
		return nil, ctx.Err()
	case err := <-done:
		return data, err
	}
}

func readerMain(ctx context.Context) (err error) {
	stdin := bufio.NewReader(os.Stdin)
	line, err := stdin.ReadSlice('\n')
	var cfg config
	if err != nil || json.Unmarshal(line, &cfg) != nil || cfg.Notes < 2 || cfg.Notes > 4000 {
		return errors.New("invalid reader input")
	}
	t := trial{Revision: cfg.Selected.Revision, Run: cfg.Run, Notes: cfg.Notes, Bytes: cfg.Size}
	start := time.Now()
	helper, err := decision.Start(ctx, cfg.Image)
	if err != nil {
		return errors.New("authorization helper startup failed")
	}
	defer func() { err = errors.Join(err, helper.Close()) }()
	t.Startup = time.Since(start)
	src := &pipeSource{in: os.Stdin, out: os.Stdout, object: cfg.Selected.Object, size: cfg.Size}
	v := &vault{current: cfg.Selected, restore: fromStore(src)}
	defer func() { err = errors.Join(err, v.evict()) }()
	token := opaqueID()
	s := &service{helper: helper, vaults: map[string]*vault{"alpha": v},
		grants: map[string]grant{token: {"u1", "alpha", true, time.Now().Add(5 * time.Minute)}}}
	l, err := listen(s)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, l.close()) }()
	q, expected := snapshot.Fixture("alpha", cfg.Selected.Revision, 1)
	result, err := l.ok(ctx, token, "search", request{Vault: "alpha", Query: q})
	if err != nil {
		return err
	}
	if !src.fetched || result.Revision != cfg.Selected.Revision || len(result.IDs) != 1 || s.decisions.Load() != 1 {
		return errors.New("incorrect first search")
	}
	if _, err := fmt.Fprintln(os.Stdout, "first"); err != nil {
		return err
	}
	// Each Open issues new opaque IDs. Check the search result against
	// the original fixture bytes outside the cold latency interval.
	body, err := v.index.Note(result.IDs[0])
	if err != nil || !bytes.Equal(body, expected) {
		return errors.New("unexpected first search content")
	}
	t.Restore = result.Restore
	t.Queue, t.Decision, t.FirstQuery = result.Queue, result.Decision, result.QueryTime
	mix, err := probes(ctx, v, cfg.Notes)
	if err != nil {
		return err
	}
	work := workload{v, l, token, mix}
	if err := work.warm(ctx, &t, s); err != nil {
		return err
	}
	if helper.Restarts() != 0 {
		return errors.New("authorization helper restarted during measurement")
	}
	t.PeakRSSBytes = int64(processPeakRSSBytes())
	if t.PeakRSSBytes <= 0 {
		return errors.New("peak RSS unavailable")
	}
	return json.NewEncoder(os.Stdout).Encode(t)
}

func launch(ctx context.Context, cfg config, store objects) (trial, error) {
	childCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		return trial{}, err
	}
	cmd := exec.CommandContext(childCtx, exe, "reader")
	cmd.Stderr = os.Stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 10 * time.Second
	input, err := cmd.StdinPipe()
	if err != nil {
		return trial{}, err
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		return trial{}, err
	}
	in := bufio.NewReader(output)
	puts, gets := store.Counts()
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return trial{}, err
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = input.Close()
			_ = cmd.Wait()
		}
	}()
	if err := json.NewEncoder(input).Encode(cfg); err != nil {
		return trial{}, err
	}
	line, err := in.ReadSlice('\n')
	if err != nil || string(line) != "fetch\n" {
		return trial{}, errors.New("reader did not request snapshot")
	}
	data, err := store.Get(childCtx, cfg.Selected.Object)
	if err != nil || len(data) != cfg.Size {
		return trial{}, errors.New("cold fetch failed")
	}
	if _, err := input.Write(data); err != nil {
		return trial{}, err
	}
	if err := input.Close(); err != nil {
		return trial{}, err
	}
	line, err = in.ReadSlice('\n')
	first := time.Since(start)
	if err != nil || string(line) != "first\n" {
		return trial{}, errors.New("reader failed first query")
	}
	var t trial
	if err := json.NewDecoder(io.LimitReader(in, 2<<20)).Decode(&t); err != nil {
		return trial{}, errors.New("missing reader measurements")
	}
	if err := cmd.Wait(); err != nil {
		return trial{}, err
	}
	p, g := store.Counts()
	if p != puts || g-gets != 1 || len(t.Series) != 8 {
		return trial{}, errors.New("unexpected object traffic or incomplete trial")
	}
	t.Gets = g - gets
	t.First = first
	return t, nil
}
