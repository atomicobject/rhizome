package harnesstest

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// CaptureFrame records one line sent to or received from a live CLI.
type CaptureFrame struct {
	Send json.RawMessage `json:"send"`
	Recv json.RawMessage `json:"recv"`
}

func ReadCapture(t testing.TB, path string) []CaptureFrame {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var frames []CaptureFrame
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var frame CaptureFrame
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		frames = append(frames, frame)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return frames
}
