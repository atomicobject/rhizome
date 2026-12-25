package operations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

type RenameHeadingParams struct {
	Context      context.Context
	NoteMetadata notemeta.Indexer
	Path         string
	OldHeading   string
	NewHeading   string
	Apply        bool
}

type RenameHeadingResult struct {
	Path              string                    `json:"path"`
	OldHeading        string                    `json:"oldHeading"`
	NewHeading        string                    `json:"newHeading"`
	Applied           bool                      `json:"applied"`
	MatchedReferences int                       `json:"matchedReferences"`
	Rewritten         int                       `json:"rewritten"`
	Skipped           []HeadingRenameDiagnostic `json:"skipped,omitempty"`
	Rewrites          []HeadingRenameRewrite    `json:"rewrites,omitempty"`
	Message           string                    `json:"message,omitempty"`
}

type HeadingRenameRewrite struct {
	SourceNote string `json:"sourceNote"`
	Line       int    `json:"line,omitempty"`
	OldTarget  string `json:"oldTarget"`
	NewTarget  string `json:"newTarget"`
}

type HeadingRenameDiagnostic struct {
	Code       string `json:"code"`
	SourceNote string `json:"sourceNote,omitempty"`
	Line       int    `json:"line,omitempty"`
	Reason     string `json:"reason"`
	Message    string `json:"message"`
}

func RenameHeading(vault repoconfig.VaultManager, params RenameHeadingParams) (RenameHeadingResult, error) {
	var result RenameHeadingResult
	if strings.TrimSpace(params.Path) == "" || strings.TrimSpace(params.OldHeading) == "" || strings.TrimSpace(params.NewHeading) == "" {
		return result, errors.New("path, old heading, and new heading are required")
	}
	vaultPath, err := vault.Path()
	if err != nil {
		return result, err
	}
	ctx := params.Context
	if ctx == nil {
		ctx = context.Background()
	}
	var writeLease *indexlock.Lease
	if params.Apply {
		// Recovery acquires the vault lease itself and must precede both this
		// action's lease and the source snapshots used for planning.
		if err := ontology.RecoverInterruptedEditsContext(ctx, vaultPath); err != nil {
			return result, fmt.Errorf("recover heading rename edits: %w", err)
		}
		lease, err := acquireWriteLease(ctx, vaultPath)
		if err != nil {
			return result, err
		}
		writeLease = lease
		defer func() { _ = lease.Release() }()
	}
	vaultDef, err := vault.Definition()
	if err != nil {
		return result, err
	}
	notePath := string(paths.Normalize(obsidian.NormalizeWithDefaultExt(params.Path, ".md")))
	if _, err := noteMutationFormat(params.NoteMetadata, notePath, noteformat.CapabilityStructuralContentMutation); err != nil {
		return result, err
	}
	allNotes, err := (&obsidian.Note{}).GetNotesList(vaultDef)
	if err != nil {
		return result, err
	}
	notePath, err = headingRenameNotePath(vaultPath, notePath, allNotes)
	if err != nil {
		return result, err
	}
	result.Path = notePath
	result.OldHeading = params.OldHeading
	result.NewHeading = params.NewHeading
	absPath := filepath.Join(vaultPath, notePath)
	contentBytes, err := os.ReadFile(absPath)
	if err != nil {
		return result, err
	}
	content := string(contentBytes)
	originals := map[string]string{notePath: content}
	before := headingsIn(content)
	matches := before.named(params.OldHeading)
	if len(matches) == 0 {
		return result, fmt.Errorf("heading not found: %q", params.OldHeading)
	}
	if len(matches) > 1 {
		return result, fmt.Errorf("ambiguous heading %q: %d matches", params.OldHeading, len(matches))
	}
	renamed, newHeading := matches[0], strings.TrimSpace(params.NewHeading)
	if err := checkNewHeading(before, renamed, newHeading); err != nil {
		return result, err
	}
	start, end := headingTextSpan(content, before[renamed])
	edits := map[string][]headingEdit{notePath: {{start, end, newHeading}}}
	after := headingsIn(applyHeadingEdits(content, edits[notePath]))
	if len(after) != len(before) || after[renamed].Text != newHeading {
		return result, fmt.Errorf("new heading %q does not read back as that heading in %s", newHeading, notePath)
	}
	rename := headingRename{renamed: renamed, newHeading: newHeading, before: before, after: after, beforeSlugs: before.slugs(), afterSlugs: after.slugs()}

	skip := func(source string, line int, reason, message string) {
		result.Skipped = append(result.Skipped, HeadingRenameDiagnostic{Code: "heading_rename_skipped", SourceNote: source, Line: line, Reason: reason, Message: message})
	}
	aliases := make(map[string][]string)
	byPath := obsidian.BuildNotePathCache(allNotes)
	var links []headingLink
	for _, source := range allNotes {
		if _, err := noteMutationFormat(params.NoteMetadata, source, noteformat.CapabilityAuthoredLinkExtraction); err != nil {
			continue
		}
		body := content
		if source != notePath {
			bodyBytes, readErr := os.ReadFile(filepath.Join(vaultPath, source))
			if readErr != nil {
				if params.Apply {
					return result, fmt.Errorf("read heading rename source %s: %w", source, readErr)
				}
				skip(source, 0, "unsafe_rewrite_range", "this note could not be read, so its links were not checked")
				continue
			}
			body = string(bodyBytes)
		}
		projected, err := params.NoteMetadata.ProjectNoteLinks(source, body)
		if err != nil {
			skip(source, 0, "unsafe_rewrite_range", "links in this note could not be read: "+err.Error())
			continue
		}
		aliases[source] = projected.Aliases
		_, err = noteMutationFormat(params.NoteMetadata, source, noteformat.CapabilityLinkRetargeting)
		// A note path outranks every alias, so a link that opens another note by
		// path is settled before all aliases are known. HTML weighs them together.
		links = append(links, rename.links(&projected, err == nil, func(fact noteformat.UnresolvedAuthoredLinkFact) bool {
			if fact.Resolution == noteformat.LinkResolutionURI {
				return false
			}
			if fact.Path == "" {
				return source != notePath
			}
			target, ok := notemeta.ResolveProjectedLink(byPath, source, projected.DocumentBase, fact)
			return ok && target != notePath
		})...)
		projected.AuthoredLinks = nil // The kept links hold the note; release the rest.
	}

	cache := obsidian.BuildNotePathCacheWithAliases(allNotes, aliases)
	files := obsidian.LazyVaultFileIndex(vaultDef, allNotes)
	for _, link := range links {
		if target, ok := validate.ResolveAuthoredLink(cache, files, *link.source, link.fact); !ok || target != notePath {
			continue
		}
		source, body, raw := link.source.Path.String(), link.source.Content, link.fact.RawRange
		if source == notePath && raw.StartByte < end && raw.EndByte > start {
			continue // The link is inside the heading text that the rename replaces.
		}
		line := 1 + strings.Count(body[:raw.StartByte], "\n")
		if link.outcome == fragmentNearMiss {
			skip(source, line, "ambiguous_target", "link fragment is only a near-match for the renamed heading")
			continue
		}
		result.MatchedReferences++
		if link.inCode {
			skip(source, line, "code_block", "link is inside a code block or code span")
			continue
		}
		fragment := link.fact.FragmentRange
		if link.outcome == fragmentUnsafe || !fragment.Present {
			skip(source, line, "unsafe_rewrite_range", "link cannot follow this rename safely; update it by hand")
			continue
		}
		result.Rewrites = append(result.Rewrites, HeadingRenameRewrite{
			SourceNote: source,
			Line:       line,
			OldTarget:  link.fact.Target,
			NewTarget:  link.fact.Path + "#" + link.next,
		})
		result.Rewritten++
		originals[source] = body
		edits[source] = append(edits[source], headingEdit{fragment.Range.StartByte, fragment.Range.EndByte, link.next})
	}
	if result.MatchedReferences == 0 && len(result.Skipped) == 0 && before[renamed].NormalizedText != markdownsyntax.NormalizeMarkdownHeadingFragment(newHeading) {
		result.Message = "no inbound heading references remain"
	}
	if !params.Apply {
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	session := ontology.NewEditSession(vaultDef, &obsidian.Note{}, nil)
	for path, pathEdits := range edits {
		original := originals[path]
		finalContent := applyHeadingEdits(original, pathEdits)
		if err := session.StageFileTransform(path, func(current string) (string, error) {
			if current != original {
				return "", fmt.Errorf("%w since heading rename planning: %s", ontology.ErrEditSourceChanged, path)
			}
			return finalContent, nil
		}); err != nil {
			return result, err
		}
	}
	commit, err := session.CommitWithOptions(ctx, ontology.CommitOptions{WriteLease: writeLease})
	if err != nil {
		return result, err
	}
	if commit.Outcome != ontology.CommitOutcomeCommitted && commit.Outcome != ontology.CommitOutcomeUnchanged {
		messages := make([]string, 0, len(commit.Conflicts))
		for _, conflict := range commit.Conflicts {
			messages = append(messages, conflict.Message)
		}
		return result, fmt.Errorf("heading rename %s: %s", commit.Outcome, strings.Join(messages, "; "))
	}
	result.Applied = commit.Outcome == ontology.CommitOutcomeCommitted
	if len(commit.Warnings) > 0 {
		if result.Message != "" {
			result.Message += "; "
		}
		result.Message += strings.Join(commit.Warnings, "; ")
	}
	return result, nil
}

// Use the inventory spelling for all reads and staged writes. EvalSymlinks
// resolves parent aliases but can retain requested casing on macOS, so a
// case-folded inventory match also needs proof that it names the same file.
func headingRenameNotePath(root, requested string, allNotes []string) (string, error) {
	vaultPaths, err := paths.NewVaultPaths(root)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(filepath.Join(vaultPaths.Root(), requested))
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("heading rename path %s uses an unsupported symbolic-link alias", requested)
	}
	abs, err := vaultPaths.Abs(paths.RelPath(requested))
	if err != nil {
		return "", err
	}
	rel, err := vaultPaths.RelStrict(abs.String())
	if err != nil {
		return "", err
	}
	for _, note := range allNotes {
		if note == rel.String() {
			return note, nil
		}
	}
	info, err = os.Stat(abs.String())
	if err != nil {
		return "", err
	}
	for _, note := range allNotes {
		if !strings.EqualFold(note, rel.String()) {
			continue
		}
		candidate, err := os.Stat(filepath.Join(root, note))
		if err != nil {
			return "", err
		}
		if os.SameFile(info, candidate) {
			return note, nil
		}
	}
	return rel.String(), nil
}

type headingEdit struct {
	start, end int
	text       string
}

func applyHeadingEdits(content string, edits []headingEdit) string {
	edits = slices.Clone(edits)
	slices.SortFunc(edits, func(a, b headingEdit) int { return a.start - b.start })
	var out strings.Builder
	last := 0
	for _, edit := range edits {
		if edit.start < last {
			continue // One link nested in another was already rewritten.
		}
		out.WriteString(content[last:edit.start])
		out.WriteString(edit.text)
		last = edit.end
	}
	out.WriteString(content[last:])
	return out.String()
}

func headingRenameDistanceAtMost(a, b string, maxDistance int) bool {
	if absInt(len(a)-len(b)) > maxDistance {
		return false
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		rowMin := curr[0]
		for j := 1; j <= len(b); j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			curr[j] = min(min(curr[j-1]+1, prev[j]+1), prev[j-1]+cost)
			if curr[j] < rowMin {
				rowMin = curr[j]
			}
		}
		if rowMin > maxDistance {
			return false
		}
		prev, curr = curr, prev
	}
	return prev[len(b)] <= maxDistance
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
