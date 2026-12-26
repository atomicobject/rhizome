package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentcode"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

var spillTestNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

var spillDefaults = agentCodeOutputOptions{MaxStdoutBytes: defaultMaxStdoutBytes}

func spillTestResult(t *testing.T, value any) agentcode.ExecuteResult {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return agentcode.ExecuteResult{OK: true, Result: raw}
}

func bigSpillValue() map[string]any {
	files := []any{
		map[string]any{"path": "notes/a.md", "content": strings.Repeat("alpha ", 1500)},
		map[string]any{"path": "notes/b.md", "contentOmittedReason": "budget"},
		map[string]any{"path": "notes/c.md", "content": "short", "contentTruncated": true},
	}
	return map[string]any{
		"counts":   map[string]any{"matches": 3},
		"warnings": []any{"lexical fallback"},
		"files":    map[string]any{"ok": true, "payload": map[string]any{"files": files, "remaining": 4}},
		"title":    strings.Repeat("t", 500),
	}
}

// isolateTempDir points fallback spill locations at a fresh directory.
func isolateTempDir(t *testing.T) string {
	dir := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP", "LOCALAPPDATA"} {
		t.Setenv(name, dir)
	}
	return dir
}

func requirePrivateFile(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func decodeSpillEnvelope(t *testing.T, stdout []byte) agentCodeSpillEnvelope {
	t.Helper()
	require.LessOrEqual(t, len(stdout), maxSpillEnvelopeBytes, string(stdout))
	var envelope agentCodeSpillEnvelope
	require.NoError(t, json.Unmarshal(stdout, &envelope), string(stdout))
	require.True(t, envelope.Spilled)
	require.Equal(t, spillHint, envelope.Hint)
	require.Contains(t, envelope.Hint, "jq '.result'")
	require.NotContains(t, envelope.Hint, "outputBytes bytes")
	require.NotContains(t, envelope.Hint, "outputLines lines")
	return envelope
}

func spill(t *testing.T, result agentcode.ExecuteResult, vault string, options agentCodeOutputOptions) agentCodeSpillEnvelope {
	t.Helper()
	var stdout bytes.Buffer
	require.NoError(t, writeAgentCodeResult(&stdout, result, vault, options, spillTestNow))
	return decodeSpillEnvelope(t, stdout.Bytes())
}

func TestAgentCodeSpillKeepsSmallResultsInline(t *testing.T) {
	result := spillTestResult(t, map[string]any{"answer": 42})
	var stdout bytes.Buffer
	require.NoError(t, writeAgentCodeResult(&stdout, result, t.TempDir(), spillDefaults, spillTestNow))
	want, err := json.Marshal(result)
	require.NoError(t, err)
	require.Equal(t, string(want)+"\n", stdout.String())
}

func TestAgentCodeSpillWritesLargeResultsToVaultState(t *testing.T) {
	vault := t.TempDir()
	result := spillTestResult(t, bigSpillValue())
	result.Diagnostics = []string{"console line"}
	envelope := spill(t, result, vault, spillDefaults)

	require.True(t, envelope.OK)
	require.Equal(t, filepath.Join(vault, ".rhizome", "state", "code-execute"), filepath.Dir(envelope.OutputFile))
	require.Regexp(t, spillFileName, filepath.Base(envelope.OutputFile))
	requirePrivateFile(t, envelope.OutputFile)
	data, err := os.ReadFile(envelope.OutputFile)
	require.NoError(t, err)
	var spilled struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Diagnostics []string        `json:"diagnostics"`
	}
	require.NoError(t, json.Unmarshal(data, &spilled))
	require.True(t, spilled.OK)
	require.JSONEq(t, string(result.Result), string(spilled.Result))
	require.Equal(t, []string{"console line"}, spilled.Diagnostics)
	require.Equal(t, len(data), envelope.OutputBytes)
	require.Equal(t, bytes.Count(data, []byte("\n")), envelope.OutputLines)
	require.Equal(t, []string{"console line"}, envelope.Diagnostics)
	require.Nil(t, envelope.MayHaveExecuted)

	require.Equal(t, []any{"lexical fallback"}, envelope.Preserved["warnings"])
	omissions := envelope.Preserved["fileOmissions"].(map[string]any)
	require.EqualValues(t, 3, omissions["count"])
	require.Equal(t, false, omissions["sampleTruncated"])
	encoded, err := json.Marshal(omissions["items"])
	require.NoError(t, err)
	for _, want := range []string{`"contentOmittedReason":"budget"`, `"path":"notes/b.md"`, `"contentTruncated":true`, `"remaining":4`} {
		require.Contains(t, string(encoded), want)
	}
	title := envelope.Summary.(map[string]any)["fields"].(map[string]any)["title"].(string)
	require.LessOrEqual(t, jsonStringBytes(title), 120)
}

func TestAgentCodeSpillCanBeDisabled(t *testing.T) {
	result := spillTestResult(t, bigSpillValue())
	want, err := json.Marshal(result)
	require.NoError(t, err)
	for name, options := range map[string]agentCodeOutputOptions{
		"inline": {MaxStdoutBytes: defaultMaxStdoutBytes, Inline: true},
		"zero":   {MaxStdoutBytes: 0},
	} {
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			var stdout bytes.Buffer
			require.NoError(t, writeAgentCodeResult(&stdout, result, vault, options, spillTestNow))
			require.Equal(t, string(want)+"\n", stdout.String())
			require.NoDirExists(t, filepath.Join(vault, ".rhizome", "state", "code-execute"))
		})
	}
}

func TestAgentCodeSpillExplicitOutputFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.json")
	require.NoError(t, os.WriteFile(path, []byte("stale"), 0o644))
	envelope := spill(t, spillTestResult(t, map[string]any{"answer": 42}), t.TempDir(), agentCodeOutputOptions{MaxStdoutBytes: defaultMaxStdoutBytes, OutputFile: path})
	require.Equal(t, path, envelope.OutputFile)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var spilled struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	require.NoError(t, json.Unmarshal(data, &spilled))
	require.True(t, spilled.OK)
	require.EqualValues(t, 42, spilled.Result["answer"])
	requirePrivateFile(t, path)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "no temp file is left behind")

	getwd := func() (string, error) { return dir, nil }
	relative := agentCodeOutputOptions{OutputFile: "rel.json"}
	require.NoError(t, relative.prepare(getwd))
	require.Equal(t, filepath.Join(dir, "rel.json"), relative.OutputFile)
	for options, want := range map[*agentCodeOutputOptions]string{
		{Inline: true, OutputFile: path}: "only one of",
		{MaxStdoutBytes: -1}:             "zero or positive",
		{OutputFile: filepath.Join(dir, strings.Repeat("p", 4000)+".json")}: "too long",
	} {
		require.ErrorContains(t, options.prepare(getwd), want)
	}
}

func TestAgentCodeSpillEnvelopeStaysBounded(t *testing.T) {
	value := map[string]any{}
	for i := range 200 {
		value[fmt.Sprintf("field%03d", i)+strings.Repeat("k", 300)] = strings.Repeat("<&>", 500)
	}
	value["warnings"] = []any{strings.Repeat("w", 20000)}
	value["errors"] = []any{strings.Repeat("e", 20000)}
	result := spillTestResult(t, value)
	result.OK = false
	result.Error = &agentcode.ExecuteError{Code: strings.Repeat("c", 8000), Message: strings.Repeat("m", 5000), Details: map[string]any{"mayHaveExecuted": true, "blob": strings.Repeat("d", 9000)}}
	result.Diagnostics = []string{strings.Repeat("d", 5000), strings.Repeat("d", 5000), strings.Repeat("d", 5000)}
	envelope := spill(t, result, t.TempDir(), spillDefaults)
	require.False(t, envelope.OK)
	require.LessOrEqual(t, jsonStringBytes(envelope.Error["code"].(string)), 64)
	require.True(t, *envelope.MayHaveExecuted)

	// An output path full of characters JSON would HTML-escape still fits.
	dir := t.TempDir()
	for range 3 {
		dir = filepath.Join(dir, strings.Repeat("&", 250))
	}
	require.NoError(t, os.MkdirAll(dir, 0o700))
	options := agentCodeOutputOptions{OutputFile: filepath.Join(dir, "out.json")}
	require.NoError(t, options.prepare(os.Getwd))
	envelope = spill(t, result, t.TempDir(), options)
	require.Equal(t, options.OutputFile, envelope.OutputFile)

	_, err := buildSpillEnvelope(result, strings.Repeat("/p", 2100), []byte("{}\n"))
	require.ErrorIs(t, err, errEnvelopeLarge)
}

func TestAgentCodeSpillKeepsFailureEvidence(t *testing.T) {
	result := agentcode.ExecuteResult{
		Result:      json.RawMessage("null"),
		Error:       &agentcode.ExecuteError{Code: "deadline_exceeded", Message: "call deadline exceeded", Details: map[string]any{"mayHaveExecuted": true, "operation": "files"}},
		Diagnostics: []string{"started write"},
		Timing:      agentcode.ExecuteTiming{Startup: 15 * time.Millisecond},
	}
	envelope := spill(t, result, t.TempDir(), agentCodeOutputOptions{MaxStdoutBytes: 10})
	require.False(t, envelope.OK)
	require.True(t, *envelope.MayHaveExecuted)
	require.Equal(t, "deadline_exceeded", envelope.Error["code"])
	require.Equal(t, map[string]any{"mayHaveExecuted": true, "operation": "files"}, envelope.Error["details"])
	data, err := os.ReadFile(envelope.OutputFile)
	require.NoError(t, err)
	var failure map[string]any
	require.NoError(t, json.Unmarshal(data, &failure))
	require.Equal(t, false, failure["ok"])
	require.Equal(t, map[string]any{"mayHaveExecuted": true, "operation": "files"}, failure["error"].(map[string]any)["details"])
	require.Equal(t, []any{"started write"}, failure["diagnostics"])
	require.EqualValues(t, 15, failure["timing"].(map[string]any)["startupMs"])

	// An unwritable --output-file reports the write failure and still prints the script's failure.
	var stdout bytes.Buffer
	missing := filepath.Join(t.TempDir(), "missing", "out.json")
	err = writeAgentCodeResult(&stdout, result, t.TempDir(), agentCodeOutputOptions{OutputFile: missing}, spillTestNow)
	require.ErrorContains(t, err, "write --output-file")
	var printed agentcode.ExecuteResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &printed), stdout.String())
	require.False(t, printed.OK)
	require.Equal(t, "deadline_exceeded", printed.Error.Code)
	require.Contains(t, printed.Diagnostics[len(printed.Diagnostics)-1], "write --output-file")
}

func TestAgentCodeSpillCountsFileOmissionsOnly(t *testing.T) {
	files := make([]any, 300)
	for i := range files {
		files[i] = map[string]any{"path": fmt.Sprintf("notes/%03d.md", i), "contentOmittedReason": "deduped"}
	}
	value := map[string]any{
		"read":   map[string]any{"files": files},
		"search": map[string]any{"hits": []any{map[string]any{"path": "a.md"}}, "remaining": 3},
		"pad":    strings.Repeat("x", 8000),
	}
	envelope := spill(t, spillTestResult(t, value), t.TempDir(), spillDefaults)
	omissions := envelope.Preserved["fileOmissions"].(map[string]any)
	require.EqualValues(t, 300, omissions["count"], "the count is the total, not the sample")
	require.Equal(t, true, omissions["sampleTruncated"])
	encoded, err := json.Marshal(omissions["items"])
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "remaining", "semantic-query pagination is not a file omission")
}

func TestAgentCodeSpillBoundsDeepResults(t *testing.T) {
	raw := strings.Repeat("[", 3200) + "1" + strings.Repeat("]", 3200)
	started := time.Now()
	envelope := spill(t, agentcode.ExecuteResult{OK: true, Result: json.RawMessage(raw)}, t.TempDir(), spillDefaults)
	require.Less(t, time.Since(started), 5*time.Second)
	require.Less(t, envelope.OutputBytes, len(raw)+200, "deep results spill compact")
	require.Equal(t, 1, envelope.OutputLines)
	at := "$"
	for range 3200 {
		at = walkPath(at, "[0]")
	}
	require.LessOrEqual(t, len(at), maxWalkPathBytes+len("…"))
}

func writeAged(t *testing.T, path string, age time.Duration) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	require.NoError(t, os.Chtimes(path, spillTestNow.Add(-age), spillTestNow.Add(-age)))
}

func spillName(i int) string {
	return fmt.Sprintf("20261207T1000%02dZ-%016x.json", i%60, i)
}

func TestAgentCodeSpillPrunesOnlyItsOwnFiles(t *testing.T) {
	vault := t.TempDir()
	dir := filepath.Join(vault, ".rhizome", "state", "code-execute")
	require.NoError(t, ensureContainedSpillDir(vault, dir))
	stale := filepath.Join(dir, spillName(999))
	writeAged(t, stale, 25*time.Hour)
	writeAged(t, filepath.Join(dir, ".tmp-123"), 25*time.Hour)
	writeAged(t, filepath.Join(dir, "report.json"), 48*time.Hour)
	for i := range spillKeep + 20 {
		writeAged(t, filepath.Join(dir, spillName(i)), time.Hour-time.Duration(i)*time.Second)
	}
	envelope := spill(t, spillTestResult(t, bigSpillValue()), vault, spillDefaults)
	require.FileExists(t, envelope.OutputFile)
	require.FileExists(t, filepath.Join(dir, "report.json"))
	require.NoFileExists(t, stale)
	require.NoFileExists(t, filepath.Join(dir, ".tmp-123"))
	require.NoFileExists(t, filepath.Join(dir, spillName(0)), "the oldest recent spill is pruned")
	require.FileExists(t, filepath.Join(dir, spillName(spillKeep+19)))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, spillKeep+1, "the newest spills plus report.json")
}

func TestAgentCodeSpillRefusesSymlinkedSpillDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	for _, link := range []string{"state", filepath.Join("state", "code-execute")} {
		t.Run(link, func(t *testing.T) {
			temp := isolateTempDir(t)
			vault, outside := t.TempDir(), t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(vault, ".rhizome", filepath.Dir(link)), 0o700))
			require.NoError(t, os.Symlink(outside, filepath.Join(vault, ".rhizome", link)))
			outsideSpills := filepath.Join(outside, "code-execute")
			if link != "state" {
				outsideSpills = outside
			}
			require.NoError(t, os.MkdirAll(outsideSpills, 0o700))
			old := filepath.Join(outsideSpills, spillName(1))
			writeAged(t, old, 48*time.Hour)

			envelope := spill(t, spillTestResult(t, bigSpillValue()), vault, spillDefaults)
			require.FileExists(t, old, "nothing outside the vault is pruned")
			resolvedTemp, err := filepath.EvalSymlinks(temp)
			require.NoError(t, err)
			resolvedFile, err := filepath.EvalSymlinks(envelope.OutputFile)
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(resolvedFile, resolvedTemp), envelope.OutputFile)
		})
	}
	// S7: symlinked state pointing to an empty outside dir or an inside note dir must not create code-execute or publish there.
	t.Run("state-symlink-does-not-mkdir-outside-or-into-notes", func(t *testing.T) {
		temp := isolateTempDir(t)
		vault, outside := t.TempDir(), t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(vault, ".rhizome"), 0o700))
		require.NoError(t, os.Symlink(outside, filepath.Join(vault, ".rhizome", "state")))
		envelope := spill(t, spillTestResult(t, bigSpillValue()), vault, spillDefaults)
		require.NoDirExists(t, filepath.Join(outside, "code-execute"), "must not create code-execute through symlinked state")
		resolvedTemp, err := filepath.EvalSymlinks(temp)
		require.NoError(t, err)
		resolvedFile, err := filepath.EvalSymlinks(envelope.OutputFile)
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(resolvedFile, resolvedTemp), envelope.OutputFile)

		notesDir := filepath.Join(vault, "notes")
		require.NoError(t, os.MkdirAll(notesDir, 0o700))
		require.NoError(t, os.Remove(filepath.Join(vault, ".rhizome", "state")))
		require.NoError(t, os.Symlink(notesDir, filepath.Join(vault, ".rhizome", "state")))
		envelope2 := spill(t, spillTestResult(t, bigSpillValue()), vault, spillDefaults)
		require.NoDirExists(t, filepath.Join(notesDir, "code-execute"), "must not publish into an in-vault note dir via symlink")
		resolvedFile2, err := filepath.EvalSymlinks(envelope2.OutputFile)
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(resolvedFile2, resolvedTemp), envelope2.OutputFile)
	})
}

func TestAgentCodeOutputFileHandlesMax255ByteBasename(t *testing.T) {
	dir := t.TempDir()
	longName := strings.Repeat("a", 250) + ".json"
	dest := filepath.Join(dir, longName)
	opts := agentCodeOutputOptions{MaxStdoutBytes: defaultMaxStdoutBytes, OutputFile: dest}
	envelope := spill(t, spillTestResult(t, map[string]any{"ok": true}), t.TempDir(), opts)
	require.Equal(t, dest, envelope.OutputFile)
	require.FileExists(t, dest)
}

func TestAgentCodeSpillFallsBackFromAnUnusableVaultPath(t *testing.T) {
	isolateTempDir(t)
	_, wantDir, ok := fallbackSpillLocation()
	require.True(t, ok)
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	vault := filepath.Join(blocker, "vault") // its state directory cannot be created
	envelope := spill(t, spillTestResult(t, bigSpillValue()), vault, spillDefaults)
	require.Equal(t, wantDir, filepath.Dir(envelope.OutputFile))
}

func TestAgentCodeSpillRejectsInsecureTempDirAndPreservesAllDiagnostics(t *testing.T) {
	// Greptile P2: successful spill with >5 diagnostics keeps every untruncated diagnostic in the spill file.
	vault := t.TempDir()
	res := spillTestResult(t, bigSpillValue())
	for i := range 6 {
		res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("warn-%d-%s", i, strings.Repeat("w", 300)))
	}
	envelope := spill(t, res, vault, spillDefaults)
	require.True(t, envelope.OK)
	data, err := os.ReadFile(envelope.OutputFile)
	require.NoError(t, err)
	var spilled struct {
		Diagnostics []string `json:"diagnostics"`
	}
	require.NoError(t, json.Unmarshal(data, &spilled))
	require.Equal(t, res.Diagnostics, spilled.Diagnostics, "all 6 full diagnostics preserved in spill file")

	// Greptile P1 (Security): pre-created world-writable fallback temp dir is rejected on Unix.
	if runtime.GOOS != "windows" {
		isolateTempDir(t)
		_, insecure, ok := fallbackSpillLocation()
		require.True(t, ok)
		require.NoError(t, os.MkdirAll(insecure, 0o777))
		require.NoError(t, os.Chmod(insecure, 0o777))
		blocker := filepath.Join(t.TempDir(), "blocker")
		require.NoError(t, os.WriteFile(blocker, nil, 0o600))
		var stdout bytes.Buffer
		require.NoError(t, writeAgentCodeResult(&stdout, spillTestResult(t, bigSpillValue()), filepath.Join(blocker, "vault"), spillDefaults, spillTestNow))
		var inline agentcode.ExecuteResult
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &inline))
		require.True(t, inline.OK)
		require.NotEmpty(t, inline.Diagnostics)
		require.Contains(t, inline.Diagnostics[len(inline.Diagnostics)-1], "insecure permissions")
		entries, err := os.ReadDir(insecure)
		require.NoError(t, err)
		require.Empty(t, entries, "nothing written into insecure fallback temp directory")
	}
}

func TestAgentCodeExecuteSpillsLargeResultsFromCLI(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js is required for JavaScript execution")
	}
	vault := setupAgentTestVault(t, map[string]string{"README.md": "# Fixture\n"})
	ctx := vaultconfig.WithEnv(context.Background(), vault.env)
	code := `return {warnings: ["partial"], text: "x".repeat(10000)};`
	stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--code", code})
	require.NoError(t, err, stderr)
	envelope := decodeSpillEnvelope(t, []byte(stdout))
	require.Contains(t, envelope.OutputFile, filepath.Join(".rhizome", "state", "code-execute"))
	require.Equal(t, []any{"partial"}, envelope.Preserved["warnings"])
	data, err := os.ReadFile(envelope.OutputFile)
	require.NoError(t, err)
	require.Contains(t, string(data), strings.Repeat("x", 10000))

	stdout, stderr, err = runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--inline", "--code", code})
	require.NoError(t, err, stderr)
	var result agentcode.ExecuteResult
	require.NoError(t, json.Unmarshal([]byte(stdout), &result))
	require.Contains(t, string(result.Result), strings.Repeat("x", 10000))
}

func TestAgentCodeSpillPreservesExplicitFileGaps(t *testing.T) {
	value := map[string]any{"payload": map[string]any{
		"unmatchedInputIndexes": []int{1, 3},
		"files": []any{map[string]any{
			"path": "a.md", "content": strings.Repeat("text", 2000), "metadataStatus": "differs_from_live",
		}},
	}}
	envelope := spill(t, spillTestResult(t, value), t.TempDir(), spillDefaults)
	omissions, err := json.Marshal(envelope.Preserved["fileOmissions"])
	require.NoError(t, err)
	require.Contains(t, string(omissions), `"unmatchedInputIndexes":[1,3]`)
	require.Contains(t, string(omissions), `"metadataStatus":"differs_from_live"`)
}

func TestRedirectedToFileTellsAUserFileFromACapturedShell(t *testing.T) {
	dir := t.TempDir()
	open := func(name string) *os.File {
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		require.NoError(t, err)
		t.Cleanup(func() { _ = file.Close() })
		return file
	}
	out := open("out.json")
	require.True(t, redirectedToFile(out, open("err.log")))
	require.False(t, redirectedToFile(out, open("out.json")), "an agent shell captures both streams in one file")
	require.False(t, redirectedToFile(&bytes.Buffer{}, out))
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	defer reader.Close()
	defer writer.Close()
	require.False(t, redirectedToFile(writer, out))
}
