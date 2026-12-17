package publisher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

var (
	pinnedProjectionConfig = []byte("notes:\n  includes: [\"notes/**/*.md\"]\ncode: {enabled: false}\nnoteEmbeddings: {enabled: false}\ncodeEmbeddings: {enabled: false}\ncompression: {enabled: false}\nruntime: {autostart: false}\n")
	pinnedProjectionIgnore = []byte("/temp/\n")
)

func (p *Publisher) ensureProjectionLayout() error {
	rhizomeDir := filepath.Join(p.projRoot, ".rhizome")
	for _, folder := range []string{p.projRoot, rhizomeDir, p.projNotes, p.projTemp} {
		if err := ensurePrivateDirChecked(folder); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(p.projConfig); errors.Is(err, os.ErrNotExist) {
		if err := writePrivateFile(p.projConfig, pinnedProjectionConfig); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(p.projIgnore); errors.Is(err, os.ErrNotExist) {
		if err := writePrivateFile(p.projIgnore, pinnedProjectionIgnore); err != nil {
			return err
		}
	}
	return p.verifyProjectionFiles()
}

func (p *Publisher) verifyProjectionLayout() error {
	rhizomeDir := filepath.Join(p.projRoot, ".rhizome")
	for _, folder := range []string{p.projRoot, rhizomeDir, p.projNotes, p.projTemp} {
		if err := ensurePrivateDirChecked(folder); err != nil {
			return err
		}
	}
	return p.verifyProjectionFiles()
}

func (p *Publisher) verifyProjectionFiles() error {
	cfgData, err := readFileNoFollow(p.projConfig, 0)
	if err != nil {
		if errors.Is(err, ErrUnsafeConfig) {
			return err
		}
		return fmt.Errorf("%w: projection settings unavailable", ErrUnsafeConfig)
	}
	if !bytes.Equal(cfgData, pinnedProjectionConfig) {
		return fmt.Errorf("%w: unexpected projection settings", ErrUnsafeConfig)
	}
	ignData, err := readFileNoFollow(p.projIgnore, 0)
	if err != nil {
		if errors.Is(err, ErrUnsafeConfig) {
			return err
		}
		return fmt.Errorf("%w: projection ignore rules unavailable", ErrUnsafeConfig)
	}
	if !bytes.Equal(ignData, pinnedProjectionIgnore) {
		return fmt.Errorf("%w: unexpected projection ignore rules", ErrUnsafeConfig)
	}
	return nil
}

type pendingNoteWrite struct {
	entry TreeEntry
	data  []byte
}

func hasFileToDirSwap(stalePaths []string, toWrite []pendingNoteWrite) bool {
	if len(stalePaths) == 0 || len(toWrite) == 0 {
		return false
	}
	staleSet := make(map[string]struct{}, len(stalePaths))
	for _, s := range stalePaths {
		staleSet[s] = struct{}{}
	}
	for _, item := range toWrite {
		parts := strings.Split(item.entry.Path, "/")
		for depth := 1; depth < len(parts); depth++ {
			prefix := strings.Join(parts[:depth], "/")
			if _, conflict := staleSet[prefix]; conflict {
				return true
			}
		}
	}
	return false
}

func (p *Publisher) projectNotes(
	ctx context.Context,
	commit string,
	prevEntries map[string]hosted.Entry,
	watchBin string,
) ([]hosted.Entry, error) {
	entries, err := p.preflight(ctx, commit)
	if err != nil {
		return nil, err
	}
	if _, err := p.Sync(ctx, commit); err != nil {
		return nil, err
	}

	noteEntries := make([]TreeEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsProjectedNote() {
			noteEntries = append(noteEntries, e)
		}
	}
	sort.Slice(noteEntries, func(i, j int) bool {
		return noteEntries[i].ProjectionPath() < noteEntries[j].ProjectionPath()
	})

	lockCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	unlock, err := acquireFileLock(lockCtx, p.projLockPath, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unlock() }()

	if err := ensurePrivateDirChecked(p.projNotes); err != nil {
		return nil, err
	}
	existingFiles, existingSpecials, _, err := walkTreeEntries(p.projNotes, nil)
	if err != nil {
		return nil, err
	}
	if len(existingSpecials) > 0 {
		return nil, fmt.Errorf("%w: symlink or special file found inside projection/notes", ErrUnsafeConfig)
	}

	needFetch := make(map[string]int64, len(noteEntries))
	for _, entry := range noteEntries {
		needFetch[entry.OID] = entry.Size
	}
	blobsByOID, err := p.readBlobs(ctx, needFetch, p.mirror, "")
	if err != nil {
		return nil, err
	}

	currNotes := make(map[string]currNoteMeta, len(noteEntries))
	var toWrite []pendingNoteWrite

	for _, entry := range noteEntries {
		projPath := entry.ProjectionPath()
		blobBytes := blobsByOID[entry.OID]
		sum := sha256.Sum256(blobBytes)
		blobSHA := hex.EncodeToString(sum[:])
		currNotes[projPath] = currNoteMeta{oid: entry.OID, sha256: blobSHA, size: entry.Size}

		if _, exists := existingFiles[entry.Path]; exists {
			dst := filepath.Join(p.projNotes, filepath.FromSlash(entry.Path))
			diskSHA, diskSize, shaErr := sha256FileNoFollow(dst, p.limits.MaxNoteBytes)
			if shaErr != nil {
				return nil, shaErr
			}
			if diskSize == entry.Size && diskSHA == blobSHA {
				continue
			}
		}
		toWrite = append(toWrite, pendingNoteWrite{entry: entry, data: blobBytes})
	}

	assignedIDs, err := p.assignStableIDs(ctx, prevEntries, currNotes, commit, blobsByOID, existingFiles)
	if err != nil {
		return nil, err
	}

	targetRel := make(map[string]struct{}, len(noteEntries))
	for _, entry := range noteEntries {
		targetRel[entry.Path] = struct{}{}
	}
	var stalePaths []string
	for rel := range existingFiles {
		if _, keep := targetRel[rel]; !keep {
			stalePaths = append(stalePaths, rel)
		}
	}
	sort.Strings(stalePaths)
	// A full discovery hashes notes before loading their metadata. Never
	// let it straddle a multi-file change and mix two revisions.
	if err := p.beginProjection(ctx); err != nil {
		return nil, err
	}
	synced := false
	defer func() {
		if !synced {
			_ = p.stopWatcher()
		}
	}()
	for _, staleRel := range stalePaths {
		stalePath := filepath.Join(p.projNotes, filepath.FromSlash(staleRel))
		info, statErr := os.Lstat(stalePath)
		if statErr != nil {
			return nil, statErr
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: refusing to unlink non-regular file: %s", ErrUnsafeConfig, stalePath)
		}
		if err := os.Remove(stalePath); err != nil {
			return nil, err
		}
	}
	removeEmptyDirsUnder(p.projNotes)

	// Synchronize deletions before creating a directory at a formerly indexed file
	// path so projectionwatch drops the old file row while the path is absent.
	if hasFileToDirSwap(stalePaths, toWrite) {
		if err := p.syncWatcher(ctx, watchBin); err != nil {
			return nil, err
		}
		if err := p.beginProjection(ctx); err != nil {
			return nil, err
		}
	}

	for _, item := range toWrite {
		parts := strings.Split(item.entry.Path, "/")
		parent, err := ensureSafeSubdir(p.projNotes, parts[:len(parts)-1], 0o700)
		if err != nil {
			return nil, err
		}
		if err := atomicWriteBytes(filepath.Join(parent, parts[len(parts)-1]), item.data, 0o600); err != nil {
			return nil, err
		}
	}
	removeEmptyDirsUnder(p.projNotes)

	manifest := make([]hosted.Entry, 0, len(noteEntries))
	seenIDs := make(map[string]struct{}, len(noteEntries))
	for _, entry := range noteEntries {
		projPath := entry.ProjectionPath()
		meta := currNotes[projPath]
		noteID := assignedIDs[projPath]
		if _, dup := seenIDs[noteID]; dup {
			return nil, fmt.Errorf("publisher: duplicate note ID detected")
		}
		seenIDs[noteID] = struct{}{}
		manifest = append(manifest, hosted.Entry{
			Path:   projPath,
			SHA256: meta.sha256,
			ID:     noteID,
		})
	}
	if err := p.syncWatcher(ctx, watchBin); err != nil {
		return nil, err
	}
	synced = true
	return manifest, nil
}

func (p *Publisher) Build(ctx context.Context, revision string, published []hosted.Entry) (hosted.Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if p.isClosed() {
		return hosted.Snapshot{}, ErrClosed
	}
	prevEntries, err := validatePublishedManifest(published)
	if err != nil {
		return hosted.Snapshot{}, err
	}
	watchBin, err := p.resolveArtifactBin("projectionwatch")
	if err != nil {
		return hosted.Snapshot{}, err
	}
	sealBin, err := p.resolveArtifactBin("cloudseal")
	if err != nil {
		return hosted.Snapshot{}, err
	}

	p.buildMu.Lock()
	defer p.buildMu.Unlock()

	if p.isClosed() {
		return hosted.Snapshot{}, ErrClosed
	}
	if err := p.verifyProjectionLayout(); err != nil {
		return hosted.Snapshot{}, err
	}

	manifest, err := p.projectNotes(ctx, revision, prevEntries, watchBin)
	if err != nil {
		return hosted.Snapshot{}, err
	}
	key, ciphertext, err := p.runCloudSeal(ctx, sealBin, revision, manifest)
	if err != nil {
		return hosted.Snapshot{}, err
	}
	return hosted.Snapshot{
		Revision:   revision,
		Key:        key,
		Ciphertext: ciphertext,
		Manifest:   manifest,
	}, nil
}
