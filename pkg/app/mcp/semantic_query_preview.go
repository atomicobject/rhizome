package mcp

import (
	"context"
	"fmt"
	"os"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/frontmatter"
)

func previewFromBody(ctx context.Context, body string, match SemanticMatchPayload, config Config, noteCache, codeCache map[string]string, codeAnchorCache map[string][]codeanchor.IntelAnchor, intel *semdb.Store, group semanticQueryGroup, anchors map[string]codeanchor.IntelAnchor) string {
	body = strings.TrimSpace(body)
	if match.Type == "note" {
		if isLowSignalNoteSpan(body) {
			body = ""
		}
	} else if isLowSignalSpan(body) {
		body = ""
	}
	preview := ""
	if body != "" {
		switch match.Type {
		case "note":
			preview = notePreviewFromContent(body, match.Path, config)
		case "code":
			preview = codePreviewFromContent(body)
		default:
			preview = trimPreview(body, 240)
		}
	}
	if preview == "" {
		preview = trimPreview(firstNonEmpty(match.Heading, match.Title), 240)
	}
	if needsPreviewFromHit(preview, match) {
		if hitPreview := previewFromHit(ctx, group, config.VaultPath, anchors); hitPreview != "" {
			return hitPreview
		}
	}
	if match.Type == "note" && needsNotePreviewFallback(preview, match) {
		if notePreview := notePreviewText(config, match.Path, noteCache); notePreview != "" {
			preview = notePreview
		}
		return preview
	}
	if match.Type == "code" && needsCodePreviewFallback(preview, match) {
		if anchorPreview := previewFromPathAnchors(ctx, group, codeAnchorCache, intel); anchorPreview != "" {
			return anchorPreview
		}
		if fallback := codePreviewFromFile(ctx, config.VaultPath, match.Path, codeCache); fallback != "" {
			return fallback
		}
	}
	if match.Type == "code" && (isBoilerplateLine(preview) || isPunctuationOnlyLine(preview)) {
		if anchorPreview := previewFromPathAnchors(ctx, group, codeAnchorCache, intel); anchorPreview != "" {
			return anchorPreview
		}
		if fallback := codePreviewFromFile(ctx, config.VaultPath, match.Path, codeCache); fallback != "" {
			return fallback
		}
	}
	return preview
}

func trimPreview(text string, maxChars int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if maxChars <= 0 {
		maxChars = 200
	}
	if len(text) <= maxChars {
		return text
	}
	cut := text[:maxChars]
	for _, sep := range []string{". ", "\n", "; "} {
		if idx := strings.LastIndex(cut, sep); idx > 40 {
			cut = strings.TrimSpace(cut[:idx+1])
			return cut
		}
	}
	return strings.TrimSpace(cut)
}

func needsNotePreviewFallback(preview string, match SemanticMatchPayload) bool {
	preview = strings.TrimSpace(preview)
	if preview == "" {
		return true
	}
	heading := strings.TrimSpace(match.Heading)
	title := strings.TrimSpace(match.Title)
	if heading != "" && strings.EqualFold(preview, heading) {
		return true
	}
	if title != "" && strings.EqualFold(preview, title) {
		return true
	}
	return len(preview) < 40
}

func needsPreviewFromHit(preview string, match SemanticMatchPayload) bool {
	preview = strings.TrimSpace(preview)
	if preview == "" {
		return true
	}
	heading := strings.TrimSpace(match.Heading)
	title := strings.TrimSpace(match.Title)
	if heading != "" && strings.EqualFold(preview, heading) {
		return true
	}
	if title != "" && strings.EqualFold(preview, title) {
		return true
	}
	return len(preview) < 60
}

func needsCodePreviewFallback(preview string, match SemanticMatchPayload) bool {
	preview = strings.TrimSpace(preview)
	if preview == "" {
		return true
	}
	if isBoilerplateLine(preview) || isPunctuationOnlyLine(preview) {
		return true
	}
	return len(preview) < 60
}

func previewFromHit(ctx context.Context, group semanticQueryGroup, vaultPath string, anchors map[string]codeanchor.IntelAnchor) string {
	if group.match.Type == "note" {
		for _, h := range group.hits {
			// A node chunk's ordinal does not index the note's heading sections.
			if h.ChunkIndex < 0 || h.Kind == embeddings.OntologyNodeOwnerType {
				if span := ontologyNodeSpanExcerpt(ctx, vaultPath, h); span != "" {
					return trimPreview(span, 240)
				}
				continue
			}
			txt := embeddings.CoreChunkBody(semanticQueryChunkText(ctx, semanticReadNote, vaultPath, h.Path, h.ChunkIndex))
			if strings.TrimSpace(txt) != "" {
				return trimPreview(strings.TrimSpace(txt), 240)
			}
		}
		return ""
	}
	if group.match.Type != "code" {
		return ""
	}
	if preview := previewFromAnchors(group, anchors, 3); preview != "" {
		return preview
	}
	for _, h := range group.hits {
		if h.AnchorID == "" {
			continue
		}
		a, ok := anchors[h.AnchorID]
		if !ok || isSyntheticModuleAnchorSpan(a) {
			continue
		}
		full, ok := safeJoinVaultPath(vaultPath, group.match.Path)
		if ok {
			if b, err := readSemanticQueryFile(ctx, semanticReadCode, full); err == nil {
				if span := strings.TrimSpace(codeanchor.ExtractSpan(b, a)); span != "" {
					if isLowSignalSpan(span) {
						continue
					}
					return trimPreview(span, 240)
				}
			}
		}
	}
	return ""
}

func previewFromPathAnchors(ctx context.Context, group semanticQueryGroup, cache map[string][]codeanchor.IntelAnchor, intel *semdb.Store) string {
	if group.match.Type != "code" || intel == nil {
		return ""
	}
	path := strings.TrimSpace(group.match.Path)
	if path == "" {
		return ""
	}
	anchors := cache[path]
	if anchors == nil {
		list, err := intel.IntelAnchorsByPath(ctx, path)
		if err != nil || len(list) == 0 {
			cache[path] = nil
			return ""
		}
		cache[path] = list
		anchors = list
	}
	if len(anchors) == 0 {
		return ""
	}
	anchors = prioritizeMatchedModuleAnchor(anchors, group.match)
	lines := make([]string, 0, 3)
	for _, a := range anchors {
		if line := anchorPreviewLine(a); line != "" {
			lines = append(lines, line)
		}
		if len(lines) >= 3 {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return trimPreview(strings.Join(lines, "\n"), 240)
}

func codePreviewFromFile(ctx context.Context, vaultPath, relPath string, cache map[string]string) string {
	if vaultPath == "" || relPath == "" {
		return ""
	}
	if cached, ok := cache[relPath]; ok {
		return cached
	}
	full, ok := safeJoinVaultPath(vaultPath, relPath)
	if !ok {
		return ""
	}
	b, err := readSemanticQueryFile(ctx, semanticReadCode, full)
	if err != nil {
		return ""
	}
	preview := codePreviewFromContent(string(b))
	cache[relPath] = preview
	return preview
}

func codePreviewFromContent(content string) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}
	lines := strings.Split(content, "\n")
	var out []string
	var fallbackLines []string
	var commentBuf []string
	inBlockComment := false
	inImport := false
	maxScan := min(len(lines), 200)

	flushComment := func() string {
		if len(commentBuf) == 0 {
			return ""
		}
		text := strings.TrimSpace(strings.Join(commentBuf, " "))
		commentBuf = commentBuf[:0]
		return text
	}
	appendBlockComment := func(raw string) {
		cleaned := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "*"))
		if cleaned != "" {
			commentBuf = append(commentBuf, cleaned)
		}
	}

	for i := 0; i < maxScan; i++ {
		line := lines[i]
		trim := strings.TrimSpace(line)
		if trim == "" {
			if !inBlockComment {
				commentBuf = commentBuf[:0]
			}
			continue
		}
		if strings.HasPrefix(trim, "#!") {
			continue
		}
		if inBlockComment {
			if end := strings.Index(trim, "*/"); end >= 0 {
				appendBlockComment(trim[:end])
				inBlockComment = false
			} else {
				appendBlockComment(trim)
			}
			continue
		}
		if strings.HasPrefix(trim, "/*") {
			if end := strings.Index(trim, "*/"); end >= 0 {
				appendBlockComment(strings.TrimPrefix(trim[:end], "/*"))
			} else {
				inBlockComment = true
				appendBlockComment(strings.TrimPrefix(trim, "/*"))
			}
			continue
		}
		if strings.HasPrefix(trim, "//") || strings.HasPrefix(trim, "#") || strings.HasPrefix(trim, "--") {
			commentBuf = append(commentBuf, strings.TrimSpace(strings.TrimPrefix(trim, "//")))
			continue
		}
		if inImport {
			if isImportBlockClose(trim) {
				inImport = false
			}
			continue
		}
		if strings.HasPrefix(trim, "import ") || strings.HasPrefix(trim, "from ") {
			inImport = strings.HasSuffix(trim, "(") || strings.HasSuffix(trim, "import(")
			continue
		}
		if isBoilerplateLine(trim) || isPunctuationOnlyLine(trim) {
			continue
		}
		if decl := codeSignatureLine(trim); decl != "" {
			doc := flushComment()
			if doc != "" {
				out = append(out, doc+" — "+decl)
			} else {
				out = append(out, decl)
			}
			if len(out) >= 3 {
				break
			}
			continue
		}
		commentBuf = commentBuf[:0]
		if len(fallbackLines) < 3 {
			fallbackLines = append(fallbackLines, trim)
		}
	}
	if len(out) == 0 {
		out = fallbackLines
	}
	if len(out) == 0 {
		return ""
	}
	return trimPreview(strings.Join(out, "\n"), 240)
}

func previewFromAnchors(group semanticQueryGroup, anchors map[string]codeanchor.IntelAnchor, maxItems int) string {
	if maxItems <= 0 {
		return ""
	}
	lines := make([]string, 0, maxItems)
	seen := map[string]struct{}{}
	for _, h := range group.hits {
		if h.AnchorID == "" {
			continue
		}
		if _, ok := seen[h.AnchorID]; ok {
			continue
		}
		seen[h.AnchorID] = struct{}{}
		a, ok := anchors[h.AnchorID]
		if !ok {
			continue
		}
		line := anchorPreviewLine(a)
		if line == "" {
			continue
		}
		lines = append(lines, line)
		if len(lines) >= maxItems {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return trimPreview(strings.Join(lines, "\n"), 240)
}

func anchorPreviewLine(anchor codeanchor.IntelAnchor) string {
	sig := strings.TrimSpace(anchor.Signature)
	doc := strings.TrimSpace(anchor.DocComment)
	if isLowSignalSignature(sig) {
		sig = ""
	}
	if sig == "" && doc == "" {
		return ""
	}
	if sig == "" {
		return trimPreview(doc, 120)
	}
	if doc == "" {
		return trimPreview(sig, 120)
	}
	doc = trimPreview(doc, 120)
	return trimPreview(sig+" — "+doc, 160)
}

func notePreviewText(config Config, relPath string, cache map[string]string) string {
	if relPath == "" || config.VaultPath == "" {
		return ""
	}
	if cache != nil {
		if cached, ok := cache[relPath]; ok {
			return cached
		}
	}
	full, ok := safeJoinVaultPath(config.VaultPath, relPath)
	if !ok {
		return ""
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return ""
	}
	content := string(b)
	preview := notePreviewFromContent(content, relPath, config)
	if cache != nil {
		cache[relPath] = preview
	}
	return preview
}

// notePreviewFromContent consumes only facts from the configured note-format
// runtime. A descriptor-only source is intentionally omitted before any
// preview parsing is attempted.
func notePreviewFromContent(content, path string, config Config) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}
	projection, ok := previewProjectionForContent(content, path, config)
	if !ok {
		return ""
	}
	if summary := summarizeBlessedFrontmatter(frontmatter.FilterBlessed(projectionRootMetadata(projection))); summary != "" {
		return trimPreview(summary, 240)
	}
	content = withoutProjectionRootMetadataEnvelope(content, projection)
	paragraph := firstParagraph(content)
	if paragraph == "" {
		return ""
	}
	return trimPreview(paragraph, 240)
}

func previewProjectionForContent(content, path string, config Config) (noteformat.Projection, bool) {
	runtime, err := config.NoteMetadata.FormatRuntime()
	if err != nil {
		return noteformat.Projection{}, false
	}
	notePath, err := paths.CleanNotePath(path)
	if err != nil {
		return noteformat.Projection{}, false
	}
	provider, ok := runtime.ProviderForPath(paths.RelPath(notePath))
	if !ok {
		return noteformat.Projection{}, false
	}
	descriptor := provider.Descriptor()
	if !runtime.CanProject(descriptor.ID) || !descriptor.Capabilities.Has(noteformat.CapabilitySourceReading) {
		return noteformat.Projection{}, false
	}
	source, err := noteformat.NewAuthoredSource(notePath, descriptor, []byte(content), 0)
	if err != nil {
		return noteformat.Projection{}, false
	}
	projection, err := runtime.Project(source)
	if err != nil || projection.Status != noteformat.ProjectionStatusCurrent {
		return noteformat.Projection{}, false
	}
	return projection, true
}

func projectionRootMetadata(projection noteformat.Projection) map[string]any {
	if len(projection.Facts.RootMetadata) == 0 {
		return nil
	}
	metadata := make(map[string]any, len(projection.Facts.RootMetadata))
	for _, fact := range projection.Facts.RootMetadata {
		metadata[strings.ToLower(fact.Key)] = fact.Value.Export()
	}
	return metadata
}

// withoutProjectionRootMetadataEnvelope keeps the existing Markdown preview
// output without selecting Markdown syntax. The provider's root-metadata fact
// authorizes removal only when the sealed authored source has an envelope.
func withoutProjectionRootMetadataEnvelope(content string, projection noteformat.Projection) string {
	if len(projection.Facts.RootMetadata) == 0 {
		return content
	}
	_, bodyStart, ok := markdownsyntax.Frontmatter(content)
	if !ok {
		return content
	}
	return content[bodyStart:]
}

func summarizeBlessedFrontmatter(fm map[string]interface{}) string {
	if len(fm) == 0 {
		return ""
	}
	for _, k := range frontmatter.BlessedKeys {
		val, ok := fm[strings.ToLower(k)]
		if !ok {
			continue
		}
		if strings.EqualFold(k, "tags") {
			continue
		}
		if s := formatFrontmatterPreviewValue(val); s != "" {
			return s
		}
	}
	return ""
}

func formatFrontmatterPreviewValue(val interface{}) string {
	switch v := val.(type) {
	case string:
		return strings.TrimSpace(v)
	case []string:
		return strings.TrimSpace(strings.Join(v, ", "))
	case []interface{}:
		var parts []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, ", "))
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func firstParagraph(content string) string {
	lines := strings.Split(content, "\n")
	var buf []string
	started := false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" {
			if started {
				break
			}
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			if started {
				break
			}
			continue
		}
		if strings.HasPrefix(t, "#") && !started {
			continue
		}
		started = true
		buf = append(buf, t)
		if len(strings.Join(buf, " ")) > 360 {
			break
		}
	}
	return strings.TrimSpace(strings.Join(buf, " "))
}
