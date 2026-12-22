package notemeta

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync/atomic"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// NoteLinkSource is one authored note with only the facts that link checks
// read. It is a separate type from NoteSourceSnapshot so a reader cannot
// mistake a fact that was never extracted for one the note lacks.
type NoteLinkSource struct {
	Path        paths.NotePath
	Format      noteformat.FormatID
	Content     string
	ContentHash string
	Mtime       int64

	Title        string
	Aliases      []string
	DocumentBase *noteformat.DocumentBaseFact
	// AuthoredLinks are unresolved. Do not rely on their structural owner.
	AuthoredLinks   []noteformat.UnresolvedAuthoredLinkFact
	FragmentTargets []noteformat.FragmentTargetFact
}

// BuildNoteLinkSources reads every selected note once, in path order. Pass
// indexed only when a metadata sync has just accepted every selected note: the
// cheaper projection it allows does not detect a note with invalid structure.
func (i Indexer) BuildNoteLinkSources(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, indexed bool) ([]NoteLinkSource, error) {
	if _, err := i.runtime(); err != nil {
		return nil, err
	}
	if noteMgr == nil {
		return nil, fmt.Errorf("note reader is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	notePaths, err := noteMgr.GetNotesList(vaultDef)
	if err != nil {
		return nil, err
	}
	notePaths = dedupeStrings(notePaths)
	resolveDisk := diskNoteResolver(vaultDef, noteMgr)
	project := i.formats.Project
	if indexed {
		project = i.formats.ProjectLinks
	}
	var notCurrent atomic.Bool // reported after the batch, so an unreadable note is named first
	sources, err := loadBounded(ctx, len(notePaths), func(index int) (NoteLinkSource, error) {
		content, mtime, err := readNoteFile(vaultDef, noteMgr, resolveDisk, notePaths[index])
		if err != nil {
			return NoteLinkSource{}, err
		}
		source, err := i.noteLinkSource(notePaths[index], content, mtime, project)
		if errors.Is(err, ErrProjectionNotCurrent) {
			notCurrent.Store(true)
			return source, nil
		}
		return source, err
	})
	if err != nil {
		return nil, err
	}
	if notCurrent.Load() {
		return nil, ErrProjectionNotCurrent
	}
	sort.SliceStable(sources, func(left, right int) bool { return sources[left].Path < sources[right].Path })
	return sources, nil
}

// ProjectNoteLinkSource extracts link facts from caller-supplied content, which
// the index may never have seen, so it runs and checks the full projection.
func (i Indexer) ProjectNoteLinkSource(path, content string, mtime int64) (NoteLinkSource, error) {
	return i.noteLinkSource(path, content, mtime, i.formats.Project)
}

func (i Indexer) noteLinkSource(path, content string, mtime int64, project func(noteformat.AuthoredSource) (noteformat.Projection, error)) (NoteLinkSource, error) {
	if _, err := i.runtime(); err != nil {
		return NoteLinkSource{}, err
	}
	source, err := i.authoredSource(path, content, mtime)
	if err != nil {
		return NoteLinkSource{}, err
	}
	projection, err := project(source)
	if err != nil {
		return NoteLinkSource{}, fmt.Errorf("project note %q: %w", source.Path().String(), err)
	}
	if projection.Status != noteformat.ProjectionStatusCurrent {
		return NoteLinkSource{}, ErrProjectionNotCurrent
	}
	facts := projection.Facts
	return NoteLinkSource{
		Path: source.Path(), Format: source.Format(), Content: content, ContentHash: source.ContentHash(), Mtime: mtime,
		Title: projectedTitle(source, facts.Title), Aliases: aliasValuesFromFacts(facts.Aliases), DocumentBase: facts.DocumentBase,
		AuthoredLinks: facts.Links, FragmentTargets: facts.FragmentTargets,
	}, nil
}
