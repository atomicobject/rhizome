package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
)

// NoteAdmissionFunc decides whether a canonical vault-relative path belongs in
// this syntax projection cache. It runs before the cache reads file content.
type NoteAdmissionFunc func(paths.NotePath) bool

// SelectionPolicy defines the cache's selected projection inputs.
// Discovery may narrow the filesystem crawl. Admit remains the authorization
// boundary for every crawl and incremental refresh path.
type SelectionPolicy struct {
	DiscoverFiles FileDiscoveryFunc
	Admit         NoteAdmissionFunc
	// AdmitForRead, when set, is Admit sharing one read request's symlink
	// resolutions. The cache itself always uses Admit, which resolves fresh.
	AdmitForRead func(paths.NotePath, *paths.SymlinkCache) bool
	UserExcludes []string
	// Key uniquely summarizes the inputs that produced DiscoverFiles and Admit.
	// When both the active and replacement policies supply equal non-empty Keys
	// (and UserExcludes and effective ignore files are unchanged),
	// ReplaceSelectionPolicy leaves cache freshness untouched.
	Key string
	// IgnoreDigest optionally supplies a precomputed SelectionIgnoreDigest for
	// this policy so callers that already folded ignore files into Key do not
	// walk the tree twice.
	IgnoreDigest string

	defaultAdmit bool
}

func normalizeSelectionPolicy(policy SelectionPolicy) SelectionPolicy {
	if policy.Admit == nil {
		policy.Admit = MarkdownCompatibilityAdmission
		policy.defaultAdmit = true
	} else {
		policy.defaultAdmit = false
	}
	policy.UserExcludes = append([]string(nil), policy.UserExcludes...)
	return policy
}

func selectionPolicyEqual(current, next SelectionPolicy) bool {
	if !slices.Equal(current.UserExcludes, next.UserExcludes) {
		return false
	}
	if current.Key != "" || next.Key != "" {
		return current.Key == next.Key
	}
	// Without an explicit Key, closure equality cannot be proved. Only treat the
	// default no-custom-closure policy as equal.
	return current.DiscoverFiles == nil && next.DiscoverFiles == nil &&
		current.AdmitForRead == nil && next.AdmitForRead == nil &&
		current.defaultAdmit && next.defaultAdmit
}

// SelectionIgnoreDigest hashes the effective ignore inputs loaded by the
// unified ignore matcher: .rhizome/ignore, .obsidianignore, and every root or
// nested .gitignore in non-ignored directories (including include-boundary
// subtrees). Both cache policy checks and live ownership selection share it.
func SelectionIgnoreDigest(vaultPath string, userExcludes []string) string {
	root := filepath.Clean(vaultPath)
	if vp, err := paths.NewVaultPaths(root); err == nil && vp.Root() != "" {
		root = vp.Root()
	}
	sum := sha256.New()
	writePart := func(s string) {
		_, _ = sum.Write([]byte(strconv.Itoa(len(s))))
		_, _ = sum.Write([]byte{':'})
		_, _ = sum.Write([]byte(s))
		_, _ = sum.Write([]byte{0})
	}
	writeFile := func(rel string, abs string) {
		writePart(rel)
		data, err := os.ReadFile(abs)
		if err != nil {
			writePart("missing")
			return
		}
		writePart("present")
		writePart(string(data))
	}
	writePart("ignore-v2")
	writeFile(".rhizome/ignore", filepath.Join(root, ".rhizome", "ignore"))
	writeFile(".obsidianignore", filepath.Join(root, ".obsidianignore"))

	matcher := ignore.LoadUnifiedMatcher(root, userExcludes)
	var gitignores []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == ".rhizome" {
				return filepath.SkipDir
			}
			if matcher != nil && matcher.IsIgnoredShallow(relSlash, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == ".gitignore" {
			gitignores = append(gitignores, relSlash)
		}
		return nil
	})
	sort.Strings(gitignores)
	writePart(strconv.Itoa(len(gitignores)))
	for _, rel := range gitignores {
		writeFile(rel, filepath.Join(root, filepath.FromSlash(rel)))
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// MarkdownCompatibilityAdmission is the narrow legacy adapter for callers
// that use this cache only as a Markdown syntax projection. Live runtime
// composition must inject an ownership-derived admission function instead.
func MarkdownCompatibilityAdmission(path paths.NotePath) bool {
	return strings.EqualFold(filepath.Ext(path.String()), ".md")
}

func (s *Service) admitsNotePath(rel string) bool {
	notePath, err := paths.CleanNotePath(rel)
	if err != nil {
		return false
	}
	s.mu.RLock()
	admit := s.selection.Admit
	s.mu.RUnlock()
	return admit(notePath)
}

// AdmitsNotePath reports the active, injected selection decision for a
// vault-relative path. Event consumers use this instead of inferring note
// ownership from a filename extension.
func (s *Service) AdmitsNotePath(rel string) bool {
	return s.admitsNotePath(rel)
}

func (s *Service) discoveryFunc() FileDiscoveryFunc {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.selection.DiscoverFiles
}

// ReplaceSelectionPolicy atomically replaces discovery and admission rules.
// When the policy and ignore files are unchanged, cache freshness is preserved.
// Otherwise the following refresh performs a complete resync, evicting paths
// the new policy rejects and discovering newly selected paths.
func (s *Service) ReplaceSelectionPolicy(policy SelectionPolicy) {
	policy = normalizeSelectionPolicy(policy)
	ignoreDigest := policy.IgnoreDigest
	if ignoreDigest == "" {
		ignoreDigest = SelectionIgnoreDigest(s.vaultPath, policy.UserExcludes)
	}
	s.mu.RLock()
	unchanged := selectionPolicyEqual(s.selection, policy) && s.selectionIgnoreDigest == ignoreDigest
	s.mu.RUnlock()
	if unchanged {
		return
	}
	matcher := ignore.LoadUnifiedMatcher(s.vaultPath, policy.UserExcludes)
	hardMatcher := ignore.LoadUnifiedMatcher(s.vaultPath, nil)
	s.mu.Lock()
	if selectionPolicyEqual(s.selection, policy) && s.selectionIgnoreDigest == ignoreDigest {
		s.mu.Unlock()
		return
	}
	s.selection = policy
	s.selectionVersion++
	s.selectionIgnoreDigest = ignoreDigest
	s.ignoreMatcher = matcher
	s.hardIgnoreMatcher = hardMatcher
	s.stale = true
	s.mu.Unlock()
	s.metrics.staleFlips.Add(1)
}
