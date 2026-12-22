package codeanchor

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
)

// NoteIndexWork captures parsed note + intel data for a single note.
type NoteIndexWork struct {
	Path           string
	Note           Note
	KeepLabels     []string
	IntelSections  []IntelDocSection
	IntelMentions  []IntelEdge
	IntelFTSRows   []IntelFTSRow
	DocLinks       []DocLink
	ContentHash    string
	IndexerVersion string
	Mtime          int64
}

type noteIndexMetaSource interface {
	NoteIndexMeta(ctx context.Context, path string) (hash string, indexerVersion string, mtime int64, ok bool, err error)
}

// IntelDocReplace batches intel data for a single note.
type IntelDocReplace struct {
	Path     string
	Sections []IntelDocSection
	Mentions []IntelEdge
	FTSRows  []IntelFTSRow
}

// NoteWithKeepLabels pairs a note with its keep labels for batch operations.
type NoteWithKeepLabels struct {
	Note           Note
	KeepLabels     []string
	ContentHash    string
	IndexerVersion string
	Mtime          int64
}

type noteBatchStore interface {
	UpsertNotesWithCleanupBatch(ctx context.Context, notes []NoteWithKeepLabels) (AnchorUpsertResult, error)
}

type noteMetaBatchStore interface {
	UpsertNoteMetadataBatch(ctx context.Context, metadata map[string]NoteIndexMeta) error
}

// BuildNoteIndexWorkFromSource parses canonical note source facts and returns
// the data needed for batched anchor/code-doc writes.
func (s *Service) BuildNoteIndexWorkFromSource(ctx context.Context, src NoteSource) (*NoteIndexWork, error) {
	if src == nil {
		return nil, fmt.Errorf("note source is required")
	}
	if src.NoteFormatID() != noteformat.FormatID("markdown") {
		return nil, fmt.Errorf("note index work requires Markdown source, got %q", src.NoteFormatID())
	}
	ref, err := s.notePathRef(src.NotePathString())
	if err != nil {
		return nil, err
	}
	relPath := ref.Rel.String()
	content := src.NoteContentString()
	newHash := strings.TrimSpace(src.NoteContentHashString())
	if newHash == "" {
		newHash = hashBytes([]byte(content))
	}
	if !isForceReindex(ctx) {
		if metaSrc, ok := s.store.(noteIndexMetaSource); ok {
			if prevHash, prevVersion, _, ok, _ := metaSrc.NoteIndexMeta(ctx, relPath); ok && prevHash == newHash && prevVersion == NoteIndexerVersion {
				return nil, nil
			}
		}
	}
	// relPath was resolved from the canonical source above. It is an authored
	// note identity, not Markdown user input, so preserve its extension/casing.
	intelPath := string(paths.NormalizeNotePath(relPath))
	sections, _, ftsRows := extractMarkdownIntelDocSections(intelPath, content)
	noteMtime := src.NoteMtimeUnix()
	for i := range sections {
		sections[i].UpdatedAt = noteMtime
	}
	declarations, err := s.ExtractAnchorDeclarations(ctx, src)
	if err != nil {
		return nil, err
	}
	note := declarations.Note
	// Anchor parsing receives source text, but persistence must use the
	// vault-relative authored identity resolved above rather than its original
	// (possibly absolute) input spelling.
	note.Path = relPath
	mentions, _ := s.resolveNoteMentions(ctx, intelPath, sections, content)

	var docLinks []DocLink
	if s.linker != nil {
		docLinks = s.linker.LinksForNote(note)
	}

	return &NoteIndexWork{
		Path:           relPath,
		Note:           note,
		KeepLabels:     declarations.KeepLabels,
		IntelSections:  sections,
		IntelMentions:  mentions,
		IntelFTSRows:   ftsRows,
		DocLinks:       docLinks,
		ContentHash:    newHash,
		IndexerVersion: NoteIndexerVersion,
		Mtime:          noteMtime,
	}, nil
}

// ApplyNoteIndexBatch persists parsed note data in a single writer lane.
// Intended for batch indexing paths that already use BuildNoteIndexWork.
func (s *Service) ApplyNoteIndexBatch(ctx context.Context, works []NoteIndexWork) error {
	if s == nil || s.store == nil || len(works) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	// Batch note upserts into a single transaction.
	noteBatches := make([]NoteWithKeepLabels, 0, len(works))
	for _, work := range works {
		noteBatches = append(noteBatches, NoteWithKeepLabels{
			Note:           work.Note,
			KeepLabels:     work.KeepLabels,
			ContentHash:    work.ContentHash,
			IndexerVersion: work.IndexerVersion,
			Mtime:          work.Mtime,
		})
	}
	var upsertResult AnchorUpsertResult
	if batch, ok := s.store.(noteBatchStore); ok {
		var err error
		upsertResult, err = batch.UpsertNotesWithCleanupBatch(ctx, noteBatches)
		if err != nil {
			return err
		}
	} else {
		for _, nb := range noteBatches {
			res, err := s.store.UpsertNoteWithCleanup(ctx, nb.Note, nb.KeepLabels)
			if err != nil {
				return err
			}
			upsertResult.NewIDs = append(upsertResult.NewIDs, res.NewIDs...)
			upsertResult.ChangedIDs = append(upsertResult.ChangedIDs, res.ChangedIDs...)
			upsertResult.UnchangedIDs = append(upsertResult.UnchangedIDs, res.UnchangedIDs...)
			upsertResult.DeletedIDs = append(upsertResult.DeletedIDs, res.DeletedIDs...)
			upsertResult.LabelConflicts = append(upsertResult.LabelConflicts, res.LabelConflicts...)
		}
	}
	logLabelConflicts(upsertResult)
	// Mark only new/changed anchors dirty for scope recomputation.
	s.markAnchorsDirty(upsertResult.NeedsScopeRecompute())

	// Collect auxiliary data for batched writes.
	intelReps := make([]IntelDocReplace, 0, len(works))
	var docLinkBatches []DocLinksBatch
	if s.linker != nil {
		docLinkBatches = make([]DocLinksBatch, 0, len(works))
	}
	for _, work := range works {
		if s.linker != nil {
			docLinkBatches = append(docLinkBatches, DocLinksBatch{SrcPath: work.Path, Links: work.DocLinks})
		}
		// NoteIndexWork paths are canonical authored note paths produced by
		// BuildNoteIndexWorkFromSource. Do not infer a Markdown suffix here.
		intelPath := string(paths.NormalizeNotePath(work.Path))
		intelReps = append(intelReps, IntelDocReplace{
			Path:     intelPath,
			Sections: work.IntelSections,
			Mentions: work.IntelMentions,
			FTSRows:  work.IntelFTSRows,
		})
		s.invalidateFile(work.Path)
	}

	// Batch doc links into a single transaction.
	if len(docLinkBatches) > 0 {
		if batch, ok := s.store.(docLinksBatchStore); ok {
			if err := batch.ReplaceDocLinksForPathsBatch(ctx, docLinkBatches); err != nil {
				return err
			}
		} else {
			for _, b := range docLinkBatches {
				_ = s.store.ReplaceDocLinksForPath(ctx, b.SrcPath, b.Links)
			}
		}
	}

	if len(intelReps) > 0 {
		if batch, ok := s.store.(intelDocBatchStore); ok {
			if err := batch.ReplaceIntelDocSectionsBatch(ctx, intelReps); err != nil {
				return err
			}
		} else if intel, ok := s.store.(intelStore); ok {
			for _, rep := range intelReps {
				if err := intel.ReplaceIntelDocSections(ctx, rep.Path, rep.Sections, rep.Mentions, rep.FTSRows); err != nil {
					return err
				}
			}
		}
	}

	noteMeta := make(map[string]NoteIndexMeta, len(works))
	for _, work := range works {
		indexerVersion := strings.TrimSpace(work.IndexerVersion)
		if indexerVersion == "" {
			indexerVersion = NoteIndexerVersion
		}
		if strings.TrimSpace(work.ContentHash) == "" || upsertResult.DroppedLabel(work.Path) {
			continue
		}
		noteMeta[work.Path] = NoteIndexMeta{
			ContentHash:    work.ContentHash,
			IndexerVersion: indexerVersion,
			Mtime:          work.Mtime,
		}
	}
	if len(noteMeta) > 0 {
		if batch, ok := s.store.(noteMetaBatchStore); ok {
			if err := batch.UpsertNoteMetadataBatch(ctx, noteMeta); err != nil {
				return err
			}
		}
	}

	if len(works) > 0 {
		s.invalidateAllFiles()
	}

	return nil
}
