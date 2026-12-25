package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

const (
	exactNoteAvailabilityPollInterval = 250 * time.Millisecond
	// queryPublicationWait bounds how long one request holds its connection for
	// a pending publication. Clients hold the page and retry the 503.
	queryPublicationWait = time.Second
	// publicationReruns bounds how often one request starts over because the
	// index changed schema while it ran.
	publicationReruns = 3
)

var errOntologyUnavailable = errors.New("ontology is unavailable")

// errAnswerHasErrors marks an answer that carries GraphQL errors. It never
// leaves answerFromIndex.
var errAnswerHasErrors = errors.New("the answer has errors")

func answeredWithErrors(result ontologyquery.Result) error {
	if len(result.Errors) > 0 {
		return errAnswerHasErrors
	}
	return nil
}

// indexAdmission names which definitions may read the published index.
type indexAdmission int

const (
	// admitWait: no schema this server has can read the published rows for this
	// request yet.
	admitWait indexAdmission = iota
	// admitCurrent: the schema on disk built the published rows, or the read
	// needs none of them.
	admitCurrent
	// admitPrevious: a schema edit is not published yet, and the schema saved
	// with the rows answers the request.
	admitPrevious
)

func (a indexAdmission) String() string {
	return [...]string{"wait", "current", "previous"}[a]
}

// admittedIndex is one admission decision. Definitions, and nothing newer,
// must interpret everything the read loads from store.
type admittedIndex struct {
	admission indexAdmission
	defs      *ontologyDefinitions
	store     *semdb.Store
	// rewrite names the rewrite that produced the published rows.
	rewrite string
	// rowless reads load no published ontology row, so no publication can
	// change their schema.
	rowless bool
}

// indexRead is one request, tried against a set of definitions. It reports an
// error when they cannot answer it, and whether it reads published rows.
type indexRead struct {
	accept func(*ontologyDefinitions) (rowless bool, err error)
	// currentOnly reads show unsaved edits, which only the current schema can
	// interpret.
	currentOnly bool
}

// admitIndex decides once which definitions answer a read. The schema on disk
// wins when it built the published rows. Otherwise the schema saved with those
// rows answers if it accepts the read. Otherwise the read waits, unless the
// schema on disk rejects it too, in which case waiting cannot help.
func (s *Server) admitIndex(ctx context.Context, read indexRead) (admittedIndex, error) {
	admitted := admittedIndex{store: s.runtime.Intel()}
	current, currentErr := s.ontologyDefinitions()
	if currentErr == nil && current == nil {
		return admitted, errOntologyUnavailable
	}
	if currentErr == nil && current.exec == nil {
		currentErr = fmt.Errorf("ontology query schema is unavailable: %w", current.execErr)
	}
	published, publishedErr := loadOntologyPublication(ctx, admitted.store)
	admitted.rewrite = published.Rewrite
	if currentErr == nil {
		admitted.defs = current
		if publishedErr == nil && published.State.Ready && published.State.SchemaHash == current.schema.Hash &&
			published.State.MaterializationVersion == ontology.OntologyMaterializationVersion {
			admitted.admission = admitCurrent
			return admitted, nil
		}
		rowless, err := read.accept(current)
		if err == nil && rowless {
			admitted.admission, admitted.rowless = admitCurrent, true
			return admitted, nil
		}
		currentErr = err
	}
	if publishedErr != nil {
		return admitted, cmp.Or(currentErr, publishedErr)
	}
	if previous := s.previousDefinitions(ctx, admitted.store, published.Saved); previous != nil && !read.currentOnly {
		if rowless, err := read.accept(previous); err == nil {
			admitted.admission, admitted.defs, admitted.rowless = admitPrevious, previous, rowless
			return admitted, nil
		}
	}
	return admitted, currentErr
}

func loadOntologyPublication(ctx context.Context, store *semdb.Store) (semdb.OntologyPublication, error) {
	if store == nil {
		return semdb.OntologyPublication{}, nil
	}
	published, err := store.GetOntologyPublication(ctx)
	if err != nil {
		return published, fmt.Errorf("%w: load ontology publication: %v", errIndexInitializing, err)
	}
	if max(published.State.MaterializationVersion, published.Saved.MaterializationVersion) > ontology.OntologyMaterializationVersion {
		return published, fmt.Errorf("%w: %w", errIndexInitializing, ontology.ErrFutureOntologyMaterialization)
	}
	return published, nil
}

// awaitIndex repeats the admission decision until the read can run. A startup
// catch-up or a small schema edit usually publishes within the wait. A long
// rewrite does not, and its client retries when the index publishes.
func (s *Server) awaitIndex(ctx context.Context, read indexRead) (admittedIndex, error) {
	ctx, cancel := context.WithTimeout(ctx, queryPublicationWait)
	defer cancel()
	ticker := time.NewTicker(exactNoteAvailabilityPollInterval)
	defer ticker.Stop()
	for {
		admitted, err := s.admitIndex(ctx, read)
		if err != nil || admitted.admission != admitWait {
			return admitted, err
		}
		select {
		case <-ctx.Done():
			return admitted, fmt.Errorf("%w: the ontology schema is not published", errIndexInitializing)
		case <-ticker.C:
		}
	}
}

// stillPublished reports whether the index still holds rows for the admitted
// schema from the same rewrite, so everything the read loaded belongs to it.
func (s *Server) stillPublished(ctx context.Context, admitted admittedIndex) (bool, error) {
	if admitted.rowless || admitted.store == nil {
		return true, nil
	}
	published, err := loadOntologyPublication(ctx, admitted.store)
	if err != nil {
		return false, err
	}
	return published.RowsSchemaHash() == admitted.defs.schema.Hash && published.Rewrite == admitted.rewrite, nil
}

// answerFromIndex admits a read and runs it. A publication that replaces the
// admitted schema during the run discards the answer, or the error, and starts
// over, so one answer never combines a schema with another schema's rows.
//
// Some names, such as a filter's field, are arguments that only execution
// checks. So a failure from the previous index does not answer the read when
// the schema on disk accepts it: that read is admitted again with currentOnly.
func answerFromIndex[A, T any](ctx context.Context, s *Server, admit func(currentOnly bool) (A, admittedIndex, error), run func(A) (T, error)) (T, error) {
	var none T
	var previous struct {
		failed bool
		answer T
		err    error
	}
	for range publicationReruns {
		query, admitted, err := admit(previous.failed)
		if err != nil {
			if previous.failed && !errors.Is(err, errIndexInitializing) {
				return previous.answer, previous.err
			}
			return none, err
		}
		answer, runErr := run(query)
		failed := runErr != nil
		if errors.Is(runErr, errAnswerHasErrors) {
			runErr = nil
		}
		if runErr != nil && ctx.Err() != nil {
			return none, runErr
		}
		same, err := s.stillPublished(ctx, admitted)
		if err != nil {
			return none, err
		}
		if same && failed && admitted.admission == admitPrevious {
			previous.failed, previous.answer, previous.err = true, answer, runErr
			continue
		}
		if same {
			return answer, runErr
		}
	}
	return none, fmt.Errorf("%w: the ontology schema kept changing", errIndexInitializing)
}

// publishedDefinitions caches the compiled form of the schema saved in the
// index. The index stays the only source: the identity read with each admission
// decides whether the cached form still applies.
type publishedDefinitions struct {
	mu       sync.Mutex
	identity semdb.OntologySchemaIdentity
	defs     *ontologyDefinitions
}

// previousDefinitions returns the schema saved with the published rows, or nil
// when the index has none this binary can use.
func (s *Server) previousDefinitions(ctx context.Context, store *semdb.Store, saved semdb.OntologySchemaIdentity) *ontologyDefinitions {
	if store == nil || saved.SchemaHash == "" {
		return nil
	}
	cache := &s.publishedDefs
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.defs != nil && cache.identity == saved {
		return cache.defs
	}
	schema, err := ontology.LoadPublishedSchema(ctx, s.cfg.VaultPath, store, saved)
	if err != nil {
		return nil
	}
	exec, err := ontologyquery.BuildExecutableSchema(schema)
	if err != nil {
		return nil
	}
	cache.identity, cache.defs = saved, &ontologyDefinitions{schema: schema, exec: exec}
	return cache.defs
}

// preparedRead is a query prepared against one set of definitions.
type preparedRead struct {
	*ontologyquery.PreparedQuery
	// notePaths are the notes the query names when it reads only those, and
	// admittedPaths adds their other spellings.
	notePaths     []string
	admittedPaths map[string]struct{}
	// raw reads need the named notes' metadata and no ontology row.
	raw bool
}

// admittedQuery is a prepared query with the index that answers it.
type admittedQuery struct {
	admittedIndex
	prepared *ontologyquery.PreparedQuery
	snapshot *exactNoteReadSnapshot
}

type prepareQuery func(*ontologyDefinitions) (*ontologyquery.PreparedQuery, error)

// admitQuery waits until the index can answer a query, then returns the query
// prepared against the definitions that match it. A query that names its notes
// also waits for their rows.
func (s *Server) admitQuery(ctx context.Context, prepare prepareQuery, currentOnly bool) (admittedQuery, error) {
	ctx, cancel := context.WithTimeout(ctx, indexGateTimeout)
	defer cancel()
	links := paths.NewSymlinkCache()
	prepare = prepareOnce(prepare)
	read := indexRead{currentOnly: currentOnly, accept: func(defs *ontologyDefinitions) (bool, error) {
		prepared, err := s.prepareRead(prepare, defs, links)
		return prepared.raw || err == nil && prepared.Introspection, err
	}}
	// Decide before the startup gate, so a query no schema accepts fails at
	// once and a read that needs no ontology row skips the wait.
	first, err := s.admitIndex(ctx, read)
	if err != nil {
		return admittedQuery{}, err
	}
	query, err := s.prepareRead(prepare, first.defs, links)
	if err != nil {
		return admittedQuery{}, err
	}
	if query.Introspection && first.admission != admitWait {
		first.rowless = true
		return admittedQuery{admittedIndex: first, prepared: query.PreparedQuery}, nil
	}
	started := time.Now()
	ticker := time.NewTicker(exactNoteAvailabilityPollInterval)
	defer ticker.Stop()
	for {
		gate := s.runtime.WaitIndexReady
		if query.raw {
			gate = s.runtime.WaitNoteReadReady
		}
		if err := gate(ctx, indexGateTimeout); err != nil {
			return admittedQuery{}, fmt.Errorf("%w: %v", errIndexInitializing, err)
		}
		// Admit the schema before loading note facts: the wait can span a
		// publication, and earlier facts would describe the previous one.
		admitted, err := s.awaitIndex(ctx, read)
		if err != nil {
			return admittedQuery{}, err
		}
		if query, err = s.prepareRead(prepare, admitted.defs, links); err != nil {
			return admittedQuery{}, err
		}
		if !query.raw && !s.runtime.IndexReady() {
			continue
		}
		admitted.rowless = query.raw
		out := admittedQuery{admittedIndex: admitted, prepared: query.PreparedQuery}
		if len(query.notePaths) == 0 {
			return out, nil
		}
		if admitted.store != nil {
			facts, ready, err := s.selectedNotesReady(ctx, admitted, query, links)
			if err != nil {
				return admittedQuery{}, err
			}
			if ready {
				if query.raw {
					out.snapshot = &exactNoteReadSnapshot{admittedPaths: query.admittedPaths, facts: facts}
				}
				return out, nil
			}
		}
		// A note edited or added since the previous publication has no rows for
		// it until the rewrite ends.
		wait := preferredWait(ctx, indexGateTimeout)
		if admitted.admission == admitPrevious {
			wait = min(wait, queryPublicationWait)
		}
		if time.Since(started) >= wait {
			return admittedQuery{}, fmt.Errorf("%w: a selected note is not published", errIndexInitializing)
		}
		select {
		case <-ctx.Done():
			return admittedQuery{}, fmt.Errorf("%w: %v", errIndexInitializing, ctx.Err())
		case <-ticker.C:
		}
	}
}

// prepareOnce remembers each result for the few definitions one request tries.
func prepareOnce(prepare prepareQuery) prepareQuery {
	type result struct {
		prepared *ontologyquery.PreparedQuery
		err      error
	}
	results := map[*ontologyDefinitions]result{}
	return func(defs *ontologyDefinitions) (*ontologyquery.PreparedQuery, error) {
		out, ok := results[defs]
		if !ok {
			out.prepared, out.err = prepare(defs)
			results[defs] = out
		}
		return out.prepared, out.err
	}
}

func (s *Server) prepareRead(prepare prepareQuery, defs *ontologyDefinitions, links *paths.SymlinkCache) (preparedRead, error) {
	prepared, err := prepare(defs)
	if err != nil {
		return preparedRead{}, err
	}
	read := preparedRead{PreparedQuery: prepared}
	notePaths, raw := prepared.ExactNotePaths()
	if !raw {
		var selected bool
		if notePaths, selected = prepared.SelectedNotePaths(); !selected {
			return read, nil
		}
	}
	notePaths, admitted, err := s.canonicalExactNotePaths(notePaths)
	if err != nil {
		return preparedRead{}, err
	}
	for _, notePath := range notePaths {
		if !s.exactNotePathOwned(notePath, links) {
			return read, nil
		}
	}
	read.notePaths, read.admittedPaths, read.raw = notePaths, admitted, raw
	return read, nil
}

// selectedNotesReady reports whether every selected note has the rows the
// query reads, no longer exists, or does not parse and so gets no rows.
func (s *Server) selectedNotesReady(ctx context.Context, admitted admittedIndex, query preparedRead, links *paths.SymlinkCache) (semdb.DurableNoteFacts, bool, error) {
	facts, err := s.exactNoteFactsFromStore(ctx, admitted.store, query.notePaths, links)
	if err != nil {
		return facts, false, fmt.Errorf("%w: load exact note facts: %v", errIndexInitializing, err)
	}
	var pending []string
	for _, notePath := range query.notePaths {
		if _, available := facts.MetadataRows[notePath]; available {
			continue
		}
		if !s.runtime.IndexReady() {
			return facts, false, nil
		}
		if !s.exactNoteSourceMissing(notePath) {
			pending = append(pending, notePath)
		}
	}
	var fatal map[string]bool
	if len(pending) > 0 {
		if fatal, err = s.noteMetadata.SettledFatalPaths(ctx, admitted.store, pending, func(notePath string) (string, error) {
			return s.defaultOntologyNoteReader().GetContents(s.vaultDef(), notePath)
		}); err != nil {
			return facts, false, fmt.Errorf("%w: load unreadable notes: %v", errIndexInitializing, err)
		}
		for _, notePath := range pending {
			if !fatal[notePath] {
				return facts, false, nil
			}
		}
	}
	if query.raw {
		return facts, true, nil
	}
	catalogPaths, err := ontology.PublishedCatalogPaths(ctx, admitted.store, facts.MetadataRows, admitted.defs.schema.Hash)
	if err != nil {
		return facts, false, fmt.Errorf("%w: load selected nodes: %v", errIndexInitializing, err)
	}
	for _, notePath := range query.notePaths {
		if !catalogPaths[notePath] && !fatal[notePath] && !s.exactNoteSourceMissing(notePath) {
			return facts, false, nil
		}
	}
	return facts, true, nil
}

func (s *Server) exactNoteSourceMissing(notePath string) bool {
	reader := s.defaultOntologyNoteReader()
	if reader == nil {
		return false
	}
	_, err := reader.GetModTime(s.vaultDef(), notePath)
	return err != nil && (errors.Is(err, os.ErrNotExist) || err.Error() == obsidian.NoteDoesNotExistError)
}
