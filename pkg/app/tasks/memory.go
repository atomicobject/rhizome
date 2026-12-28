package tasks

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/pkg/fileio"
)

const (
	handoffFile = "handoff.md"
	maxHandoff  = 8 << 10
	handoffCut  = "\n\n[Rhizome cut this handoff note at 8 KB. Keep it shorter.]\n"
)

func handoffPath(loc Locations) string { return filepath.Join(loc.DataDir, handoffFile) }

// writeMemory tells the agent about a `memory: true` task's handoff note
// (SPEC-0127 US14).
func writeMemory(b *strings.Builder, def Definition, loc Locations) {
	if !def.Memory {
		return
	}
	// Agents that knew only the cap rewrote a nearly full note, then shaved it
	// in many small edits.
	read, size := "There is none yet.", ""
	if info, err := os.Lstat(handoffPath(loc)); err == nil && info.Mode().IsRegular() {
		read, size = "Read it first.", fmt.Sprintf(" It is %.1f KB now.", float64(info.Size())/(1<<10))
	}
	fmt.Fprintf(b, "This task keeps a handoff note between runs at %s ($RZM_TASK_DATA_DIR/%s). %s Rewrite it last, before your final message, with what the next run needs to know: what you did, what is left, and anything to watch. Aim for about 6 KB and drop finished items first, because Rhizome cuts anything over 8 KB.%s\n\n", handoffPath(loc), handoffFile, read, size)
}

// previousRun says when and how the task's latest run ended, so a run does not
// have to look for it in `rzm tasks status`.
func previousRun(st State, task string) string {
	last, ok := st.LastRun(task)
	if !ok {
		return "This is the task's first run on this computer."
	}
	how := last.Outcome
	switch how {
	case OutcomeReady:
		how = "finished, with changes for the person to review"
	case OutcomeLanded:
		how = strings.TrimSpace("landed " + short(last.Landed))
	case OutcomeFailed, OutcomeSkipped, OutcomeStopped, OutcomeInterrupted:
		if reason := firstLine(last.Message); reason != "" {
			how += ": " + truncate(reason, 300)
		}
	}
	return fmt.Sprintf("The previous run ended %s: %s", last.At.Local().Format("2006-01-02 15:04 MST"), how)
}

// trimHandoff cuts a handoff note longer than the cap to its head plus a
// marker, at most maxHandoff bytes in all, ending on a whole line when one
// ends in the second half. Only a regular file in the real data folder is
// trimmed; a symlink, FIFO, or device is left alone. It reads at most one
// byte past the cap and replaces the note through a temporary file, so it
// never writes through a link.
func trimHandoff(path string) error {
	f, err := openRegular(path, os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxHandoff+1))
	_ = f.Close()
	if err != nil || len(data) <= maxHandoff {
		return err
	}
	head := data[:maxHandoff-len(handoffCut)]
	if i := bytes.LastIndexByte(head, '\n'); i >= len(head)/2 {
		head = head[:i]
	}
	// Drop a rune the cut split.
	for len(head) > 0 {
		if r, size := utf8.DecodeLastRune(head); r != utf8.RuneError || size > 1 {
			break
		}
		head = head[:len(head)-1]
	}
	return fileio.WriteFileAtomic(path, append(bytes.TrimRight(head, "\n"), handoffCut...), 0o600)
}
