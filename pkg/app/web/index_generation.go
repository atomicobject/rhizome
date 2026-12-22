package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/atomicobject/rhizome/pkg/sourceownership"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// GenerationHeader carries the index generation on view-execution, catalog,
// and invocation responses (SPEC-0136 R4).
const GenerationHeader = "Rhizome-Generation"

// ValidationGenerationHeader carries the validation generation on responses
// whose data depends on validation state (SPEC-0136 R4).
const ValidationGenerationHeader = "Rhizome-Validation-Generation"

// indexGenerationState holds the parts of the index generation that do not
// change per request: the process epoch and the config component for servers
// without a live runtime.
type indexGenerationState struct {
	once         sync.Once
	epoch        string
	staticConfig string
}

// IndexGeneration returns the opaque index generation
// `epoch.writes.schema.views.config` (SPEC-0136 R4). Two values are compared
// for equality only. Every component is read before the caller executes its
// read, so data read afterwards is at least as new as the value. Validation
// writes and embedding passes never move IndexGeneration.
func (s *Server) IndexGeneration(ctx context.Context) string {
	generation, _ := s.indexGeneration(ctx)
	return generation
}

// indexGeneration also reports whether reads at the generation may use the
// read cache: not while a content store write is open, and not when the
// store's write generation could not be read.
func (s *Server) indexGeneration(ctx context.Context) (string, bool) {
	state := &s.generation
	state.once.Do(func() {
		var epoch [6]byte
		_, _ = rand.Read(epoch[:])
		state.epoch = hex.EncodeToString(epoch[:])
		state.staticConfig = configFilesHash(s.cfg.VaultPath)
	})
	writes, cacheable := s.writesGeneration(ctx)
	return fmt.Sprintf("%s.%s.%s.%s.%s", state.epoch, writes, s.schemaGeneration(), s.viewsGeneration(), s.configGeneration()), cacheable
}

// ValidationGeneration returns the opaque validation generation token
// (SPEC-0136 R4). Two values are compared for equality only.
func (s *Server) ValidationGeneration(ctx context.Context) string {
	generation, _ := s.validationGenerationToken(ctx)
	return generation
}

// validationGenerationToken combines this process's validation write sequence
// with validation_state's persisted revision (run generation, published
// generation, status, finished_at, and error/result digest), so in-process and
// cross-process runs, error transitions, snapshot publications, and
// invalidations are all witnessed. Reads are not cacheable while a validation
// write is open or when the store state cannot be read.
func (s *Server) validationGenerationToken(ctx context.Context) (string, bool) {
	sequence := semdb.ValidationWriteSequence()
	store := s.runtime.Intel()
	if store == nil {
		return fmt.Sprintf("%x-0-0", sequence), !semdb.ValidationWritesOpen(sequence)
	}
	rev, err := store.ValidationStateRevision(ctx)
	if err != nil {
		return fmt.Sprintf("%x-unwitnessed", sequence), false
	}
	return fmt.Sprintf("%x-%s", sequence, rev), !semdb.ValidationWritesOpen(sequence)
}

// writesGeneration combines this process's write sequence with the store's
// write generation, which store writes from other processes move too (note
// operations and validation projections can write the live database), while
// embedding writes, on their own connections, leave it alone. The sequence is
// read first, so a write that starts after it and commits before the counter
// is read only makes the label older than the data.
func (s *Server) writesGeneration(ctx context.Context) (string, bool) {
	sequence := semdb.WriteSequence()
	store := s.runtime.Intel()
	if store == nil {
		return fmt.Sprintf("%x-none", sequence), !semdb.WritesOpen(sequence)
	}
	counter, err := store.WriteGeneration(ctx)
	if err != nil {
		return fmt.Sprintf("%x-unwitnessed", sequence), false
	}
	return fmt.Sprintf("%x-%x", sequence, counter), !semdb.WritesOpen(sequence)
}

// setGenerationHeader writes the index generation read before the response's
// data, for handlers that answer with something other than GraphQL.
func setGenerationHeader(w http.ResponseWriter, generation string) {
	w.Header().Set(GenerationHeader, generation)
}

func setValidationGenerationHeader(w http.ResponseWriter, generation string) {
	if generation != "" {
		w.Header().Set(ValidationGenerationHeader, generation)
	}
}

func (s *Server) schemaGeneration() string {
	defs, err := s.ontologyDefinitions()
	switch {
	case err != nil:
		return "error"
	case defs == nil || defs.schema == nil:
		return "none"
	}
	return shortHash(defs.schema.SourceHash)
}

// viewsGeneration stamps every views folder, flat and module, by name, size,
// and modification time, so any definition or view file change shows. While
// an event stream keeps the views poller running, it is the poller's latest
// stamp, so a change moves the generation when views.changed announces it.
func (s *Server) viewsGeneration() string {
	stamp := s.viewWatch.stamp.Load()
	if stamp == nil {
		whole := s.viewRootsStamp(nil)
		stamp = &whole
	}
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(*stamp))
	return fmt.Sprintf("%x", hash.Sum64())
}

func (s *Server) configGeneration() string {
	if s.runtime != nil && s.runtime.Live != nil {
		if generation := s.runtime.Live.Snapshot().ConfigGeneration; generation != "" {
			return generation
		}
	}
	// Ownership is read directly on each request even without a live runtime.
	// Other configuration keeps its startup hash until a runtime reloads it.
	return s.generation.staticConfig + "-" + sourceownership.Generation(s.cfg.VaultPath)
}

func configFilesHash(vaultPath string) string {
	hash := sha256.New()
	for _, rel := range []string{".rhizome/config.yml", ".rhizome/ignore", ".obsidianignore"} {
		data, _ := os.ReadFile(filepath.Join(vaultPath, filepath.FromSlash(rel)))
		fmt.Fprintf(hash, "%s %d\n", rel, len(data))
		hash.Write(data)
	}
	return hex.EncodeToString(hash.Sum(nil))[:12]
}

func shortHash(value string) string {
	if len(value) > 12 {
		return value[:12]
	}
	if value == "" {
		return "none"
	}
	return value
}
