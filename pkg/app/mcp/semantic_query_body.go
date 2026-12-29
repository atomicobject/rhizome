package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/contextpack"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func materializeSemanticBodies(ctx context.Context, cfg Config, intel *semdb.Store, groups []semanticQueryGroup, selected map[int]semanticSelection, anchors map[string]codeanchor.IntelAnchor, offset int) map[int]semanticBody {
	type task struct {
		idx       int
		plan      contentPlan
		fallbacks []contentPlan
		maxChars  int
	}
	type result struct {
		idx  int
		body semanticBody
	}

	tasks := make(chan task)
	results := make(chan result)

	workerCount := semanticBodyWorkerCount(len(selected))
	var wg sync.WaitGroup
	wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go func() {
			defer wg.Done()
			for t := range tasks {
				group := groups[t.idx]
				plan := t.plan
				body, fingerprint, truncated := renderSemanticBody(ctx, cfg, intel, group, anchors, plan, t.maxChars)
				if group.match.Type == "code" && plan != planStub && isLowSignalBody(group.match.Type, plan, body) {
					for _, fallback := range t.fallbacks {
						if fallback == plan || fallback == planStub {
							continue
						}
						fbBody, fbFingerprint, fbTruncated := renderSemanticBody(ctx, cfg, intel, group, anchors, fallback, t.maxChars)
						if !isLowSignalBody(group.match.Type, fallback, fbBody) {
							plan, body, fingerprint, truncated = fallback, fbBody, fbFingerprint, fbTruncated
							break
						}
					}
				}
				results <- result{idx: t.idx, body: semanticBody{plan: plan, body: body, fingerprint: fingerprint, truncated: truncated}}
			}
		}()
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	go func() {
		for idx, sel := range selected {
			header := semanticHeader(offset+idx, groups[idx].match, groups[idx].score)
			maxChars := max(400, sel.cost-len(header))
			tasks <- task{idx: idx, plan: sel.plan, fallbacks: sel.fallbacks, maxChars: maxChars}
		}
		close(tasks)
	}()

	out := make(map[int]semanticBody, len(selected))
	for res := range results {
		out[res.idx] = res.body
	}
	return out
}

func semanticBodyWorkerCount(taskCount int) int {
	return min(8, max(1, taskCount))
}

func renderSemanticPiece(rank int, match SemanticMatchPayload, score float64, body string) string {
	header := semanticHeader(rank, match, score)
	body = strings.TrimSpace(body)
	if body == "" {
		return strings.TrimSpace(header)
	}
	return strings.TrimSpace(header + "\n" + indent(body, "    "))
}

func assignContentField(match *SemanticMatchPayload, plan contentPlan, body string, truncated bool) {
	body = strings.TrimSpace(body)
	if isLowSignalBody(match.Type, plan, body) {
		return
	}
	match.ContentKind = string(plan)
	match.ContentTruncated = truncated
	switch plan {
	case planFull:
		match.FullFileContent = body
	case planExcerpt:
		match.ExcerptContent = body
	case planOutline:
		match.OutlineContent = body
	case planSignature:
		match.SignatureContent = body
	case planStub:
		match.StubContent = body
	}
}

func semanticHeader(rank int, match SemanticMatchPayload, score float64) string {
	scoreStr := fmt.Sprintf("%.1f%%", score*100)
	title := firstNonEmpty(match.Title, match.Symbol, match.FQN, filepath.Base(match.Path))
	path := strings.TrimSpace(match.Path)
	if match.Type == "code" && match.StartLine > 0 {
		path = fmt.Sprintf("%s:%d", path, match.StartLine)
	}
	header := fmt.Sprintf("%2d. %s [%s] %s\n    %s", rank+1, scoreStr, match.Type, title, path)
	where := strings.TrimSpace(firstNonEmpty(match.Breadcrumb, match.Heading))
	if where != "" {
		header = header + "\n    " + where
	}
	if hint := semanticReferenceHint(match); hint != "" {
		header = header + "\n    link: " + hint
	}
	return header
}

func semanticReferenceHint(match SemanticMatchPayload) string {
	if strings.TrimSpace(match.ReferenceHint) != "" {
		return strings.TrimSpace(match.ReferenceHint)
	}
	if match.LinkTarget != nil && strings.TrimSpace(match.LinkTarget.Wikilink) != "" {
		return strings.TrimSpace(match.LinkTarget.Wikilink)
	}
	return ""
}

func renderSemanticBody(ctx context.Context, cfg Config, intel *semdb.Store, group semanticQueryGroup, anchors map[string]codeanchor.IntelAnchor, plan contentPlan, maxChars int) (string, string, bool) {
	body := ""
	truncated := false
	switch plan {
	case planFull:
		if group.match.Type == "note" {
			body, truncated = readAndTrimMarkdownWithTruncation(ctx, cfg.VaultPath, group.match.Path, maxChars)
		} else if group.match.Type == "code" {
			body, truncated = readAndTrimCodeFullWithTruncation(ctx, cfg.VaultPath, group.match.Path, maxChars)
		}
	case planExcerpt:
		if group.match.Type == "note" {
			body, truncated = readNoteExcerptWithTruncation(ctx, cfg.VaultPath, group, maxChars)
		} else if group.match.Type == "code" {
			body, truncated = readCodeExcerptWithTruncation(ctx, cfg.VaultPath, group, anchors, maxChars)
		}
	case planOutline:
		if group.match.Type == "code" {
			body, truncated = renderCodeOutlineWithTruncation(group, anchors, maxChars)
		}
	case planSignature:
		if group.match.Type == "code" {
			body, truncated = renderAnchorSignatureWithTruncation(group, anchors, maxChars)
		}
	}
	body = strings.TrimSpace(body)
	if !utf8.ValidString(body) {
		// JSON replaces each invalid source byte with U+FFFD. Bind fingerprints
		// and renderer ranges to that same delivered representation.
		body = strings.Map(func(r rune) rune { return r }, body)
	}
	fingerprint := ""
	if body != "" {
		fingerprint = fingerprintText(body)
	}
	return body, fingerprint, truncated
}

func readAndTrimCodeFullWithTruncation(ctx context.Context, vaultPath, relPath string, maxChars int) (string, bool) {
	full, ok := safeJoinVaultPath(vaultPath, relPath)
	if !ok {
		return "", false
	}
	b, err := readSemanticQueryFile(ctx, semanticReadCode, full)
	if err != nil {
		return "", false
	}
	return trimSemanticBody(strings.TrimSpace(string(b)), maxChars)
}

func readNoteExcerptWithTruncation(ctx context.Context, vaultPath string, group semanticQueryGroup, maxChars int) (string, bool) {
	for _, h := range group.hits {
		// A node chunk's ordinal does not index the note's heading sections.
		if h.ChunkIndex >= 0 && h.Kind != embeddings.OntologyNodeOwnerType {
			txt := embeddings.CoreChunkBody(semanticQueryChunkText(ctx, semanticReadNote, vaultPath, h.Path, h.ChunkIndex))
			if strings.TrimSpace(txt) != "" {
				return trimSemanticBody(strings.TrimSpace(txt), maxChars)
			}
		}
		if span := ontologyNodeSpanExcerpt(ctx, vaultPath, h); span != "" {
			return trimSemanticBody(span, maxChars)
		}
	}
	return readAndTrimMarkdownWithTruncation(ctx, vaultPath, group.match.Path, maxChars)
}

func readCodeExcerptWithTruncation(ctx context.Context, vaultPath string, group semanticQueryGroup, anchors map[string]codeanchor.IntelAnchor, maxChars int) (string, bool) {
	full, ok := safeJoinVaultPath(vaultPath, group.match.Path)
	if !ok {
		return "", false
	}
	b, err := readSemanticQueryFile(ctx, semanticReadCode, full)
	if err != nil {
		return "", false
	}
	text := strings.TrimSpace(string(b))
	if len(anchors) == 0 {
		return codeExcerptFallback(text, maxChars)
	}

	spans := make([]string, 0, 2)
	seen := map[string]struct{}{}
	for _, h := range group.hits {
		if h.AnchorID == "" {
			continue
		}
		a, ok := anchors[h.AnchorID]
		if !ok {
			continue
		}
		if _, ok := seen[a.AnchorID]; ok {
			continue
		}
		seen[a.AnchorID] = struct{}{}
		if !isSyntheticModuleAnchorSpan(a) {
			if span := strings.TrimSpace(codeanchor.ExtractSpan(b, a)); span != "" {
				if isLowSignalSpan(span) {
					continue
				}
				spans = append(spans, span)
				if len(spans) >= 2 {
					break
				}
				continue
			}
		}
		if sig := strings.TrimSpace(a.Signature); sig != "" {
			if isLowSignalSignature(sig) && strings.TrimSpace(a.DocComment) == "" {
				continue
			}
			s := sig
			if doc := strings.TrimSpace(a.DocComment); doc != "" {
				s = s + "\n" + doc
			}
			if !isLowSignalSpan(s) {
				spans = append(spans, s)
			}
		}
		if len(spans) >= 2 {
			break
		}
	}
	if len(spans) == 0 && hasMatchedCodeSymbol(group.match) && group.match.StartLine > 0 && group.match.EndLine >= group.match.StartLine {
		span := strings.TrimSpace(codeanchor.ExtractSpan(b, codeanchor.IntelAnchor{
			StartLine: int64(group.match.StartLine),
			EndLine:   int64(group.match.EndLine),
		}))
		if span != "" && !isLowSignalSpan(span) {
			spans = append(spans, span)
		}
	}
	if len(spans) == 0 {
		return codeExcerptFallback(text, maxChars)
	}
	joined := strings.Join(spans, "\n\n")
	return trimSemanticBody(strings.TrimSpace(joined), maxChars)
}

func renderAnchorSignatureWithTruncation(group semanticQueryGroup, anchors map[string]codeanchor.IntelAnchor, maxChars int) (string, bool) {
	text := anchorSignatureText(group, anchors)
	if text == "" {
		return "", false
	}
	return trimSemanticBody(text, maxChars)
}

const maxCodeOutlineEntries = 6

type codeOutlineEntry struct {
	line      int64
	signature string
	doc       string
}

func renderCodeOutlineWithTruncation(group semanticQueryGroup, anchors map[string]codeanchor.IntelAnchor, maxChars int) (string, bool) {
	entries := codeOutlineEntries(group, anchors, maxCodeOutlineEntries)
	if len(entries) == 0 {
		return "", false
	}
	lines := make([]string, 0, len(entries)*2)
	for _, entry := range entries {
		sig := entry.signature
		if sig == "" {
			sig = entry.doc
		}
		if sig == "" {
			continue
		}
		if entry.line > 0 {
			lines = append(lines, fmt.Sprintf("L%d %s", entry.line, sig))
		} else {
			lines = append(lines, sig)
		}
		if entry.doc != "" && entry.doc != sig {
			lines = append(lines, "  "+entry.doc)
		}
	}
	return trimSemanticBody(strings.TrimSpace(strings.Join(lines, "\n")), maxChars)
}

func codeOutlineEntries(group semanticQueryGroup, anchors map[string]codeanchor.IntelAnchor, maxItems int) []codeOutlineEntry {
	if maxItems <= 0 || group.match.Type != "code" {
		return nil
	}
	entries := make([]codeOutlineEntry, 0, maxItems)
	seenAnchor := map[string]struct{}{}
	seenSig := map[string]struct{}{}
	for _, h := range group.hits {
		id := strings.TrimSpace(h.AnchorID)
		if id == "" {
			continue
		}
		if _, ok := seenAnchor[id]; ok {
			continue
		}
		seenAnchor[id] = struct{}{}
		a, ok := anchors[id]
		if !ok {
			continue
		}
		entry := codeOutlineEntry{
			line:      a.StartLine,
			signature: codeOutlineSignature(a),
			doc:       codeOutlineDocLine(a.DocComment),
		}
		if entry.signature == "" && entry.doc == "" {
			continue
		}
		if entry.signature != "" {
			seenSig[fmt.Sprintf("%d:%s", entry.line, entry.signature)] = struct{}{}
		}
		entries = append(entries, entry)
		if len(entries) >= maxItems {
			break
		}
	}
	if len(entries) < maxItems && len(group.match.Symbols) > 0 {
		for _, sym := range group.match.Symbols {
			sig := codeOutlineSymbolSignature(sym)
			if sig == "" {
				continue
			}
			key := fmt.Sprintf("%d:%s", sym.StartLine, sig)
			if _, ok := seenSig[key]; ok {
				continue
			}
			seenSig[key] = struct{}{}
			entries = append(entries, codeOutlineEntry{
				line:      int64(sym.StartLine),
				signature: sig,
			})
			if len(entries) >= maxItems {
				break
			}
		}
	}
	return entries
}

func codeOutlineSymbolSignature(sym SymbolHit) string {
	sig := strings.TrimSpace(sym.Signature)
	if isLowSignalSignature(sig) {
		sig = ""
	}
	if sig != "" {
		return trimPreview(sig, 180)
	}
	if strings.EqualFold(strings.TrimSpace(sym.Kind), "module") {
		return ""
	}
	return trimPreview(strings.TrimSpace(firstNonEmpty(sym.Symbol, sym.FQN)), 180)
}

func codeOutlineSignature(anchor codeanchor.IntelAnchor) string {
	sig := strings.TrimSpace(anchor.Signature)
	if isLowSignalSignature(sig) {
		sig = ""
	}
	if sig != "" {
		return trimPreview(sig, 180)
	}
	if strings.EqualFold(strings.TrimSpace(anchor.Kind), "module") {
		return ""
	}
	return trimPreview(strings.TrimSpace(firstNonEmpty(anchor.Symbol, anchor.FQN)), 180)
}

func codeOutlineDocLine(doc string) string {
	for _, line := range strings.Split(strings.TrimSpace(doc), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "///"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "//"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "#"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "--"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "/*"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		line = strings.TrimSpace(strings.TrimSuffix(line, "*/"))
		if line != "" {
			return trimPreview(line, 180)
		}
	}
	return ""
}

func readAndTrimMarkdownWithTruncation(ctx context.Context, vaultPath, relPath string, maxChars int) (string, bool) {
	full, ok := safeJoinVaultPath(vaultPath, relPath)
	if !ok {
		return "", false
	}
	b, err := readSemanticQueryFile(ctx, semanticReadNote, full)
	if err != nil {
		return "", false
	}
	out, truncated := contextpack.TrimMarkdown(string(b), maxChars)
	return out, truncated
}

func trimSemanticBody(text string, maxChars int) (string, bool) {
	text = strings.TrimSpace(text)
	trimmed := contextpack.TrimToBudget(text, maxChars)
	return trimmed, (maxChars <= 0 && text != "") || len(text) > maxChars
}

func semanticMatchKey(m SemanticMatchPayload) string {
	if m.NodeRef != nil && m.NodeRef.Kind != "" && m.NodeRef.Kind != "NOTE" {
		return strings.Join([]string{"node", m.NodeRef.NotePath, m.NodeRef.NodeID, m.NodeRef.Fragment, m.NodeRef.Structural}, "\x00")
	}
	switch strings.TrimSpace(m.Type) {
	case "note":
		if m.Path == "" {
			return ""
		}
		return "note:" + string(paths.NormalizeNotePath(m.Path))
	case "code":
		if m.Path == "" {
			return ""
		}
		return "code:" + string(paths.NormalizeCode(filepath.ToSlash(m.Path)))
	default:
		if m.Path == "" {
			return ""
		}
		return strings.TrimSpace(m.Type) + ":" + strings.TrimSpace(m.Path)
	}
}

func indent(s, prefix string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}
