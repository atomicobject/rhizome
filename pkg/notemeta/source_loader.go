package notemeta

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// authoredSourceIdentity captures a note's canonical path, claiming provider,
// content digest, byte length, and mtime without retaining raw note bytes.
type authoredSourceIdentity struct {
	path        paths.NotePath
	format      noteformat.FormatID
	contentHash string
	size        int64
	mtime       int64
}

type identityStreamState struct {
	hasher hash.Hash
	buf    []byte
	sum    [sha256.Size]byte
}

func newIdentityStreamState() *identityStreamState {
	return &identityStreamState{
		hasher: sha256.New(),
		buf:    make([]byte, 32*1024),
	}
}

// loadAuthoredSourceIdentities inventories and hashes every selected note
// without retaining file bytes across notes or running provider projections.
// Direct filesystem readers stream each file through a bounded worker buffer.
func (i Indexer) loadAuthoredSourceIdentities(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, needModTime bool) ([]authoredSourceIdentity, error) {
	if noteMgr == nil {
		return nil, fmt.Errorf("note reader is required")
	}
	formats, err := i.runtime()
	if err != nil {
		return nil, err
	}
	if provider, ok := noteMgr.(cacheEntriesProvider); ok {
		entries, err := provider.EntriesSnapshot(ctx)
		if err == nil {
			return authoredSourceIdentitiesFromCacheEntries(ctx, formats, entries)
		}
	}
	pathsList, err := noteMgr.GetNotesList(vaultDef)
	if err != nil {
		return nil, err
	}
	pathsList = dedupeStrings(pathsList)
	_, isDiskReader := noteMgr.(*obsidian.Note)
	var vaultPaths paths.VaultPaths
	canStreamDisk := false
	if isDiskReader {
		if vp, vpErr := paths.NewVaultPaths(vaultDef.BasePath()); vpErr == nil && vp.Root() != "" {
			vaultPaths = vp
			canStreamDisk = true
		}
	}
	identities, err := loadBoundedWithState(ctx, len(pathsList), newIdentityStreamState, func(index int, state *identityStreamState) (authoredSourceIdentity, error) {
		notePath := pathsList[index]
		if canStreamDisk {
			if abs, ok := resolveDiskNotePath(vaultPaths, vaultDef, notePath); ok {
				return streamDiskAuthoredSourceIdentity(formats, notePath, abs, needModTime, state)
			}
		}
		return readAuthoredSourceIdentity(formats, vaultDef, noteMgr, notePath, needModTime, state)
	})
	if err != nil {
		return nil, err
	}
	sortAuthoredSourceIdentities(identities)
	return identities, nil
}

func authoredSourceIdentitiesFromCacheEntries(ctx context.Context, formats noteformat.Runtime, entries []cache.Entry) ([]authoredSourceIdentity, error) {
	selected := make([]cache.Entry, 0, len(entries))
	for _, entry := range entries {
		if strings.TrimSpace(entry.Path) == "" {
			continue
		}
		selected = append(selected, entry)
	}
	identities, err := loadBoundedWithState(ctx, len(selected), newIdentityStreamState, func(index int, state *identityStreamState) (authoredSourceIdentity, error) {
		entry := selected[index]
		return authoredSourceIdentityFromString(formats, entry.Path, entry.Content, entry.ModTime.Unix(), state)
	})
	if err != nil {
		return nil, err
	}
	sortAuthoredSourceIdentities(identities)
	return identities, nil
}

func resolveDiskNotePath(vaultPaths paths.VaultPaths, cfg obsidian.VaultDefinition, notePath string) (paths.AbsPath, bool) {
	rel, err := vaultPaths.RelNotePathStrict(notePath)
	if err != nil || rel == "" {
		return "", false
	}
	ext := filepath.Ext(rel.String())
	admitted := obsidian.IsDefaultNoteExtension(ext)
	if cfg.IsCollection() {
		admitted = strings.EqualFold(ext, ".md") || obsidian.NotePathMatchesIncludes(cfg, rel.String())
	}
	if !admitted {
		return "", false
	}
	abs, err := vaultPaths.AbsNotePath(rel)
	if err != nil || abs == "" {
		return "", false
	}
	return abs, true
}

func streamDiskAuthoredSourceIdentity(formats noteformat.Runtime, notePath string, abs paths.AbsPath, needModTime bool, state *identityStreamState) (authoredSourceIdentity, error) {
	canonical, provider, err := resolveSourceProvider(formats, notePath)
	if err != nil {
		return authoredSourceIdentity{}, err
	}
	f, err := os.Open(abs.String())
	if err != nil {
		return authoredSourceIdentity{}, fmt.Errorf("read note %s: %w", notePath, err)
	}
	defer func() { _ = f.Close() }()

	state.hasher.Reset()
	size, err := io.CopyBuffer(state.hasher, f, state.buf)
	if err != nil {
		return authoredSourceIdentity{}, fmt.Errorf("read note %s: %w", notePath, err)
	}
	var mtime int64
	if needModTime {
		info, statErr := f.Stat()
		if statErr != nil {
			return authoredSourceIdentity{}, fmt.Errorf("stat note %s: %w", notePath, statErr)
		}
		mtime = info.ModTime().Unix()
	}
	sum := state.hasher.Sum(state.sum[:0])
	return authoredSourceIdentity{
		path:        canonical,
		format:      provider.Descriptor().ID,
		contentHash: hex.EncodeToString(sum),
		size:        size,
		mtime:       mtime,
	}, nil
}

func readAuthoredSourceIdentity(formats noteformat.Runtime, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, notePath string, needModTime bool, state *identityStreamState) (authoredSourceIdentity, error) {
	content, err := noteMgr.GetContents(vaultDef, notePath)
	if err != nil {
		return authoredSourceIdentity{}, fmt.Errorf("read note %s: %w", notePath, err)
	}
	var mtime int64
	if needModTime {
		modTime, err := noteMgr.GetModTime(vaultDef, notePath)
		if err != nil {
			return authoredSourceIdentity{}, fmt.Errorf("stat note %s: %w", notePath, err)
		}
		mtime = modTime.Unix()
	}
	return authoredSourceIdentityFromString(formats, notePath, content, mtime, state)
}

func authoredSourceIdentityFromString(formats noteformat.Runtime, rawPath, content string, mtime int64, state *identityStreamState) (authoredSourceIdentity, error) {
	canonical, provider, err := resolveSourceProvider(formats, rawPath)
	if err != nil {
		return authoredSourceIdentity{}, err
	}
	state.hasher.Reset()
	_, _ = io.WriteString(state.hasher, content)
	sum := state.hasher.Sum(state.sum[:0])
	return authoredSourceIdentity{
		path:        canonical,
		format:      provider.Descriptor().ID,
		contentHash: hex.EncodeToString(sum),
		size:        int64(len(content)),
		mtime:       mtime,
	}, nil
}

func resolveSourceProvider(formats noteformat.Runtime, rawPath string) (paths.NotePath, noteformat.Provider, error) {
	notePath, err := paths.CleanNotePath(rawPath)
	if err != nil {
		return "", nil, fmt.Errorf("canonical note path %q: %w", rawPath, err)
	}
	provider, ok := formats.ProviderForPath(paths.RelPath(notePath))
	if !ok {
		return "", nil, fmt.Errorf("no note format provider claims %q", notePath)
	}
	return notePath, provider, nil
}

// authoredSource canonicalizes the path, selects the claiming provider, and
// snapshots bytes plus filesystem facts. It never projects.
func (i Indexer) authoredSource(path, content string, mtime int64) (noteformat.AuthoredSource, error) {
	formats, err := i.runtime()
	if err != nil {
		return noteformat.AuthoredSource{}, err
	}
	notePath, err := paths.CleanNotePath(path)
	if err != nil {
		return noteformat.AuthoredSource{}, fmt.Errorf("canonical note path %q: %w", path, err)
	}
	provider, ok := formats.ProviderForPath(paths.RelPath(notePath))
	if !ok {
		return noteformat.AuthoredSource{}, fmt.Errorf("no note format provider claims %q", notePath)
	}
	source, err := noteformat.NewAuthoredSource(notePath, provider.Descriptor(), []byte(content), mtime)
	if err != nil {
		return noteformat.AuthoredSource{}, fmt.Errorf("create authored source %q: %w", notePath, err)
	}
	return source, nil
}

func sortAuthoredSourceIdentities(identities []authoredSourceIdentity) {
	sort.SliceStable(identities, func(left, right int) bool {
		return identities[left].path.String() < identities[right].path.String()
	})
}

func identityPaths(identities []authoredSourceIdentity) []string {
	out := make([]string, 0, len(identities))
	for _, identity := range identities {
		if path := strings.TrimSpace(identity.path.String()); path != "" {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return dedupeStrings(out)
}

// notesHashFromIdentities must stay digest-for-digest identical to the
// note-entry and cache-entry hashes; freshness comparisons span all three.
func notesHashFromIdentities(identities []authoredSourceIdentity) string {
	var aggregate noteSetDigest
	for _, identity := range identities {
		path := strings.TrimSpace(identity.path.String())
		if path == "" {
			continue
		}
		aggregate.Add(path, identity.contentHash)
	}
	return aggregate.String()
}

// loadBounded preserves input order while bounding concurrent filesystem and
// projector work to the current Go scheduler parallelism. The caller supplies
// authored paths in deterministic order; results keep those exact positions
// regardless of completion order.
func loadBounded[T any](ctx context.Context, count int, load func(int) (T, error)) ([]T, error) {
	return loadBoundedWithState(ctx, count, func() struct{} { return struct{}{} }, func(index int, _ struct{}) (T, error) {
		return load(index)
	})
}

func loadBoundedWithState[T any, S any](ctx context.Context, count int, newState func() S, load func(int, S) (T, error)) ([]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, nil
	}
	workerCount := runtime.GOMAXPROCS(0)
	if workerCount < 1 {
		workerCount = 1
	}
	if workerCount > count {
		workerCount = count
	}

	type loadJob struct{ index int }
	type loadResult struct {
		index int
		value T
		err   error
	}

	loadCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan loadJob)
	results := make(chan loadResult, workerCount)
	var workers sync.WaitGroup
	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			state := newState()
			for {
				select {
				case <-loadCtx.Done():
					return
				case job, ok := <-jobs:
					if !ok {
						return
					}
					value, err := load(job.index, state)
					select {
					case results <- loadResult{index: job.index, value: value, err: err}:
					case <-loadCtx.Done():
						return
					}
					if err != nil {
						return
					}
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for index := range count {
			select {
			case jobs <- loadJob{index: index}:
			case <-loadCtx.Done():
				return
			}
		}
	}()
	go func() {
		workers.Wait()
		close(results)
	}()

	out := make([]T, count)
	var firstErr error
	for result := range results {
		if result.err != nil {
			if firstErr == nil {
				firstErr = result.err
				cancel()
			}
			continue
		}
		out[result.index] = result.value
	}
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
