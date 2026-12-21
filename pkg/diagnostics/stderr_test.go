package diagnostics

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetStderrRestoresConsoleDestination(t *testing.T) {
	var original, capture bytes.Buffer
	recorder, err := Open(t.TempDir(), Options{Disabled: true, Stderr: &original})
	require.NoError(t, err)
	defer recorder.Close()
	restore := recorder.SetStderr(&capture)
	recorder.Event(context.Background(), slog.LevelWarn, "runtime", "captured", "")
	restore()
	restore()
	recorder.Event(context.Background(), slog.LevelWarn, "runtime", "restored", "")
	require.Contains(t, capture.String(), "captured")
	require.NotContains(t, capture.String(), "restored")
	require.Contains(t, original.String(), "restored")
	require.NotContains(t, original.String(), "captured")
}

func TestWrapStderrRestoresConsoleDestination(t *testing.T) {
	t.Parallel()

	var original, capture bytes.Buffer
	recorder, err := Open(t.TempDir(), Options{Disabled: true, Stderr: &original})
	require.NoError(t, err)
	defer recorder.Close()
	restore := recorder.WrapStderr(func(out io.Writer) io.Writer {
		return io.MultiWriter(out, &capture)
	})
	recorder.Event(t.Context(), slog.LevelWarn, "runtime", "wrapped", "")
	restore()
	recorder.Event(t.Context(), slog.LevelWarn, "runtime", "restored", "")
	var next bytes.Buffer
	defer recorder.SetStderr(&next)()
	restore()
	recorder.Event(t.Context(), slog.LevelError, "runtime", "next", "")

	require.Equal(t, "WARN [runtime] wrapped: \nWARN [runtime] restored: \n", original.String())
	require.Equal(t, "WARN [runtime] wrapped: \n", capture.String())
	require.Equal(t, "ERROR [runtime] next: \n", next.String())
}

func TestWrapStderrSkipsDiscard(t *testing.T) {
	t.Parallel()

	recorder, err := Open(t.TempDir(), Options{Disabled: true, Stderr: io.Discard})
	require.NoError(t, err)
	defer recorder.Close()
	defer recorder.WrapStderr(func(io.Writer) io.Writer {
		t.Fatal("discarded stderr should never be wrapped")
		return nil
	})()
	recorder.Event(t.Context(), slog.LevelWarn, "runtime", "discarded", "")
}
