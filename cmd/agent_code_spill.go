package cmd

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentcode"
)

const (
	// defaultMaxStdoutBytes stays below the ~8 KB stdout cap coding-agent
	// harnesses apply before they head-truncate command output.
	defaultMaxStdoutBytes = 6 << 10
	spillRetention        = 24 * time.Hour
	spillKeep             = 100
	spillDirName          = "code-execute"
	// maxIndentDepth bounds pretty-printing: deeper results spill compact,
	// since indentation grows with depth on every line.
	maxIndentDepth = 32
)

var (
	spillFileName    = regexp.MustCompile(`^\d{8}T\d{6}Z-[0-9a-f]{16}\.json$`)
	spillTempName    = regexp.MustCompile(`^\.tmp-\d+$`)
	errEnvelopeLarge = errors.New("the spill summary cannot fit the stdout limit")
)

type agentCodeOutputOptions struct {
	MaxStdoutBytes int
	Inline         bool
	OutputFile     string
}

// prepare validates the output flags and resolves a relative --output-file
// against the working directory, before the script runs.
func (o *agentCodeOutputOptions) prepare(getwd func() (string, error)) error {
	if o.MaxStdoutBytes < 0 {
		return fmt.Errorf("--max-stdout-bytes must be zero or positive")
	}
	if o.Inline && o.OutputFile != "" {
		return fmt.Errorf("use only one of --inline or --output-file")
	}
	if o.OutputFile == "" {
		return nil
	}
	if !filepath.IsAbs(o.OutputFile) {
		cwd, err := getwd()
		if err != nil {
			return fmt.Errorf("write --output-file: %w", err)
		}
		o.OutputFile = filepath.Join(cwd, o.OutputFile)
	}
	if !spillEnvelopeFits(o.OutputFile) {
		return fmt.Errorf("--output-file path is too long for the %d-byte stdout summary", maxSpillEnvelopeBytes)
	}
	return nil
}

// redirectedToFile reports whether the caller sent stdout to a file of its own,
// where a summary would lose the result. Agent shells also capture output in a
// file, but one that stderr shares, and there the summary still protects them.
func redirectedToFile(stdout, stderr io.Writer) bool {
	out, ok := stdout.(*os.File)
	if !ok {
		return false
	}
	info, err := out.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if errOut, ok := stderr.(*os.File); ok {
		errInfo, err := errOut.Stat()
		return err == nil && !os.SameFile(info, errInfo)
	}
	return true
}

// writeAgentCodeResult prints the execution envelope inline when it fits the
// stdout budget and otherwise spills the full result to a file and prints a
// bounded summary that names it. An explicit output file always spills. It
// returns an error only after printing the result some way, so the caller
// reports the error without losing the script's outcome.
func writeAgentCodeResult(w io.Writer, result agentcode.ExecuteResult, vaultPath string, options agentCodeOutputOptions, now time.Time) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if options.OutputFile == "" && (options.Inline || options.MaxStdoutBytes == 0 || len(encoded) <= options.MaxStdoutBytes) {
		_, err = w.Write(encoded)
		return err
	}
	data, err := spillContent(result)
	if err != nil {
		return err
	}
	if options.OutputFile != "" {
		envelope, writeErr := writeAgentCodeOutputFile(options.OutputFile, result, data)
		if writeErr != nil {
			writeErr = fmt.Errorf("write --output-file: %w", writeErr)
			return errors.Join(writeInlineWithDiagnostic(w, result, writeErr.Error()), writeErr)
		}
		_, err = w.Write(envelope)
		return err
	}
	envelope, err := spillAgentCodeResult(vaultPath, result, data, now)
	if err != nil {
		// Losing the evidence is worse than a truncated stdout: print it inline.
		return writeInlineWithDiagnostic(w, result, "could not spill the result to a file: "+err.Error())
	}
	_, err = w.Write(envelope)
	return err
}

func writeInlineWithDiagnostic(w io.Writer, result agentcode.ExecuteResult, diagnostic string) error {
	result.Diagnostics = append(append([]string(nil), result.Diagnostics...), diagnostic)
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = w.Write(append(encoded, '\n'))
	return err
}

// spillContent is the file body: the full execution envelope (ok, result,
// error, diagnostics, timing) so neither large results nor warnings/errors
// are lost when stdout switches to a bounded summary.
func spillContent(result agentcode.ExecuteResult) ([]byte, error) {
	envelope := struct {
		OK          bool                    `json:"ok"`
		Result      json.RawMessage         `json:"result"`
		Error       *agentcode.ExecuteError `json:"error,omitempty"`
		Diagnostics []string                `json:"diagnostics,omitempty"`
		Timing      map[string]float64      `json:"timing"`
	}{
		OK:          result.OK,
		Result:      result.Result,
		Error:       result.Error,
		Diagnostics: result.Diagnostics,
		Timing: map[string]float64{
			"startupMs": float64(result.Timing.Startup.Microseconds()) / 1000,
			"scriptMs":  float64(result.Timing.Script.Microseconds()) / 1000,
		},
	}
	if len(bytes.TrimSpace(envelope.Result)) == 0 {
		envelope.Result = json.RawMessage("null")
	}
	encoded, err := encodeJSONLine(envelope)
	if err != nil {
		return nil, err
	}
	return formatSpillJSON(encoded)
}

// formatSpillJSON indents JSON two spaces so files read well by line range,
// keeping compact JSON when nesting or indentation would bloat the file.
func formatSpillJSON(raw []byte) ([]byte, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("null")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, fmt.Errorf("format result: %w", err)
	}
	out := compact.Bytes()
	if jsonDepth(raw) <= maxIndentDepth {
		var indented bytes.Buffer
		if err := json.Indent(&indented, raw, "", "  "); err == nil && indented.Len() <= 4*compact.Len()+4096 {
			out = indented.Bytes()
		}
	}
	return append(out, '\n'), nil
}

// jsonDepth is the deepest array/object nesting in valid JSON.
func jsonDepth(raw []byte) int {
	depth, deepest := 0, 0
	inString, escaped := false, false
	for _, b := range raw {
		switch {
		case inString:
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				inString = false
			}
		case b == '"':
			inString = true
		case b == '[' || b == '{':
			depth++
			deepest = max(deepest, depth)
		case b == ']' || b == '}':
			depth--
		}
	}
	return deepest
}

// writeAgentCodeOutputFile writes an explicit --output-file through a temp
// file and rename (atomic on Unix; a best-effort replace on Windows) and
// returns the stdout summary.
func writeAgentCodeOutputFile(path string, result agentcode.ExecuteResult, data []byte) ([]byte, error) {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	tmp, err := writeTempFile(filepath.Dir(path), ".rzm-spill-*.tmp", data)
	if err != nil {
		return nil, err
	}
	envelope, err := buildSpillEnvelope(result, path, data)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return nil, err
	}
	return envelope, nil
}

// writeTempFile writes data to a new 0600 temp file in dir, fully flushed and
// closed, and returns its path.
func writeTempFile(dir, pattern string, data []byte) (string, error) {
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// spillAgentCodeResult writes the result under the vault's ignored state
// directory, falling back to the user's temp directory when the vault's is
// unusable or its path cannot fit the stdout summary, and prunes old spills.
func spillAgentCodeResult(vaultPath string, result agentcode.ExecuteResult, data []byte, now time.Time) ([]byte, error) {
	type location struct{ root, dir string }
	var locations []location
	if vaultPath != "" {
		locations = append(locations, location{vaultPath, filepath.Join(vaultPath, ".rhizome", "state", spillDirName)})
	}
	if root, dir, ok := fallbackSpillLocation(); ok {
		locations = append(locations, location{root, dir})
	}
	var errs []error
	for _, loc := range locations {
		envelope, path, err := spillInto(loc.root, loc.dir, result, data, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		pruneSpillDir(loc.dir, now, filepath.Base(path))
		return envelope, nil
	}
	return nil, errors.Join(errs...)
}

func spillInto(root, dir string, result agentcode.ExecuteResult, data []byte, now time.Time) ([]byte, string, error) {
	if err := ensureContainedSpillDir(root, dir); err != nil {
		return nil, "", err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return nil, "", err
	}
	path := filepath.Join(dir, now.UTC().Format("20060102T150405Z")+"-"+hex.EncodeToString(suffix)+".json")
	envelope, err := buildSpillEnvelope(result, path, data)
	if err != nil {
		return nil, "", err
	}
	// Write under a temp name and rename once complete, so a concurrent
	// pruner or reader never sees a partial spill.
	tmp, err := writeTempFile(dir, ".tmp-*", data)
	if err != nil {
		return nil, "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return nil, "", err
	}
	return envelope, path, nil
}

// ensureContainedSpillDir walks each component below root before creating it,
// rejecting symlinks at any level (even pointing inside root) so spilling and
// pruning never create directories or publish files outside the expected path.
func ensureContainedSpillDir(root, dir string) error {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%s is not under %s", dir, root)
	}
	cur := resolvedRoot
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			var mkErr error
			if i == len(parts)-1 {
				mkErr = createPrivateDir(cur)
			} else {
				mkErr = os.Mkdir(cur, 0o700)
			}
			if mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
				return mkErr
			}
			info, err = os.Lstat(cur)
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("%s is a symlink or not a directory", cur)
		}
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if resolvedDir != filepath.Join(resolvedRoot, rel) {
		return fmt.Errorf("%s resolves outside %s", dir, filepath.Join(resolvedRoot, rel))
	}
	return verifyPrivateDir(dir)
}

// pruneSpillDir removes spills older than spillRetention and all but the
// newest spillKeep, touching only files this command names, so the directory
// never grows without bound.
func pruneSpillDir(dir string, now time.Time, current string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type spill struct {
		path string
		mod  time.Time
	}
	var kept []spill
	for _, entry := range entries {
		name := entry.Name()
		isSpill, isTemp := spillFileName.MatchString(name), spillTempName.MatchString(name)
		if name == current || !entry.Type().IsRegular() || !isSpill && !isTemp {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, name)
		if now.Sub(info.ModTime()) > spillRetention {
			os.Remove(path)
		} else if isSpill {
			kept = append(kept, spill{path, info.ModTime()})
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].mod.After(kept[j].mod) })
	for i := spillKeep - 1; i < len(kept); i++ {
		os.Remove(kept[i].path)
	}
}
