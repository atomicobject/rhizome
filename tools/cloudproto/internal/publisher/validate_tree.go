package publisher

import (
	"bytes"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Keep the publisher independent of the Git parser. The contract test checks
// these non-hidden directories against Rhizome's defaults.
var infrastructureDirs = map[string]struct{}{
	"node_modules": {}, "vendor": {}, "dist": {}, "build": {}, "out": {},
	"tmp": {}, "temp": {}, "venv": {}, "__pycache__": {}, "coverage": {},
	"target": {}, "bin": {},
}

// Codepoints stripped by HFS+ / APFS or NTFS path matching in Git dotgit checks.
var ignorableCodepoints = map[rune]struct{}{
	0x00AD: {}, 0x034F: {}, 0x061C: {}, 0x115F: {}, 0x1160: {},
	0x17B4: {}, 0x17B5: {}, 0x180E: {}, 0x200C: {}, 0x200D: {},
	0x200E: {}, 0x200F: {}, 0x202A: {}, 0x202B: {}, 0x202C: {},
	0x202D: {}, 0x202E: {}, 0x2060: {}, 0x206A: {}, 0x206B: {},
	0x206C: {}, 0x206D: {}, 0x206E: {}, 0x206F: {}, 0x3164: {},
	0xFEFF: {}, 0xFFA0: {},
}

type TreeEntry struct {
	Mode string
	OID  string
	Size int64
	Path string
}

func (e TreeEntry) IsProjectedNote() bool {
	if e.Mode != "100644" || !strings.HasSuffix(e.Path, ".md") {
		return false
	}
	if path.Base(e.Path) == "CONTEXT.md" {
		return false
	}
	for _, seg := range strings.Split(e.Path, "/") {
		if strings.HasPrefix(seg, ".") {
			return false
		}
		if _, skip := infrastructureDirs[seg]; skip {
			return false
		}
	}
	return true
}

func (e TreeEntry) ProjectionPath() string {
	return "notes/" + e.Path
}

func isLowerHex(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func validateCommitOID(oid string) (string, error) {
	if isLowerHex(oid, 40) || isLowerHex(oid, 64) {
		return oid, nil
	}
	return "", fmt.Errorf("%w: invalid Git object ID: %q", ErrInvalidInput, oid)
}

func isValidSHA256Hex(value string) bool { return isLowerHex(value, 64) }
func isValidNoteIDHex(value string) bool { return isLowerHex(value, 32) }

func validateVaultLabel(value string) error {
	if len(value) == 0 || len(value) > 64 || value == "." || value == ".." {
		return fmt.Errorf("%w: invalid vault: %q", ErrInvalidInput, value)
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '-' && c != '_' && c != '.' {
			return fmt.Errorf("%w: invalid vault: %q", ErrInvalidInput, value)
		}
	}
	return nil
}

func validateBranchName(branch string) error {
	if branch == "" {
		return fmt.Errorf("%w: branch name must be non-empty", ErrInvalidInput)
	}
	if !utf8.ValidString(branch) || len(branch) > 255 {
		return fmt.Errorf("%w: invalid branch name length", ErrInvalidInput)
	}
	for _, prefix := range []string{"-", "/", ".", "refs/"} {
		if strings.HasPrefix(branch, prefix) {
			return fmt.Errorf("%w: unsafe branch name: %q", ErrInvalidInput, branch)
		}
	}
	for _, suffix := range []string{"/", ".", ".lock"} {
		if strings.HasSuffix(branch, suffix) {
			return fmt.Errorf("%w: unsafe branch name: %q", ErrInvalidInput, branch)
		}
	}
	for _, bad := range []string{"..", "//", "@{", "\\", "~", "^", ":", "?", "*", "["} {
		if strings.Contains(branch, bad) {
			return fmt.Errorf("%w: unsafe branch name: %q", ErrInvalidInput, branch)
		}
	}
	for _, r := range branch {
		if r <= 0x20 || r == 0x7F {
			return fmt.Errorf("%w: control or whitespace character in branch name", ErrInvalidInput)
		}
	}
	for _, seg := range strings.Split(branch, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".lock") {
			return fmt.Errorf("%w: unsafe branch segment in: %q", ErrInvalidInput, branch)
		}
	}
	return nil
}

func isDotGitComponent(segment string) bool {
	var b strings.Builder
	b.Grow(len(segment))
	for _, r := range segment {
		if _, skip := ignorableCodepoints[r]; !skip {
			b.WriteRune(r)
		}
	}
	trimmed := strings.TrimRight(b.String(), ". ")
	folded := cases.Fold().String(trimmed)
	return folded == ".git" || folded == "git~1" ||
		strings.HasPrefix(folded, ".git:") || strings.HasPrefix(folded, "git~1:")
}

func validateTreePath(pathBytes []byte, limits TreeLimits) (string, []string, error) {
	if len(pathBytes) == 0 || len(pathBytes) > limits.MaxPathBytes {
		return "", nil, fmt.Errorf("%w: unsafe path length: %d bytes", ErrUnsafeTree, len(pathBytes))
	}
	if !utf8.Valid(pathBytes) {
		return "", nil, fmt.Errorf("%w: non-UTF-8 path in tree", ErrUnsafeTree)
	}
	pathStr := string(pathBytes)
	if strings.HasPrefix(pathStr, "/") || strings.HasSuffix(pathStr, "/") ||
		strings.Contains(pathStr, "//") || strings.Contains(pathStr, "\\") {
		return "", nil, fmt.Errorf("%w: unsafe path syntax: %q", ErrUnsafeTree, pathStr)
	}
	for _, r := range pathStr {
		if r < 0x20 || r == 0x7F {
			return "", nil, fmt.Errorf("%w: control character in tree path", ErrUnsafeTree)
		}
	}
	parts := strings.Split(pathStr, "/")
	if len(parts) > limits.MaxPathDepth {
		return "", nil, fmt.Errorf("%w: path depth exceeds limit (%d)", ErrUnsafeTree, limits.MaxPathDepth)
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", nil, fmt.Errorf("%w: unsafe path traversal segment", ErrUnsafeTree)
		}
		if isDotGitComponent(seg) {
			return "", nil, fmt.Errorf("%w: reserved .git path segment rejected", ErrUnsafeTree)
		}
	}
	return pathStr, parts, nil
}

func validateTreeEntries(raw []byte, limits TreeLimits) ([]TreeEntry, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	records := bytes.Split(raw, []byte{0})
	if len(records) > 0 && len(records[len(records)-1]) == 0 {
		records = records[:len(records)-1]
	}

	folder := cases.Fold()
	entries := make([]TreeEntry, 0, len(records))
	seenFiles := make(map[string]string, len(records))
	seenDirs := make(map[string]string)
	var totalBytes int64
	noteCount := 0

	for _, rec := range records {
		if len(entries) >= limits.MaxTreeEntries {
			return nil, fmt.Errorf("%w: tree entry count exceeds limit (%d)", ErrUnsafeTree, limits.MaxTreeEntries)
		}
		metaBytes, pathBytes, ok := bytes.Cut(rec, []byte{'\t'})
		if !ok {
			return nil, fmt.Errorf("%w: malformed ls-tree record", ErrUnsafeTree)
		}
		for _, b := range metaBytes {
			if b >= 0x80 {
				return nil, fmt.Errorf("%w: non-ASCII metadata in ls-tree", ErrUnsafeTree)
			}
		}
		fields := strings.Fields(string(metaBytes))
		if len(fields) != 4 {
			return nil, fmt.Errorf("%w: unexpected ls-tree metadata", ErrUnsafeTree)
		}
		mode, objType, oid, sizeStr := fields[0], fields[1], fields[2], fields[3]

		pathStr, parts, err := validateTreePath(pathBytes, limits)
		if err != nil {
			return nil, err
		}
		if mode == "120000" {
			return nil, fmt.Errorf("%w: symlink not permitted in tree: %s", ErrUnsafeTree, pathStr)
		}
		if mode == "160000" || objType == "commit" {
			return nil, fmt.Errorf("%w: submodule not permitted in tree: %s", ErrUnsafeTree, pathStr)
		}
		if objType != "blob" || (mode != "100644" && mode != "100755") {
			return nil, fmt.Errorf("%w: unsupported tree entry %s %s: %s", ErrUnsafeTree, mode, objType, pathStr)
		}
		if _, err := validateCommitOID(oid); err != nil {
			return nil, fmt.Errorf("%w: invalid blob OID in tree", ErrUnsafeTree)
		}
		size, err := strconv.ParseInt(sizeStr, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid blob size for %s", ErrUnsafeTree, pathStr)
		}
		if size < 0 || size > limits.MaxBlobBytes {
			return nil, fmt.Errorf("%w: blob size %d exceeds limit (%d): %s", ErrUnsafeTree, size, limits.MaxBlobBytes, pathStr)
		}
		totalBytes += size
		if totalBytes > limits.MaxTreeBytes {
			return nil, fmt.Errorf("%w: total tree size exceeds limit (%d bytes)", ErrUnsafeTree, limits.MaxTreeBytes)
		}

		normParts := make([]string, len(parts))
		for i, seg := range parts {
			normParts[i] = folder.String(norm.NFC.String(seg))
		}
		normFile := strings.Join(normParts, "/")
		if prev, dup := seenFiles[normFile]; dup {
			return nil, fmt.Errorf("%w: case or Unicode name collision: %q vs %q", ErrUnsafeTree, prev, pathStr)
		}
		if prevDir, dup := seenDirs[normFile]; dup {
			return nil, fmt.Errorf("%w: file/directory name collision: %q vs %q", ErrUnsafeTree, pathStr, prevDir)
		}
		for depth := 1; depth < len(parts); depth++ {
			normDir := strings.Join(normParts[:depth], "/")
			rawDir := strings.Join(parts[:depth], "/")
			if prevFile, dup := seenFiles[normDir]; dup {
				return nil, fmt.Errorf("%w: directory/file name collision: %q vs %q", ErrUnsafeTree, rawDir, prevFile)
			}
			if prevDir, dup := seenDirs[normDir]; dup && prevDir != rawDir {
				return nil, fmt.Errorf("%w: directory case or Unicode collision: %q vs %q", ErrUnsafeTree, prevDir, rawDir)
			}
			seenDirs[normDir] = rawDir
		}
		seenFiles[normFile] = pathStr

		entry := TreeEntry{Mode: mode, OID: oid, Size: size, Path: pathStr}
		if entry.IsProjectedNote() {
			if len(entry.ProjectionPath()) > limits.MaxPathBytes {
				return nil, fmt.Errorf("%w: projected note path exceeds %d bytes", ErrUnsafeTree, limits.MaxPathBytes)
			}
			if size > limits.MaxNoteBytes {
				return nil, fmt.Errorf("%w: note size %d exceeds limit (%d): %s", ErrUnsafeTree, size, limits.MaxNoteBytes, pathStr)
			}
			noteCount++
			if noteCount > limits.MaxNoteCount {
				return nil, fmt.Errorf("%w: projected note count exceeds limit (%d)", ErrUnsafeTree, limits.MaxNoteCount)
			}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func validatePublishedManifest(manifest []hosted.Entry) (map[string]hosted.Entry, error) {
	parsed := make(map[string]hosted.Entry, len(manifest))
	seenLower := make(map[string]struct{}, len(manifest))
	seenIDs := make(map[string]struct{}, len(manifest))
	for _, row := range manifest {
		if err := validateManifestNotePath(row.Path); err != nil {
			return nil, err
		}
		if !isValidSHA256Hex(row.SHA256) {
			return nil, fmt.Errorf("%w: invalid sha256 in published manifest for %q", ErrInvalidInput, row.Path)
		}
		if !isValidNoteIDHex(row.ID) {
			return nil, fmt.Errorf("%w: invalid note id in published manifest for %q", ErrInvalidInput, row.Path)
		}
		lower := strings.ToLower(row.Path)
		if _, dup := seenLower[lower]; dup {
			return nil, fmt.Errorf("%w: duplicate path in published manifest: %q", ErrInvalidInput, row.Path)
		}
		if _, dup := seenIDs[row.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate note id in published manifest", ErrInvalidInput)
		}
		seenLower[lower] = struct{}{}
		seenIDs[row.ID] = struct{}{}
		parsed[row.Path] = row
	}
	return parsed, nil
}

func validateManifestNotePath(p string) error {
	if !strings.HasPrefix(p, "notes/") || !strings.HasSuffix(p, ".md") {
		return fmt.Errorf("%w: invalid published manifest note path: %q", ErrInvalidInput, p)
	}
	rel := strings.TrimPrefix(p, "notes/")
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasSuffix(rel, "/") ||
		strings.Contains(rel, "//") || strings.Contains(rel, "\\") {
		return fmt.Errorf("%w: invalid published manifest note path: %q", ErrInvalidInput, p)
	}
	for _, r := range rel {
		if r < 0x20 || r == 0x7F {
			return fmt.Errorf("%w: control character in published manifest path", ErrInvalidInput)
		}
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") || isDotGitComponent(seg) {
			return fmt.Errorf("%w: unsafe segment in published manifest path: %q", ErrInvalidInput, p)
		}
	}
	return nil
}
