package publisher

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
	"path/filepath"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	watcherSyncTimeout = 65 * time.Second
	watcherStopTimeout = 8 * time.Second
	cloudSealTimeout   = 90 * time.Second
)

type watcherLine struct {
	text string
	err  error
}

type projectionWatcher struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	lines    chan watcherLine
	readDone chan struct{}
}

func (w *projectionWatcher) isExited() bool {
	select {
	case <-w.readDone:
		return true
	default:
		return false
	}
}

func (p *Publisher) projectionEnv() []string {
	return []string{
		"HOME=" + p.projTemp,
		"TMPDIR=" + p.projTemp,
		"PATH=/usr/bin:/bin",
		"GIT_CONFIG_NOSYSTEM=1",
		"RZM_SKIP_REPO_DELEGATE=1",
	}
}

func (p *Publisher) resolveArtifactBin(name string) (string, error) {
	cand := filepath.Join(p.artifactsDir, exeName(name))
	resolved, err := filepath.EvalSymlinks(cand)
	if err != nil {
		return "", fmt.Errorf("%w: artifact binary %s unavailable", ErrUnsafeConfig, name)
	}
	if err := checkExecutableRegular(resolved); err != nil {
		return "", err
	}
	if pathsOverlap(resolved, p.root) || pathsOverlap(resolved, p.mirror) {
		return "", fmt.Errorf("%w: artifact binary %s must not reside inside managed paths", ErrUnsafeConfig, name)
	}
	return resolved, nil
}

func (p *Publisher) startWatcher(watchBin string) (*projectionWatcher, error) {
	cmd := exec.Command(watchBin)
	cmd.Dir = p.projRoot
	cmd.Env = p.projectionEnv()
	cmd.Stderr = io.Discard

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("publisher: projectionwatch stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("publisher: projectionwatch stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("publisher: start projectionwatch: %w", err)
	}

	w := &projectionWatcher{
		cmd:      cmd,
		stdin:    stdin,
		lines:    make(chan watcherLine, 4),
		readDone: make(chan struct{}),
	}
	go func() {
		defer close(w.readDone)
		defer close(w.lines)
		reader := bufio.NewReaderSize(stdout, 64)
		for {
			line, readErr := reader.ReadString('\n')
			if line != "" || readErr != nil {
				w.lines <- watcherLine{text: line, err: readErr}
			}
			if readErr != nil {
				return
			}
		}
	}()
	return w, nil
}

func (p *Publisher) stopWatcher() error {
	p.watcherMu.Lock()
	w := p.watcher
	p.watcher = nil
	p.watcherMu.Unlock()

	if w == nil {
		return nil
	}
	_ = w.stdin.Close()
	select {
	case <-w.readDone:
	case <-time.After(watcherStopTimeout):
		if w.cmd.Process != nil {
			_ = w.cmd.Process.Kill()
		}
		<-w.readDone
	}
	err := w.cmd.Wait()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil
		}
	}
	return err
}

func (p *Publisher) beginProjection(ctx context.Context) error {
	p.watcherMu.Lock()
	w := p.watcher
	p.watcherMu.Unlock()
	// The first build starts the watcher only after materializing its files.
	if w == nil || w.isExited() {
		return nil
	}
	return p.watcherCommand(ctx, w, "begin", "paused")
}

func (p *Publisher) syncWatcher(ctx context.Context, watchBin string) error {
	p.watcherMu.Lock()
	w := p.watcher
	p.watcherMu.Unlock()

	if w != nil && w.isExited() {
		_ = p.stopWatcher()
		w = nil
	}
	if w == nil {
		var err error
		w, err = p.startWatcher(watchBin)
		if err != nil {
			return err
		}
		p.watcherMu.Lock()
		p.watcher = w
		p.watcherMu.Unlock()
	}

	return p.watcherCommand(ctx, w, "sync", "ready")
}

func (p *Publisher) watcherCommand(ctx context.Context, w *projectionWatcher, command, response string) error {
	if _, err := io.WriteString(w.stdin, command+"\n"); err != nil {
		_ = p.stopWatcher()
		return fmt.Errorf("publisher: projection failed to synchronize: %w", err)
	}

	timer := time.NewTimer(watcherSyncTimeout)
	defer timer.Stop()

	select {
	case msg, ok := <-w.lines:
		if !ok || msg.err != nil || msg.text != response+"\n" {
			_ = p.stopWatcher()
			return errors.New("publisher: projection failed to synchronize")
		}
		return nil
	case <-timer.C:
		_ = p.stopWatcher()
		return errors.New("publisher: projection synchronization timed out")
	case <-ctx.Done():
		_ = p.stopWatcher()
		return ctx.Err()
	}
}

func (p *Publisher) runCloudSeal(
	ctx context.Context,
	sealBin, revision string,
	manifest []hosted.Entry,
) ([32]byte, []byte, error) {
	var zeroKey [32]byte
	if manifest == nil {
		manifest = []hosted.Entry{}
	}
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return zeroKey, nil, fmt.Errorf("publisher: encode manifest: %w", err)
	}

	workDir, err := os.MkdirTemp(p.projTemp, "build-*")
	if err != nil {
		return zeroKey, nil, fmt.Errorf("publisher: create build temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	if err := os.Chmod(workDir, 0o700); err != nil {
		return zeroKey, nil, fmt.Errorf("publisher: secure build temp dir: %w", err)
	}

	manifestPath := filepath.Join(workDir, "manifest.json")
	if err := writePrivateFile(manifestPath, manifestJSON); err != nil {
		return zeroKey, nil, fmt.Errorf("publisher: write manifest: %w", err)
	}
	outDir := filepath.Join(workDir, "sealed")

	sealCtx, cancel := context.WithTimeout(ctx, cloudSealTimeout)
	defer cancel()

	cmd := exec.CommandContext(sealCtx, sealBin,
		"--root", p.projRoot,
		"--vault", p.vault,
		"--revision", revision,
		"--manifest", manifestPath,
		"--out", outDir,
	)
	cmd.Dir = p.projRoot
	cmd.Env = p.projectionEnv()
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 256 {
			msg = msg[:256]
		}
		if msg != "" {
			return zeroKey, nil, fmt.Errorf("publisher: cloudseal failed: %s", msg)
		}
		return zeroKey, nil, fmt.Errorf("publisher: cloudseal failed: %w", err)
	}

	keyBytes, err := readFileNoFollow(filepath.Join(outDir, "key.bin"), 64)
	if err != nil {
		return zeroKey, nil, fmt.Errorf("publisher: read sealed key: %w", err)
	}
	defer func() {
		for i := range keyBytes {
			keyBytes[i] = 0
		}
	}()
	if len(keyBytes) != len(zeroKey) {
		return zeroKey, nil, errors.New("publisher: invalid sealed key size")
	}
	var key [32]byte
	copy(key[:], keyBytes)

	ciphertext, err := readFileNoFollow(filepath.Join(outDir, "ciphertext.bin"), 0)
	if err != nil {
		return zeroKey, nil, fmt.Errorf("publisher: read sealed ciphertext: %w", err)
	}
	return key, ciphertext, nil
}
