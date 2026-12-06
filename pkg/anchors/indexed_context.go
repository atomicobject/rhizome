package codeanchor

import (
	"encoding/json"
	"errors"
	"strings"
)

var ErrIndexedGraphSummaryMissing = errors.New("indexed graph summary is missing")

// IndexedCodeNoteLink is the narrow persisted code-to-note relationship used
// by bounded startup-context readers. Paths are vault-root-relative index keys.
type IndexedCodeNoteLink struct {
	CodePath  string `json:"codePath"`
	NotePath  string `json:"notePath"`
	Lang      string `json:"lang,omitempty"`
	Label     string `json:"label,omitempty"`
	Snippet   string `json:"snippet,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

// CodeNoteRefOccurrence stores one comment-level occurrence of a code-to-note
// reference inside doc_links.meta_json.
type CodeNoteRefOccurrence struct {
	Line      int    `json:"line,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Fragment  string `json:"fragment,omitempty"`
	RawTarget string `json:"raw,omitempty"`
	Snippet   string `json:"snippet,omitempty"`
}

// IndexedCodeNoteRef is one occurrence-level persisted code-to-note reference.
type IndexedCodeNoteRef struct {
	CodePath  string `json:"codePath"`
	NotePath  string `json:"notePath"`
	Lang      string `json:"lang,omitempty"`
	Line      int    `json:"line,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Fragment  string `json:"fragment,omitempty"`
	RawTarget string `json:"rawTarget,omitempty"`
	Snippet   string `json:"snippet,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

type docLinkOccurrencesPayload struct {
	Refs []CodeNoteRefOccurrence `json:"refs"`
}

// EncodeDocLinkOccurrences encodes comment-level code-to-note occurrences as
// {"refs":[...]} for doc_links.meta_json.
func EncodeDocLinkOccurrences(occurrences []CodeNoteRefOccurrence) (string, error) {
	if len(occurrences) == 0 {
		return "", nil
	}
	data, err := json.Marshal(docLinkOccurrencesPayload{Refs: occurrences})
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// DecodeDocLinkOccurrences decodes occurrence payloads stored in
// doc_links.meta_json. Legacy or non-occurrence payloads return nil.
func DecodeDocLinkOccurrences(metaJSON string) []CodeNoteRefOccurrence {
	metaJSON = strings.TrimSpace(metaJSON)
	if metaJSON == "" {
		return nil
	}
	var payload docLinkOccurrencesPayload
	if err := json.Unmarshal([]byte(metaJSON), &payload); err != nil {
		return nil
	}
	if len(payload.Refs) == 0 {
		return nil
	}
	return payload.Refs
}

// IndexedRationale is the bounded rationale projection used by startup
// context. Fingerprints and write-time metadata are intentionally omitted.
type IndexedRationale struct {
	ID        string        `json:"id"`
	CodePath  string        `json:"codePath"`
	SymbolFQN string        `json:"symbolFqn,omitempty"`
	Kind      RationaleKind `json:"kind"`
	Content   string        `json:"content"`
	StartLine int64         `json:"startLine"`
	EndLine   int64         `json:"endLine"`
}

// IndexedCodeEdge is a file-level summary of resolved code-intelligence
// relationships. Weight is the number of symbol-level edges in the group.
type IndexedCodeEdge struct {
	SourcePath string `json:"sourcePath"`
	TargetPath string `json:"targetPath"`
	Kind       string `json:"kind"`
	Weight     int    `json:"weight"`
}

// IndexedNoteMetadata is the bounded raw-note identity available to startup
// without reopening Markdown. Content remains filesystem-owned and omitted.
type IndexedNoteMetadata struct {
	Path      string `json:"path"`
	Title     string `json:"title,omitempty"`
	Mtime     int64  `json:"mtime,omitempty"`
	Size      int64  `json:"size,omitempty"`
	IndexedAt int64  `json:"indexedAt,omitempty"`
}

type IndexedGraphCommunity struct {
	ID            string `json:"id"`
	DocumentCount int    `json:"documentCount"`
	NoteCount     int    `json:"noteCount"`
	TopPath       string `json:"topPath,omitempty"`
}

type IndexedGraphSummary struct {
	DocumentCount int                     `json:"documentCount"`
	NoteCount     int                     `json:"noteCount"`
	OrphanCount   int                     `json:"orphanCount"`
	Communities   []IndexedGraphCommunity `json:"communities,omitempty"`
}

type IndexedOntologyTypeCount struct {
	TypeName string   `json:"typeName"`
	Count    int      `json:"count"`
	Examples []string `json:"examples,omitempty"`
}

// IndexedOntologySummary is a bounded summary of public, schema-backed note
// types. The ontology index publishes authored resolved note types to
// ontology_note_types; internal fallback catalog nodes are not part of it.
type IndexedOntologySummary struct {
	Available              bool                       `json:"available"`
	Ready                  bool                       `json:"ready"`
	SchemaHash             string                     `json:"schemaHash,omitempty"`
	MaterializationVersion int                        `json:"materializationVersion,omitempty"`
	LoadedAt               int64                      `json:"loadedAt,omitempty"`
	TotalNotes             int                        `json:"totalNotes"`
	TypedNotes             int                        `json:"typedNotes"`
	UntypedNotes           int                        `json:"untypedNotes"`
	TypeCounts             []IndexedOntologyTypeCount `json:"typeCounts,omitempty"`
}
