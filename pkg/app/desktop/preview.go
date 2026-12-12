package desktop

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
)

// Preview bounds. The snapshot exists only in the response: nothing is
// indexed, cached, or written.
const (
	previewTimeout      = 10 * time.Second
	previewMaxEntries   = 50_000
	previewMaxNotes     = 200
	previewMaxFileBytes = 256 << 10
	previewMaxTextBytes = 6_000
	previewMaxLinks     = 12
	previewSnippetLines = 8
	previewMaxLineBytes = 160
	previewMaxBytes     = 2 << 20
)

// PreviewResult is a read-only snapshot of a trusted folder's notes and the
// local files they link to.
type PreviewResult struct {
	Root  string        `json:"root"`
	Notes []PreviewNote `json:"notes"`
	// Truncated means a limit or a read error left the scan incomplete.
	Truncated bool `json:"truncated,omitempty"`
}

type PreviewNote struct {
	// Path is relative to Root with forward slashes.
	Path  string `json:"path"`
	Title string `json:"title"`
	Text  string `json:"text"`
	// Clipped means Text is only the start of the note.
	Clipped      bool          `json:"clipped,omitempty"`
	LinksClipped bool          `json:"linksClipped,omitempty"`
	Links        []PreviewLink `json:"links,omitempty"`
}

// PreviewLink is a link from a note to another previewable file.
type PreviewLink struct {
	Path string `json:"path"`
	// Kind is note for Markdown, else code.
	Kind string `json:"kind"`
	// Line numbers the first line of Snippet.
	Line    int    `json:"line,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

// Preview reads a trusted folder's notes in this process. It runs no
// repository executable, uses no network, and writes nothing.
func (s *Service) Preview(ctx context.Context, req Request) (PreviewResult, error) {
	none := PreviewResult{Notes: []PreviewNote{}}
	info, err := s.Inspect(req.Folder)
	if err != nil {
		return none, err
	}
	if !info.Trusted {
		return none, problem("trust_required", "Trust this folder before Rhizome reads its notes.")
	}
	if info.Configured {
		return none, problem("invalid_request", "This folder is already configured for Rhizome.")
	}
	ctx, cancel := context.WithTimeout(ctx, previewTimeout)
	defer cancel()
	return scanPreview(ctx, info.Path)
}

// Root and nested ignore files need the same confinement and read limits
// as notes. Never display a result based on missing or partial rules.
type previewRules struct {
	ctx        context.Context
	root       *os.Root
	remaining  int
	unreadable string
}

func (r *previewRules) read(p string) []string {
	if r.unreadable != "" || r.ctx.Err() != nil {
		return nil
	}
	info, err := r.root.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil && info.Mode().IsRegular() && info.Size() <= int64(min(r.remaining, previewMaxFileBytes)) {
		text, clipped, ok := readText(r.root, p)
		if ok && !clipped && len(text) <= r.remaining {
			r.remaining -= len(text)
			return strings.Split(text, "\n")
		}
	}
	r.unreadable = p
	return nil
}

func scanPreview(ctx context.Context, dir string) (PreviewResult, error) {
	result := PreviewResult{Root: dir, Notes: []PreviewNote{}}
	// The root refuses any path that leaves the folder, including by symlink.
	root, err := os.OpenRoot(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return result, problem("preview_failed", "Rhizome couldn’t open this folder. Check that you can open it and try again.")
	}
	if err != nil {
		return result, problem("folder_missing", "This folder is unavailable. Restore it or choose another folder.")
	}
	defer root.Close()

	// files holds every path a note may link to: regular, visible, not ignored.
	files := map[string]struct{}{}
	var notes []string
	rules := previewRules{ctx: ctx, root: root, remaining: previewMaxBytes}
	matcher := ignore.LoadUnifiedMatcherWithReader(dir, nil, rules.read)
	entries := 0
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if p == "." {
			return err
		}
		if err != nil {
			result.Truncated = true
			return fs.SkipDir
		}
		if entries++; entries > previewMaxEntries || ctx.Err() != nil {
			result.Truncated = true
			return fs.SkipAll
		}
		skip := strings.HasPrefix(d.Name(), ".") || matcher.IsIgnoredShallow(p, d.IsDir())
		// Nested rules apply only inside their own directory. Prune that
		// subtree before reading any of its files and keep other results.
		if d.IsDir() && rules.unreadable == p+"/.gitignore" {
			rules.unreadable = ""
			result.Truncated = true
			return fs.SkipDir
		}
		if rules.unreadable != "" || ctx.Err() != nil {
			result.Truncated = true
			return fs.SkipAll
		}
		switch {
		case d.IsDir():
			if skip {
				return fs.SkipDir
			}
		case skip || !d.Type().IsRegular() || secretLike(d.Name()):
		case isNote(p):
			files[p] = struct{}{}
			notes = append(notes, p)
		default:
			files[p] = struct{}{}
		}
		return nil
	})
	if rules.unreadable != "" {
		return result, problem("preview_failed", "Rhizome couldn’t read "+rules.unreadable+". Check that it’s a regular text file within the preview size limit.")
	}
	if err != nil {
		return result, problem("preview_failed", "Rhizome couldn’t list this folder. Check that you can open it and try again.")
	}

	byName := map[string]string{}
	for _, p := range notes {
		name := strings.ToLower(strings.TrimSuffix(path.Base(p), path.Ext(p)))
		if _, taken := byName[name]; !taken {
			byName[name] = p
		}
	}
	budget := previewMaxBytes
	for _, p := range notes {
		if len(result.Notes) == previewMaxNotes || budget <= 0 || ctx.Err() != nil {
			result.Truncated = true
			break
		}
		content, clipped, ok := readText(root, p)
		if !ok {
			result.Truncated = true
			continue
		}
		frontmatter, _ := markdownsyntax.ExtractFrontmatter(content)
		_, bodyStart, _ := markdownsyntax.Frontmatter(content)
		text, cut := clip(strings.TrimSpace(content[bodyStart:]), previewMaxTextBytes)
		title, _ := clip(markdownsyntax.TitleValue(p, content, frontmatter), 256)
		note := PreviewNote{
			Path:    p,
			Title:   title,
			Text:    text,
			Clipped: clipped || cut,
		}
		budget -= len(text) + len(title)
		seen := map[string]bool{p: true}
		for _, link := range markdownsyntax.ScanStructuredLinks(content) {
			if budget <= 0 || ctx.Err() != nil {
				result.Truncated = true
				break
			}
			target, found := resolvePreviewLink(files, byName, p, link)
			if !found || seen[target] {
				continue
			}
			if len(note.Links) == previewMaxLinks {
				note.LinksClipped = true
				break
			}
			seen[target] = true
			out := PreviewLink{Path: target, Kind: "note"}
			if !isNote(target) {
				out.Kind = "code"
				source, _, ok := readText(root, target)
				if !ok {
					continue
				}
				out.Line, out.Snippet = snippet(source, link.Fragment)
				budget -= len(out.Snippet)
			}
			note.Links = append(note.Links, out)
		}
		result.Notes = append(result.Notes, note)
	}
	return result, nil
}

func isNote(p string) bool { return strings.EqualFold(path.Ext(p), ".md") }

// secretLike names files that commonly hold keys, so a note can never pull
// one into a snippet even when no ignore rule covers it.
func secretLike(name string) bool {
	name = strings.ToLower(name)
	switch path.Ext(name) {
	case ".pem", ".key", ".p12", ".pfx", ".jks", ".keystore":
		return true
	}
	return strings.Contains(name, "secret") || strings.Contains(name, "credential") || strings.HasPrefix(name, "id_rsa") || strings.HasPrefix(name, "id_ed25519")
}

// resolvePreviewLink maps an authored link to a previewable file: relative to
// the note, then to the folder, then by note name as wikilinks do.
func resolvePreviewLink(files map[string]struct{}, byName map[string]string, note string, link markdownsyntax.StructuredLink) (string, bool) {
	target := strings.TrimSpace(link.Path)
	if link.Kind == markdownsyntax.StructuredLinkMarkdown {
		target = markdownsyntax.DecodeMarkdownPath(target)
	}
	if target == "" {
		return "", false
	}
	candidates := []string{path.Join(path.Dir(note), target), path.Clean(strings.TrimPrefix(target, "/"))}
	if strings.HasPrefix(target, "/") {
		candidates = candidates[1:]
	}
	for _, candidate := range candidates {
		for _, p := range []string{candidate, candidate + ".md"} {
			if _, ok := files[p]; ok {
				return p, true
			}
		}
	}
	p, ok := byName[strings.ToLower(strings.TrimSuffix(path.Base(target), ".md"))]
	return p, ok && link.Kind == markdownsyntax.StructuredLinkWikilink
}

// readText returns the start of a regular text file. Binary files are refused.
func readText(root *os.Root, p string) (text string, clipped, ok bool) {
	file, err := root.Open(p)
	if err != nil {
		return "", false, false
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return "", false, false
	}
	data, err := io.ReadAll(io.LimitReader(file, previewMaxFileBytes+1))
	if err != nil {
		return "", false, false
	}
	text, clipped = clip(string(data), previewMaxFileBytes)
	return text, clipped, utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// clip shortens text to at most limit bytes without splitting a character.
func clip(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit], true
}

// snippet returns a few lines of source starting at a `#L<n>` fragment's
// line. Keep a requested line outside the available prefix without showing
// unrelated code from the top of the file.
func snippet(source, fragment string) (int, string) {
	lines := strings.Split(strings.TrimRight(source, "\n"), "\n")
	number, _, _ := strings.Cut(strings.TrimPrefix(fragment, "L"), "-")
	start, err := strconv.Atoi(number)
	if err != nil || !strings.HasPrefix(fragment, "L") || start < 1 {
		start = 1
	}
	if start > len(lines) {
		return start, ""
	}
	lines = lines[start-1 : min(len(lines), start-1+previewSnippetLines)]
	for i, line := range lines {
		lines[i], _ = clip(strings.TrimRight(line, "\r"), previewMaxLineBytes)
	}
	return start, strings.Join(lines, "\n")
}
