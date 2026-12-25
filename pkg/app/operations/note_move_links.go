package operations

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// noteMoveLinks keeps links on their notes across a move. It resolves each link
// from the note that holds it, before and after the move, with the resolver the
// graph uses, and rewrites only what the move changed.
type noteMoveLinks struct {
	moves  map[string]noteLinkMove // by source path and its authored aliases
	before noteLinkVault
	after  noteLinkVault
	lost   []string
}

type noteLinkMove struct {
	index          int // the request's place in the results
	source, target string
}

// noteLinkVault is the vault's files on one side of the move.
type noteLinkVault struct {
	notes  *obsidian.NotePathCache  // the graph's notes
	files  *obsidian.VaultFileIndex // every visible file, for attachments and ignored notes
	exists func(rel string) bool
}

func (p *noteNamespacePlanner) newNoteMoveLinks(root string, plans []noteMovePlan, hosts []noteNamespaceHost, matcher *ignore.Matcher, capture func(string) (*noteNamespaceFile, error)) (*noteMoveLinks, error) {
	links := &noteMoveLinks{moves: make(map[string]noteLinkMove)}
	targets := make(map[string]bool)
	for i, plan := range plans {
		move := noteLinkMove{index: i, source: plan.source.rel, target: plan.target.rel}
		for _, source := range append(plan.sourceAliases(), plan.source.rel) {
			links.moves[obsidian.NormalizeForComparison(source)] = move
		}
		targets[obsidian.NormalizeForComparison(plan.target.rel)] = true
	}

	graphNotes, err := (&obsidian.Note{}).GetNotesList(p.definition)
	if err != nil {
		return nil, err
	}
	aliases := p.noteAliases(graphNotes, capture)
	links.before.notes = obsidian.BuildNotePathCacheWithAliases(graphNotes, aliases)
	links.after.notes = links.before.notes.Clone()
	for _, plan := range plans {
		// The request may spell a note's case differently from the graph.
		if note, ok := links.before.notes.ResolveExplicitPath(plan.source.rel); ok {
			links.moves[obsidian.NormalizeForComparison(note)] = links.moves[obsidian.NormalizeForComparison(plan.source.rel)]
			links.after.notes.Remove(note)
		}
		if plan.target.info != nil && !plan.caseOnly {
			// An overwritten note takes its aliases with it.
			if note, ok := links.before.notes.ResolveExplicitPath(plan.target.rel); ok {
				links.after.notes.Remove(note)
			}
		}
	}
	for _, plan := range plans {
		reachable, ignored := namespaceHostVisibility(plan.target.rel, matcher)
		if !reachable || ignored || !obsidian.NotePathMatchesSelection(p.definition, plan.target.rel) || !obsidian.IsDefaultNoteExtension(path.Ext(plan.target.rel)) {
			continue
		}
		moved := p.noteAliases([]string{plan.source.rel}, capture)
		links.after.notes.AddOrUpdate(plan.target.rel, moved[plan.source.rel])
	}

	var sources, finals []string
	for _, host := range hosts {
		sources, finals = append(sources, host.source), append(finals, host.final)
	}
	links.before.files, links.after.files = obsidian.NewVaultFileIndex(sources), obsidian.NewVaultFileIndex(finals)
	links.before.exists = func(rel string) bool {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		return err == nil
	}
	links.after.exists = func(rel string) bool {
		key := obsidian.NormalizeForComparison(rel)
		if targets[key] {
			return true
		}
		_, moved := links.moves[key]
		return !moved && links.before.exists(rel)
	}
	return links, nil
}

// noteAliases leaves out a note it cannot read. The planner already refused the
// move if that note's links needed an update.
func (p *noteNamespacePlanner) noteAliases(notes []string, capture func(string) (*noteNamespaceFile, error)) map[string][]string {
	aliases := make(map[string][]string)
	for _, note := range notes {
		file, err := capture(note)
		if err != nil || !strings.Contains(string(file.content), "aliases") {
			continue
		}
		if !strings.EqualFold(path.Ext(note), ".md") {
			if source, err := p.metadata.ProjectNoteLinkSource(note, string(file.content), 0); err == nil {
				aliases[note] = source.Aliases
			}
			continue
		}
		if frontmatter, err := markdownsyntax.ExtractFrontmatter(string(file.content)); err == nil {
			aliases[note] = obsidian.AliasListFromFrontmatter(frontmatter)
		}
	}
	return aliases
}

// resolve returns the vault path a link reaches from host, and whether the
// graph has that link.
func (v noteLinkVault) resolve(link obsidian.AuthoredLink, host string) (target string, inGraph bool) {
	fact := noteformat.UnresolvedAuthoredLinkFact{Resolution: noteformat.LinkResolutionNoteReference, Path: link.Path, ResolverInput: link.Path}
	if link.Markdown {
		fact.Resolution = noteformat.LinkResolutionRelativePath
	}
	target, inGraph = notemeta.ResolveProjectedLink(v.notes, host, nil, fact)
	named := namedLinkPaths(link, host)
	if inGraph && slices.ContainsFunc(named, func(name string) bool { return name == target || paths.LinkKey(name) == paths.LinkKey(target) }) {
		return target, true
	}
	// The graph falls back to a file name. A file the link names by its path,
	// such as an ignored note or an attachment, is what its author meant.
	for _, name := range named {
		if v.exists(name) {
			return name, false
		}
	}
	if inGraph || link.Markdown {
		return target, inGraph
	}
	if file, ok := v.files.Resolve(link.Path, host); ok && !v.files.Ambiguous(link.Path) {
		return file, false
	}
	return "", false
}

// namedLinkPaths lists the vault paths a link's text spells out, nearest first.
func namedLinkPaths(link obsidian.AuthoredLink, host string) []string {
	written := authoredLinkPath(link)
	var named []string
	switch {
	case written == "" || written == "/":
		return nil
	case !link.Markdown:
		named = []string{written}
	case strings.HasPrefix(written, "/"):
		named = []string{written[1:]}
	default:
		named = []string{path.Join(path.Dir(host), written), written}
	}
	for _, name := range named {
		named = append(named, name+".md")
	}
	return named
}

func authoredLinkPath(link obsidian.AuthoredLink) string {
	if !link.Markdown {
		return link.Path
	}
	written := strings.ReplaceAll(strings.TrimSpace(markdownsyntax.DecodeMarkdownPath(link.Path)), "\\", "/")
	if written == "" {
		return ""
	}
	return path.Clean(written)
}

// A noteLinkForm is one way to write a link to a note.
type noteLinkForm struct {
	style   noteLinkStyle
	withExt bool
}

type noteLinkStyle int

const (
	linkFromHost  noteLinkStyle = iota // ../a/Note, from the folder of the note that holds the link
	linkFromVault                      // a/Note
	linkFromRoot                       // /a/Note
	linkByName                         // Note
)

func (f noteLinkForm) spell(target, host string) string {
	if !f.withExt {
		target = strings.TrimSuffix(target, path.Ext(target))
	}
	switch f.style {
	case linkFromHost:
		if rel, err := filepath.Rel(filepath.FromSlash(path.Dir(host)), filepath.FromSlash(target)); err == nil {
			return filepath.ToSlash(rel)
		}
	case linkFromRoot:
		return "/" + target
	case linkByName:
		return path.Base(target)
	}
	return target
}

func linkStyles(link obsidian.AuthoredLink) []noteLinkStyle {
	if link.Markdown {
		return []noteLinkStyle{linkFromHost, linkFromVault, linkFromRoot, linkByName}
	}
	return []noteLinkStyle{linkFromVault, linkByName}
}

// rewrite returns the host's content with its links kept on their notes. It
// counts each change toward the move that caused it and records every graph link
// that no spelling can keep.
func (l *noteMoveLinks) rewrite(host noteNamespaceHost, results []MoveResult) string {
	content := string(host.file.content)
	hostMove, hostMoved := l.moves[obsidian.NormalizeForComparison(host.source)]
	return obsidian.RewriteLinkPaths(content, func(link obsidian.AuthoredLink) (string, bool) {
		if link.Path == "" {
			return "", false // a fragment of the same note
		}
		target, inGraph := l.before.resolve(link, host.source)
		if target == "" {
			return "", false
		}
		move, targetMoved := l.moves[obsidian.NormalizeForComparison(target)]
		oldTargets, newTarget := []string{target}, target
		if targetMoved {
			oldTargets, newTarget = []string{move.source, target}, move.target
		} else {
			move = hostMove
		}
		reaches := func(link obsidian.AuthoredLink) bool {
			reached, stillInGraph := l.after.resolve(link, host.final)
			_, isNote := l.after.notes.NotePaths[newTarget]
			return reached == newTarget && (stillInGraph || !inGraph || !isNote || link.Loose)
		}

		if !targetMoved && !hostMoved {
			if reaches(link) {
				return "", false
			}
		} else {
			form, keep := l.chooseForm(link, host, oldTargets, newTarget)
			if keep && reaches(link) {
				return "", false
			}
			forms := []noteLinkForm{form}
			for _, withExt := range []bool{form.withExt, true} {
				for _, style := range []noteLinkStyle{linkByName, linkFromVault, linkFromHost} {
					if slices.Contains(linkStyles(link), style) && (!link.Markdown || style != linkByName) {
						forms = append(forms, noteLinkForm{style, withExt})
					}
				}
			}
			for _, form := range forms {
				written := form.spell(newTarget, host.final)
				if strings.HasSuffix(link.Path, "/") {
					written += "/"
				}
				respelled := link
				var ok bool
				if respelled.Path, ok = link.Spell(written); ok && reaches(respelled) {
					results[move.index].LinkUpdates++
					return respelled.Path, true
				}
			}
		}
		if inGraph && !link.Loose {
			line := 1 + strings.Count(content[:link.Start], "\n")
			l.lost = append(l.lost, fmt.Sprintf("%s:%d: %q reaches %s", host.source, line, link.Path, target))
		}
		return "", false
	})
}

// chooseForm finds how the author wrote the link. keep reports that the same
// form still spells the same text after the move, or that the link used no form
// of its target, such as an alias.
func (l *noteMoveLinks) chooseForm(link obsidian.AuthoredLink, host noteNamespaceHost, oldTargets []string, newTarget string) (form noteLinkForm, keep bool) {
	written := authoredLinkPath(link)
	for _, target := range oldTargets {
		for _, style := range linkStyles(link) {
			for _, withExt := range []bool{true, false} {
				form := noteLinkForm{style, withExt}
				if old := form.spell(target, host.source); paths.LinkKey(old) == paths.LinkKey(written) {
					return form, old == form.spell(newTarget, host.final)
				}
			}
		}
	}
	return noteLinkForm{linkFromVault, link.Markdown}, true
}

func (l *noteMoveLinks) lostError() error {
	if len(l.lost) == 0 {
		return nil
	}
	const shown = 20
	list := l.lost
	if len(list) > shown {
		list = append(slices.Clone(list[:shown]), fmt.Sprintf("and %d more", len(l.lost)-shown))
	}
	return fmt.Errorf("nothing moved: %d link(s) would stop reaching their note, because another note has the same name or alias and no link text can tell them apart:\n  %s\nchoose another name or folder, edit these links first, or skip link updates (rename --no-backlinks, move --update-backlinks=false)", len(l.lost), strings.Join(list, "\n  "))
}
