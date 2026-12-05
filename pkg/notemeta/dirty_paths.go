package notemeta

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// DirtyPaths is the bounded selected-provider note-source discovery result used
// by validation projection. Scanned counts selected notes; no project/code roots
// participate.
type DirtyPaths struct {
	Changed   []string
	Deleted   []string
	Scanned   int
	NotesHash string
}

// discoverDirtyPaths compares authored source identity with persisted rows.
// The comparison needs path, content hash, mtime, and size only, so discovery
// never runs the provider projector and never retains note bytes.
func discoverDirtyPaths(ctx context.Context, vaultDef obsidian.VaultDefinition, store Store, formats noteformat.Runtime, identities []authoredSourceIdentity) (*DirtyPaths, error) {
	if store == nil {
		return nil, fmt.Errorf("note metadata store is required")
	}
	currentPaths := identityPaths(identities)
	currentByPath := make(map[string]authoredSourceIdentity, len(identities))
	for _, identity := range identities {
		path := strings.TrimSpace(identity.path.String())
		if path != "" {
			currentByPath[path] = identity
		}
	}
	persistedPaths, err := store.CurrentNoteMetadataPaths(ctx)
	if err != nil {
		return nil, err
	}
	allPaths := dedupeStrings(append(append([]string(nil), currentPaths...), persistedPaths...))
	persistedRows, err := store.CurrentNoteMetadataRowsByPaths(ctx, allPaths)
	if err != nil {
		return nil, err
	}
	state, err := store.GetNoteMetadataState(ctx)
	if err != nil {
		return nil, err
	}
	notesHash := notesHashFromIdentities(identities)
	currentStateHash, err := metadataStateHashWithSelectedProviders(vaultDef, notesHash, formats, currentPaths)
	if err != nil {
		return nil, err
	}
	result := &DirtyPaths{Scanned: len(currentPaths), NotesHash: currentStateHash}
	// A changed raw-note hash is expected when one note changes; row comparison
	// keeps the refresh exact. Expand every path only when the persisted state's
	// derivation/config fingerprint is itself stale for its stored raw hash.
	persistedStateHash, err := metadataStateHashWithSelectedProviders(vaultDef, state.RawNotesHash, formats, persistedPaths)
	if err != nil {
		return nil, err
	}
	forceAll := !state.Ready || state.NotesHash != persistedStateHash
	for _, notePath := range currentPaths {
		identity := currentByPath[notePath]
		row, ok := persistedRows[notePath]
		if forceAll || !ok || row.Projection.Status == semdb.NoteProjectionStatusStale || row.ContentHash != identity.contentHash || row.Mtime != identity.mtime || row.Size != identity.size {
			result.Changed = append(result.Changed, notePath)
		}
	}
	for _, notePath := range persistedPaths {
		if _, ok := currentByPath[notePath]; !ok {
			result.Deleted = append(result.Deleted, notePath)
		}
	}
	sort.Strings(result.Changed)
	sort.Strings(result.Deleted)
	return result, nil
}

func notesMatchPublishedState(ctx context.Context, vaultDef obsidian.VaultDefinition, store Store, formats noteformat.Runtime, state MetadataState, identities []authoredSourceIdentity) (bool, error) {
	if !state.Ready {
		return false, nil
	}
	currentPaths := identityPaths(identities)
	rawNotesHash := notesHashFromIdentities(identities)
	currentStateHash, err := metadataStateHashWithSelectedProviders(vaultDef, rawNotesHash, formats, currentPaths)
	if err != nil {
		return false, err
	}
	if currentStateHash != state.NotesHash {
		return false, nil
	}
	persistedPaths, err := store.CurrentNoteMetadataPaths(ctx)
	if err != nil {
		return false, err
	}
	present := make(map[string]struct{}, len(currentPaths))
	for _, notePath := range currentPaths {
		present[notePath] = struct{}{}
	}
	for _, notePath := range persistedPaths {
		if _, ok := present[notePath]; !ok {
			return false, nil
		}
	}
	return true, nil
}
