package notemeta

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync/atomic"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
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

// AcceptedSourceHashes returns, by note path, the hash of each source the index
// holds a current full projection of. It is empty while the index is not ready.
func (i Indexer) AcceptedSourceHashes(ctx context.Context, store *semdb.Store) (map[string]string, error) {
	rows, err := store.CurrentNoteMetadataRows(ctx)
	if err != nil {
		return nil, err
	}
	accepted := make(map[string]string, len(rows))
	for _, row := range rows {
		if i.projectionCurrentForRow(row) {
			accepted[row.Path] = row.ContentHash
		}
	}
	return accepted, nil
}

// BuildNoteLinkSources reads every selected note once, in path order. A note
// whose bytes match its accepted hash skips the structural parse. Every other
// note runs the full projection, which rejects invalid structure.
func (i Indexer) BuildNoteLinkSources(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, accepted map[string]string) ([]NoteLinkSource, error) {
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
	var notCurrent atomic.Bool // reported after the batch, so an unreadable note is named first
	sources, err := loadBounded(ctx, len(notePaths), func(index int) (NoteLinkSource, error) {
		content, mtime, err := readNoteFile(vaultDef, noteMgr, resolveDisk, notePaths[index])
		if err != nil {
			return NoteLinkSource{}, err
		}
		source, err := i.noteLinkSource(notePaths[index], content, mtime, accepted[notePaths[index]])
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
	return i.noteLinkSource(path, content, mtime, "")
}

// ProjectNoteLinks is ProjectNoteLinkSource without the structure check, for
// edits that must follow the links in notes whose structure is invalid.
func (i Indexer) ProjectNoteLinks(path, content string) (NoteLinkSource, error) {
	sum := sha256.Sum256([]byte(content))
	return i.noteLinkSource(path, content, 0, hex.EncodeToString(sum[:]))
}

func (i Indexer) noteLinkSource(path, content string, mtime int64, acceptedHash string) (NoteLinkSource, error) {
	if _, err := i.runtime(); err != nil {
		return NoteLinkSource{}, err
	}
	source, err := i.authoredSource(path, content, mtime)
	if err != nil {
		return NoteLinkSource{}, err
	}
	project := i.formats.Project
	if source.ContentHash() == acceptedHash {
		project = i.formats.ProjectLinks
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
