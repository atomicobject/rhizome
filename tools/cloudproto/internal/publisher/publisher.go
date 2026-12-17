package publisher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	StatusClean    = "clean"
	StatusDirty    = "dirty"
	StatusDiverged = "diverged"

	DefaultMaxPathBytes   = 512
	DefaultMaxPathDepth   = 32
	DefaultMaxBlobBytes   = 4 << 20
	DefaultMaxNoteBytes   = 4 << 20
	DefaultMaxTreeEntries = 65536
	DefaultMaxNoteCount   = 65536
	DefaultMaxTreeBytes   = 128 << 20
)

var (
	ErrUnsafeTree   = errors.New("publisher: unsafe tree")
	ErrUnsafeConfig = errors.New("publisher: unsafe configuration")
	ErrLocked       = errors.New("publisher: checkout locked")
	ErrInvalidInput = errors.New("publisher: invalid input")
	ErrClosed       = errors.New("publisher: closed")
)

var _ hosted.Publisher = (*Publisher)(nil)

type TreeLimits struct {
	MaxPathBytes   int
	MaxPathDepth   int
	MaxBlobBytes   int64
	MaxNoteBytes   int64
	MaxTreeEntries int
	MaxNoteCount   int
	MaxTreeBytes   int64
}

func DefaultLimits() TreeLimits {
	return TreeLimits{
		MaxPathBytes:   DefaultMaxPathBytes,
		MaxPathDepth:   DefaultMaxPathDepth,
		MaxBlobBytes:   DefaultMaxBlobBytes,
		MaxNoteBytes:   DefaultMaxNoteBytes,
		MaxTreeEntries: DefaultMaxTreeEntries,
		MaxNoteCount:   DefaultMaxNoteCount,
		MaxTreeBytes:   DefaultMaxTreeBytes,
	}
}

func normalizeLimits(l TreeLimits) TreeLimits {
	d := DefaultLimits()
	if l.MaxPathBytes <= 0 {
		l.MaxPathBytes = d.MaxPathBytes
	}
	if l.MaxPathDepth <= 0 {
		l.MaxPathDepth = d.MaxPathDepth
	}
	if l.MaxBlobBytes <= 0 {
		l.MaxBlobBytes = d.MaxBlobBytes
	}
	if l.MaxNoteBytes <= 0 {
		l.MaxNoteBytes = d.MaxNoteBytes
	}
	if l.MaxTreeEntries <= 0 {
		l.MaxTreeEntries = d.MaxTreeEntries
	}
	if l.MaxNoteCount <= 0 {
		l.MaxNoteCount = d.MaxNoteCount
	}
	if l.MaxTreeBytes <= 0 {
		l.MaxTreeBytes = d.MaxTreeBytes
	}
	return l
}

type Options struct {
	Limits        TreeLimits
	GitBin        string
	WatchInterval time.Duration
}

type Observation struct {
	Status       string
	Head         string
	OriginHead   string
	Reasons      []string
	ChangedPaths []string
	ObservedAt   time.Time
}

type SyncResult struct {
	Updated bool
	Status  string
	Head    string
	Target  string
	Reason  string
}

type Publisher struct {
	root         string
	checkoutRoot string
	mirror       string
	branch       string
	artifactsDir string
	vault        string
	limits       TreeLimits
	gitBin       string
	falseBin     string

	envHome      string
	envXDG       string
	envTmp       string
	emptyHooks   string
	stateDir     string
	retainedDir  string
	tree         string
	lockPath     string
	projLockPath string
	baselinePath string

	projRoot   string
	projNotes  string
	projTemp   string
	projConfig string
	projIgnore string

	cacheMu          sync.Mutex
	auditedConfigSHA map[string]string
	headTreeCache    map[string]map[string]headBlobMeta

	buildMu   sync.Mutex
	watcherMu sync.Mutex
	watcher   *projectionWatcher
	closedMu  sync.Mutex
	closed    bool

	watchInterval time.Duration
	watchMu       sync.Mutex
	watchNotify   chan struct{}
	watchCancel   context.CancelFunc
	watchDone     chan struct{}
	watchCBs      []func(Observation)
	lastObs       *Observation

	beforeMergeHook  func()
	saveBaselineHook func(head string, files map[string]string) error
}

type headBlobMeta struct {
	mode string
	oid  string
	size int64
}

func New(root, mirror, branch, artifactsDir, vault string) (*Publisher, error) {
	return NewWithOptions(root, mirror, branch, artifactsDir, vault, Options{})
}

func NewWithOptions(root, mirror, branch, artifactsDir, vault string, opts Options) (*Publisher, error) {
	if err := validateBranchName(branch); err != nil {
		return nil, err
	}
	if err := validateVaultLabel(vault); err != nil {
		return nil, err
	}
	resolvedMirror, err := validateLocalDirArg(mirror, "mirror", true)
	if err != nil {
		return nil, err
	}
	resolvedRoot, err := validateLocalDirArg(root, "root", false)
	if err != nil {
		return nil, err
	}
	if pathsOverlap(resolvedRoot, resolvedMirror) {
		return nil, fmt.Errorf("%w: root and mirror must not overlap", ErrUnsafeConfig)
	}
	resolvedArtifacts, err := validateLocalDirArg(artifactsDir, "artifactsDir", true)
	if err != nil {
		return nil, err
	}
	gitBin, err := resolveGitBin(opts.GitBin, []string{resolvedRoot, resolvedMirror})
	if err != nil {
		return nil, err
	}

	watchInterval := opts.WatchInterval
	if watchInterval <= 0 {
		watchInterval = 50 * time.Millisecond
	}

	if err := mkdirPrivate(resolvedRoot); err != nil {
		return nil, err
	}
	checkoutRoot := filepath.Join(resolvedRoot, "checkout")
	envDir := filepath.Join(checkoutRoot, ".env")
	p := &Publisher{
		root:             resolvedRoot,
		checkoutRoot:     checkoutRoot,
		mirror:           resolvedMirror,
		branch:           branch,
		artifactsDir:     resolvedArtifacts,
		vault:            vault,
		limits:           normalizeLimits(opts.Limits),
		gitBin:           gitBin,
		falseBin:         resolveFalseBin(),
		envHome:          filepath.Join(envDir, "home"),
		envXDG:           filepath.Join(envDir, "xdg"),
		envTmp:           filepath.Join(envDir, "tmp"),
		emptyHooks:       filepath.Join(envDir, "hooks"),
		stateDir:         filepath.Join(checkoutRoot, "state"),
		retainedDir:      filepath.Join(checkoutRoot, "retained"),
		tree:             filepath.Join(checkoutRoot, "tree"),
		lockPath:         filepath.Join(checkoutRoot, ".checkout.lock"),
		projLockPath:     filepath.Join(checkoutRoot, "state", "projection.lock"),
		baselinePath:     filepath.Join(checkoutRoot, "state", "clean_baseline.json"),
		projRoot:         filepath.Join(resolvedRoot, "projection"),
		projNotes:        filepath.Join(resolvedRoot, "projection", "notes"),
		projTemp:         filepath.Join(resolvedRoot, "projection", "temp"),
		projConfig:       filepath.Join(resolvedRoot, "projection", ".rhizome", "config.yml"),
		projIgnore:       filepath.Join(resolvedRoot, "projection", ".rhizome", "ignore"),
		auditedConfigSHA: make(map[string]string),
		headTreeCache:    make(map[string]map[string]headBlobMeta),
		watchInterval:    watchInterval,
		watchNotify:      make(chan struct{}),
	}

	for _, dir := range []string{
		p.checkoutRoot, envDir, p.envHome, p.envXDG, p.envTmp,
		p.emptyHooks, p.stateDir, p.retainedDir,
	} {
		if err := mkdirPrivate(dir); err != nil {
			return nil, err
		}
	}
	if err := p.ensureProjectionLayout(); err != nil {
		return nil, err
	}

	ctx := context.Background()
	if err := p.verifyOriginBare(ctx); err != nil {
		return nil, err
	}
	if err := p.ensureWorkingTree(ctx); err != nil {
		return nil, err
	}
	p.startTreeWatcher()
	return p, nil
}

func (p *Publisher) Tree() string          { return p.tree }
func (p *Publisher) ProjectionDir() string { return p.projRoot }
func (p *Publisher) LockPath() string      { return p.lockPath }

func (p *Publisher) Status(ctx context.Context) (string, error) {
	obs, err := p.Observe(ctx)
	if err != nil {
		return "", err
	}
	return obs.Status, nil
}

func (p *Publisher) WatcherPID() int {
	p.watcherMu.Lock()
	defer p.watcherMu.Unlock()
	if p.watcher == nil || p.watcher.isExited() || p.watcher.cmd == nil || p.watcher.cmd.Process == nil {
		return 0
	}
	return p.watcher.cmd.Process.Pid
}

func (p *Publisher) RetainedTrees() ([]string, error) {
	entries, err := os.ReadDir(p.retainedDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		out = append(out, filepath.Join(p.retainedDir, entry.Name()))
	}
	sort.Strings(out)
	return out, nil
}

func (p *Publisher) Close() error {
	p.closedMu.Lock()
	already := p.closed
	p.closed = true
	p.closedMu.Unlock()
	if already {
		return nil
	}
	p.stopTreeWatcher()
	p.buildMu.Lock()
	defer p.buildMu.Unlock()
	return p.stopWatcher()
}

func (p *Publisher) isClosed() bool {
	p.closedMu.Lock()
	defer p.closedMu.Unlock()
	return p.closed
}

func (p *Publisher) AcquireWriterLock(ctx context.Context, blocking bool) (func() error, error) {
	return acquireFileLock(ctx, p.lockPath, blocking)
}

var (
	processLocksMu sync.Mutex
	processLocks   = map[string]chan struct{}{}
)

func getProcessLock(lockPath string) chan struct{} {
	resolved, err := evalSymlinksPreserveMissing(lockPath)
	if err != nil {
		resolved = filepath.Clean(lockPath)
	}
	processLocksMu.Lock()
	defer processLocksMu.Unlock()
	ch, ok := processLocks[resolved]
	if !ok {
		ch = make(chan struct{}, 1)
		processLocks[resolved] = ch
	}
	return ch
}

func acquireFileLock(ctx context.Context, lockPath string, blocking bool) (func() error, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sem := getProcessLock(lockPath)
	if blocking {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: exclusive lock timed out: %s", ErrLocked, lockPath)
		}
	} else {
		select {
		case sem <- struct{}{}:
		default:
			return nil, fmt.Errorf("%w: exclusive lock busy: %s", ErrLocked, lockPath)
		}
	}

	f, err := lockOSFile(ctx, lockPath, blocking)
	if err != nil {
		<-sem
		return nil, err
	}
	var once sync.Once
	release := func() error {
		var relErr error
		once.Do(func() {
			relErr = unlockOSFile(f)
			<-sem
		})
		return relErr
	}
	return release, nil
}
