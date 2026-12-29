package repoexec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/appbundle"
	"github.com/atomicobject/rhizome/pkg/fileio"
	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
)

const (
	OverrideModeDevApp     = "dev-app"
	OverrideModeApp        = "app"
	OverrideModeExecutable = "executable"

	overrideStoreDirName = "local-overrides"
	overrideRecordLimit  = 64 << 10
)

// Resolve the OS account home independently of HOME so repository dotenv files
// can never redirect the local-override store.
var (
	overrideOSHome, overrideOSHomeErr = func() (string, error) {
		account, err := user.Current()
		if err != nil {
			return "", fmt.Errorf("resolve operating-system user: %w", err)
		}
		home := strings.TrimSpace(account.HomeDir)
		if home == "" || !filepath.IsAbs(home) {
			return "", errors.New("operating-system user home is unavailable")
		}
		return filepath.Clean(home), nil
	}()

	overrideStoreMu     sync.RWMutex
	overrideStoreCustom *OverrideStore
)

// LocalOverride records a user-local, per-worktree executable choice stored
// outside the repository under ~/.config/rhizome/local-overrides/. Both Desktop
// and CLI read it so they stay aligned without mutating .rhizome/config.yml.
type LocalOverride struct {
	Version    int    `json:"version"`
	Checkout   string `json:"checkout"`
	Mode       string `json:"mode"`
	AppRoot    string `json:"appRoot,omitempty"`
	Executable string `json:"executable,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"`
}

// OverrideMissingError reports that a worktree's saved local override points to
// an executable or app installation that is currently unavailable. Callers must
// surface it rather than silently falling back to an older release pin.
type OverrideMissingError struct {
	Checkout string
	Override LocalOverride
	Target   string
}

func (p Plan) missingOverrideError() *OverrideMissingError {
	return &OverrideMissingError{
		Checkout: p.Override.Checkout,
		Override: *p.Override,
		Target:   p.OverrideTarget,
	}
}

func (e *OverrideMissingError) Error() string {
	target := e.Target
	if target == "" {
		target = e.Override.Executable
	}
	if target == "" {
		target = e.Override.AppRoot
	}
	switch e.Override.Mode {
	case OverrideModeDevApp:
		if target != "" {
			return fmt.Sprintf("local override for %s selects Rhizome Dev (%s), which is missing; reinstall Rhizome Dev or run `rzm use default` to restore the repository default", e.Checkout, target)
		}
		return fmt.Sprintf("local override for %s selects Rhizome Dev, which is not installed; install Rhizome Dev or run `rzm use default` to restore the repository default", e.Checkout)
	case OverrideModeApp:
		if target != "" {
			return fmt.Sprintf("local override for %s selects Rhizome (%s), which is missing; reinstall Rhizome or run `rzm use default` to restore the repository default", e.Checkout, target)
		}
		return fmt.Sprintf("local override for %s selects Rhizome, which is not installed; install Rhizome or run `rzm use default` to restore the repository default", e.Checkout)
	default:
		return fmt.Sprintf("local override for %s selects %s, which is missing or not executable; rebuild it or run `rzm use default` to restore the repository default", e.Checkout, target)
	}
}

// OverrideStore manages user-local per-worktree executable overrides outside
// the repository. Each canonical checkout path has an independent record with
// no inheritance across linked Git worktrees.
type OverrideStore struct {
	Dir string
}

// DefaultOverrideStore returns the user-local override store.
func DefaultOverrideStore() (OverrideStore, error) {
	overrideStoreMu.RLock()
	custom := overrideStoreCustom
	overrideStoreMu.RUnlock()
	if custom != nil {
		return *custom, nil
	}
	if overrideOSHomeErr != nil {
		return OverrideStore{}, overrideOSHomeErr
	}
	return OverrideStore{Dir: filepath.Join(overrideOSHome, ".config", "rhizome", overrideStoreDirName)}, nil
}

// SetOverrideStoreForTesting replaces the default override store and returns a
// cleanup function that restores the previous store.
func SetOverrideStoreForTesting(store OverrideStore) func() {
	overrideStoreMu.Lock()
	prev := overrideStoreCustom
	overrideStoreCustom = &store
	overrideStoreMu.Unlock()
	return func() {
		overrideStoreMu.Lock()
		overrideStoreCustom = prev
		overrideStoreMu.Unlock()
	}
}

func (s OverrideStore) validate() error {
	if strings.TrimSpace(s.Dir) == "" || !filepath.IsAbs(s.Dir) {
		return errors.New("override store directory must be an absolute path")
	}
	return nil
}

func (s OverrideStore) recordPath(canonicalCheckout string) string {
	sum := sha256.Sum256([]byte(canonicalCheckout))
	return filepath.Join(s.Dir, hex.EncodeToString(sum[:])+".json")
}

// Get reads the override for checkout (strictly per-worktree, no inheritance).
// Returns (nil, nil) when no override exists.
func (s OverrideStore) Get(checkout string) (*LocalOverride, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	canonical, err := repositorytrust.CanonicalCheckout(checkout)
	if err != nil {
		return nil, nil
	}
	return s.readRecord(s.recordPath(canonical), canonical)
}

func (s OverrideStore) readRecord(path, expectedCheckout string) (*LocalOverride, error) {
	file, err := fileio.OpenRead(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, overrideRecordLimit+1))
	if err != nil || len(data) > overrideRecordLimit {
		return nil, fmt.Errorf("local override record %s could not be read", path)
	}
	var rec LocalOverride
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return nil, fmt.Errorf("invalid local override record %s: %w", path, err)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("invalid local override record %s: trailing data", path)
	}
	if err := validateOverrideRecord(rec); err != nil {
		return nil, fmt.Errorf("invalid local override record %s: %w", path, err)
	}
	if expectedCheckout != "" && !SamePath(rec.Checkout, expectedCheckout) {
		return nil, nil
	}
	return &rec, nil
}

func validateOverrideRecord(rec LocalOverride) error {
	if rec.Version != 1 {
		return fmt.Errorf("unsupported version %d", rec.Version)
	}
	if strings.TrimSpace(rec.Checkout) == "" || !filepath.IsAbs(rec.Checkout) {
		return errors.New("checkout must be an absolute path")
	}
	switch rec.Mode {
	case OverrideModeDevApp, OverrideModeApp:
		if rec.AppRoot != "" && !filepath.IsAbs(rec.AppRoot) {
			return errors.New("appRoot must be an absolute path")
		}
		if rec.Executable != "" {
			return errors.New("executable must be empty for app override modes")
		}
	case OverrideModeExecutable:
		if strings.TrimSpace(rec.Executable) == "" || !filepath.IsAbs(rec.Executable) {
			return errors.New("executable must be an absolute path")
		}
		if rec.AppRoot != "" {
			return errors.New("appRoot must be empty for executable override mode")
		}
	default:
		return fmt.Errorf("unsupported mode %q", rec.Mode)
	}
	return nil
}

// Set writes a validated local override for checkout and returns the saved record.
func (s OverrideStore) Set(checkout string, ov LocalOverride) (LocalOverride, error) {
	if err := s.validate(); err != nil {
		return LocalOverride{}, err
	}
	canonical, err := repositorytrust.CanonicalCheckout(checkout)
	if err != nil {
		return LocalOverride{}, err
	}
	ov.Version = 1
	ov.Checkout = canonical
	ov.Mode = strings.TrimSpace(ov.Mode)
	ov.AppRoot = strings.TrimSpace(ov.AppRoot)
	ov.Executable = strings.TrimSpace(ov.Executable)
	if ov.AppRoot != "" {
		if resolved, err := filepath.EvalSymlinks(ov.AppRoot); err == nil {
			ov.AppRoot = resolved
		} else {
			ov.AppRoot = filepath.Clean(ov.AppRoot)
		}
	}
	if ov.Executable != "" {
		ov.Executable = filepath.Clean(ov.Executable)
	}
	if ov.CreatedAt == "" {
		ov.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := validateOverrideRecord(ov); err != nil {
		return LocalOverride{}, err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return LocalOverride{}, err
	}
	data, err := json.MarshalIndent(ov, "", "  ")
	if err != nil {
		return LocalOverride{}, err
	}
	data = append(data, '\n')
	if err := fileio.WriteFileAtomicPreservingMode(s.recordPath(canonical), data, 0o600); err != nil {
		return LocalOverride{}, err
	}
	return ov, nil
}

// Clear removes any local override for checkout. Returns (canonical, removed, err).
func (s OverrideStore) Clear(checkout string) (string, bool, error) {
	if err := s.validate(); err != nil {
		return "", false, err
	}
	canonical, err := repositorytrust.CanonicalCheckout(checkout)
	if err != nil {
		// Allow clearing by exact path if directory was already deleted.
		if !filepath.IsAbs(checkout) {
			return "", false, err
		}
		canonical = filepath.Clean(checkout)
	}
	err = os.Remove(s.recordPath(canonical))
	if errors.Is(err, os.ErrNotExist) {
		return canonical, false, nil
	}
	if err != nil {
		return canonical, false, err
	}
	return canonical, true, nil
}

// List returns every valid override record stored on this machine, sorted by checkout path.
func (s OverrideStore) List() ([]LocalOverride, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []LocalOverride
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		path := filepath.Join(s.Dir, entry.Name())
		rec, err := s.readRecord(path, "")
		if err != nil || rec == nil || s.recordPath(rec.Checkout) != path {
			continue
		}
		out = append(out, *rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Checkout < out[j].Checkout })
	return out, nil
}

// AppRootForExecutable derives the stable installation root for an app-owned
// executable (a macOS .app bundle, a Windows/Linux portable installation root,
// or the directory beside rhizome-desktop on Linux/Windows). Returns "" for
// non-app executables.
func AppRootForExecutable(executablePath string) (root string, dev bool, ok bool) {
	if strings.TrimSpace(executablePath) == "" {
		return "", false, false
	}
	if info, err := appbundle.Resolve(executablePath); err == nil && info != nil && info.Rhizome() {
		return info.Root, info.Dev, true
	}
	if runtime.GOOS != "darwin" && appbundle.BesideDesktop(executablePath) {
		if resolved, err := filepath.EvalSymlinks(executablePath); err == nil {
			dir := filepath.Dir(resolved)
			isDev := strings.Contains(strings.ToLower(dir), "rhizome-dev")
			return dir, isDev, true
		}
	}
	return "", false, false
}

// ResolveOverride turns a saved LocalOverride into its concrete executable path,
// whether it is a validated app-owned companion, whether its file identity is
// its exact build, and whether the target is currently missing.
func ResolveOverride(env vaultconfig.Env, ov LocalOverride) (target string, appOwned bool, exactBuild bool, missing bool) {
	switch ov.Mode {
	case OverrideModeDevApp:
		return resolveAppOverride(env, ov.AppRoot, true)
	case OverrideModeApp:
		return resolveAppOverride(env, ov.AppRoot, false)
	case OverrideModeExecutable:
		if !filepath.IsAbs(ov.Executable) || !executableFile(ov.Executable) {
			return ov.Executable, false, false, true
		}
		exact := false
		if info, err := appbundle.Resolve(ov.Executable); err == nil && info != nil && info.Rhizome() {
			exact = true
		} else if runtime.GOOS != "darwin" && appbundle.BesideDesktop(ov.Executable) {
			exact = true
		}
		return ov.Executable, false, exact, false
	default:
		return "", false, false, true
	}
}

func resolveAppOverride(env vaultconfig.Env, appRoot string, wantDev bool) (target string, appOwned bool, exactBuild bool, missing bool) {
	if appRoot != "" {
		if cand, ok := resolveSpecificAppRoot(appRoot, wantDev); ok {
			return cand, true, true, false
		}
		return appRoot, true, true, true
	}
	if wantDev {
		if path, ok := DevAppExecutable(env); ok {
			// A validated bundle or beside-desktop layout is app-owned; an
			// arbitrary RZM_DEV_APP_RZM path is treated as a custom binary.
			owned := isValidatedAppCompanion(path, true)
			return path, owned, owned, false
		}
		if apps, err := appbundle.InstalledApps(); err == nil {
			for _, app := range apps {
				if app.Dev && executableFile(app.ExecutablePath) {
					return app.ExecutablePath, true, true, false
				}
			}
		}
		return "", true, true, true
	}
	// Release app discovery when no explicit AppRoot was stored.
	if runtime.GOOS == "darwin" {
		for _, dir := range macAppDirs(env.HomeDir) {
			if cand, ok := resolveSpecificAppRoot(filepath.Join(dir, "Rhizome.app"), false); ok {
				return cand, true, true, false
			}
		}
		return "", true, true, true
	}
	if apps, err := appbundle.InstalledApps(); err == nil {
		for _, app := range apps {
			if !app.Dev && executableFile(app.ExecutablePath) {
				return app.ExecutablePath, true, true, false
			}
		}
	}
	return "", true, true, true
}

func resolveSpecificAppRoot(appRoot string, wantDev bool) (string, bool) {
	if info, err := appbundle.Read(appRoot); err == nil && info.Rhizome() && info.Dev == wantDev {
		cand := info.ExecutablePath
		if !info.Portable {
			cand = filepath.Join(info.Root, "Contents", "MacOS", ExecutableName())
		}
		if executableFile(cand) {
			return cand, true
		}
		return "", false
	}
	if runtime.GOOS != "darwin" {
		cand := filepath.Join(appRoot, ExecutableName())
		if executableFile(cand) && appbundle.BesideDesktop(cand) {
			return cand, true
		}
	}
	return "", false
}

func isValidatedAppCompanion(path string, wantDev bool) bool {
	if info, err := appbundle.Resolve(path); err == nil && info != nil && info.Rhizome() && info.Dev == wantDev {
		return true
	}
	if runtime.GOOS != "darwin" && appbundle.BesideDesktop(path) {
		return true
	}
	return false
}

func macAppDirs(home string) []string {
	dirs := []string{"/Applications"}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}
