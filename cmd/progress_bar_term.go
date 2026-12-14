package cmd

import (
	"io"
	"os"

	"golang.org/x/term"
)

func isTerminalWriter(w io.Writer) bool {
	if hint, ok := w.(terminalHint); ok {
		return hint.IsTerminal()
	}
	if f, ok := w.(*os.File); ok {
		return term.IsTerminal(int(f.Fd()))
	}
	if fd, ok := w.(interface{ Fd() uintptr }); ok {
		return term.IsTerminal(int(fd.Fd()))
	}
	return false
}

func terminalWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok {
		if width, _, err := term.GetSize(int(f.Fd())); err == nil {
			return width
		}
	}
	if fd, ok := w.(interface{ Fd() uintptr }); ok {
		if width, _, err := term.GetSize(int(fd.Fd())); err == nil {
			return width
		}
	}
	return 0
}
