package identifierreconcile

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

func gitRenameDetectionSkipped(stderr []byte) bool {
	message := strings.ToLower(string(stderr))
	return strings.Contains(message, "rename detection was skipped") ||
		(strings.Contains(message, "renamelimit") && strings.Contains(message, "rename"))
}

type gitHistoryEvent struct {
	oid     string
	author  int64
	parents []string
	path    string
	status  byte
	blob    []byte
}

func parseGitHistory(output []byte, currentPath string, maxRecords int) ([]gitHistoryEvent, error) {
	chunks := bytes.Split(output, []byte{0x1e})
	if len(chunks)-1 > maxRecords {
		return nil, fmt.Errorf("git history limit reached")
	}
	events := make([]gitHistoryEvent, 0, len(chunks)-1)
	activePath := currentPath
	birthSeen := false
	for _, chunk := range chunks[1:] {
		fields := bytes.SplitN(chunk, []byte{0}, 4)
		if len(fields) != 4 {
			return nil, fmt.Errorf("git history record malformed")
		}
		oid := strings.TrimSpace(string(fields[0]))
		if !isFullGitOID(oid) {
			return nil, fmt.Errorf("git history OID malformed")
		}
		author, err := strconv.ParseInt(strings.TrimSpace(string(fields[1])), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("git history author date malformed")
		}
		parents := strings.Fields(strings.TrimSpace(string(fields[2])))
		if len(parents) > 1 {
			return nil, fmt.Errorf("git introduction history ambiguous at merge")
		}
		for _, parent := range parents {
			if !isFullGitOID(parent) {
				return nil, fmt.Errorf("git history parent OID malformed")
			}
		}
		tokens := nonEmptyNULTokens(bytes.TrimLeft(fields[3], "\x00\r\n"))
		if len(tokens) < 2 {
			return nil, fmt.Errorf("git history path record malformed")
		}
		statusText := string(tokens[0])
		status := statusText[0]
		eventPath := activePath
		switch status {
		case 'A', 'M':
			if len(statusText) != 1 || len(tokens) != 2 {
				return nil, fmt.Errorf("git history path record malformed")
			}
			if string(tokens[1]) != activePath {
				continue
			}
		case 'R':
			if len(tokens) != 3 || string(tokens[2]) != activePath {
				return nil, fmt.Errorf("git rename history ambiguous")
			}
			eventPath = string(tokens[2])
			activePath = string(tokens[1])
		case 'C':
			if len(tokens) != 3 || string(tokens[2]) != activePath {
				return nil, fmt.Errorf("git copy history ambiguous")
			}
			status = 'A'
		default:
			return nil, fmt.Errorf("git history status %q unsupported", statusText)
		}
		if birthSeen {
			return nil, fmt.Errorf("git introduction history has multiple path lineages")
		}
		birthSeen = status == 'A'
		events = append(events, gitHistoryEvent{oid: oid, author: author, parents: parents, path: eventPath, status: status})
	}
	return events, nil
}

func gitBlobBatchInput(events []gitHistoryEvent) []byte {
	var stdin bytes.Buffer
	for _, event := range events {
		stdin.WriteString(event.oid)
		stdin.WriteByte(':')
		stdin.WriteString(event.path)
		stdin.WriteByte('\n')
	}
	return stdin.Bytes()
}

func parseGitBlobBatch(output []byte, requestCount, maxBlobBytes int) ([][]byte, error) {
	reader := bufio.NewReader(bytes.NewReader(output))
	blobs := make([][]byte, 0, requestCount)
	for range requestCount {
		header, err := reader.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git blob batch header incomplete")
		}
		parts := strings.Fields(strings.TrimSpace(header))
		if len(parts) == 2 && parts[1] == "missing" {
			return nil, fmt.Errorf("git blob history missing")
		}
		if len(parts) != 3 || parts[1] != "blob" {
			return nil, fmt.Errorf("git blob batch header malformed")
		}
		size, err := strconv.Atoi(parts[2])
		if err != nil || size < 0 || size > maxBlobBytes {
			return nil, fmt.Errorf("git history blob exceeds limit or has invalid size")
		}
		blob := make([]byte, size)
		if _, err := io.ReadFull(reader, blob); err != nil {
			return nil, fmt.Errorf("git history blob incomplete")
		}
		if delimiter, err := reader.ReadByte(); err != nil || delimiter != '\n' {
			return nil, fmt.Errorf("git blob batch delimiter malformed")
		}
		blobs = append(blobs, blob)
	}
	return blobs, nil
}

func validateGitBlobBatchSizes(output []byte, requestCount, maxBlobBytes, maxBatchBytes int) error {
	lines := bytes.Split(bytes.TrimSpace(output), []byte{'\n'})
	if len(lines) != requestCount {
		return fmt.Errorf("git blob size inventory incomplete")
	}
	total := int64(0)
	for _, line := range lines {
		parts := strings.Fields(string(line))
		if len(parts) == 2 && parts[1] == "missing" {
			return fmt.Errorf("git blob history missing")
		}
		if len(parts) != 3 || parts[1] != "blob" {
			return fmt.Errorf("git blob size inventory malformed")
		}
		size, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || size < 0 || size > int64(maxBlobBytes) {
			return fmt.Errorf("git history blob exceeds limit or has invalid size")
		}
		total += size
		if total > int64(maxBatchBytes) {
			return fmt.Errorf("git history blob batch exceeds limit")
		}
	}
	return nil
}

func pathRelativeToRoot(targetRoot, sourceRoot, sourcePath string) (string, error) {
	sourcePaths, err := paths.NewVaultPaths(sourceRoot)
	if err != nil {
		return "", err
	}
	rel, err := sourcePaths.RelStrict(sourcePath)
	if err != nil {
		return "", err
	}
	abs, err := sourcePaths.Abs(rel)
	if err != nil {
		return "", err
	}
	targetPaths, err := paths.NewVaultPaths(targetRoot)
	if err != nil {
		return "", err
	}
	targetRel, err := targetPaths.RelStrict(abs.String())
	if err != nil {
		return "", fmt.Errorf("path outside target root: %w", err)
	}
	return targetRel.String(), nil
}

func parseTrackedRegularFiles(output []byte) map[string]bool {
	tracked := make(map[string]bool)
	for _, record := range bytes.Split(output, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		parts := bytes.SplitN(record, []byte{'\t'}, 2)
		if len(parts) != 2 {
			continue
		}
		metadata := strings.Fields(string(parts[0]))
		if len(metadata) != 3 || (metadata[0] != "100644" && metadata[0] != "100755") || metadata[2] != "0" {
			continue
		}
		tracked[string(parts[1])] = true
	}
	return tracked
}

func nonEmptyNULTokens(value []byte) [][]byte {
	raw := bytes.Split(value, []byte{0})
	out := make([][]byte, 0, len(raw))
	for _, token := range raw {
		token = bytes.Trim(token, "\r\n")
		if len(token) > 0 {
			out = append(out, token)
		}
	}
	return out
}

func markClaimsIncomplete(target map[string]ProvenanceEvidence, claims []Claim, reason string) {
	for _, claim := range claims {
		target[claim.ID()] = ProvenanceEvidence{Reason: reason}
	}
}
