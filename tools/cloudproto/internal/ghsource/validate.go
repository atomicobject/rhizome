package ghsource

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func ValidateBinding(b hosted.Binding) error {
	if b.InstallationID <= 0 {
		return errors.New("installation_id must be positive")
	}
	if b.OwnerID <= 0 {
		return errors.New("owner_id must be positive")
	}
	if b.RepoID <= 0 {
		return errors.New("repo_id must be positive")
	}
	return ValidateBranch(b.Branch)
}

func BindingRef(b hosted.Binding) string {
	return "refs/heads/" + b.Branch
}

func BindingOpaqueKey(b hosted.Binding) string {
	material := fmt.Sprintf("rhizome-github-binding-v1:%d:%d:%d:%s", b.InstallationID, b.OwnerID, b.RepoID, b.Branch)
	sum := sha256.Sum256([]byte(material))
	return hex.EncodeToString(sum[:16])
}

func ValidateBranch(branch string) error {
	if branch == "" {
		return errors.New("branch must be non-empty")
	}
	if len(branch) > 255 {
		return errors.New("branch exceeds maximum length")
	}
	if strings.HasPrefix(branch, "refs/") {
		return errors.New("branch must be a short branch name without refs/ prefix")
	}
	if strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") || strings.Contains(branch, "//") {
		return errors.New("branch has invalid slash placement")
	}
	if strings.HasPrefix(branch, "-") || strings.HasSuffix(branch, ".") || strings.Contains(branch, "..") || strings.Contains(branch, "@{") {
		return errors.New("branch violates git ref format rules")
	}
	if branch == "@" {
		return errors.New("branch cannot be '@'")
	}
	for i := 0; i < len(branch); i++ {
		c := branch[i]
		if c < 0x20 || c == 0x7f || strings.IndexByte(" ~^:?*[\\", c) >= 0 {
			return errors.New("branch contains forbidden character")
		}
	}
	for _, part := range strings.Split(branch, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return errors.New("branch segment violates git ref format rules")
		}
	}
	return nil
}

func ValidateSHA(sha string) error {
	if len(sha) != 40 {
		return errors.New("revision must be a 40-character lowercase hex SHA")
	}
	for i := 0; i < len(sha); i++ {
		c := sha[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return errors.New("revision must be a 40-character lowercase hex SHA")
		}
	}
	return nil
}

func validateFullName(value string) error {
	slash := strings.IndexByte(value, '/')
	if slash <= 0 || slash != strings.LastIndexByte(value, '/') {
		return fmt.Errorf("%w: repository full_name has invalid format", ErrBinding)
	}
	owner := value[:slash]
	repo := value[slash+1:]
	if !isValidOwnerSegment(owner) || !isValidRepoSegment(repo) {
		return fmt.Errorf("%w: repository full_name has invalid format", ErrBinding)
	}
	if strings.Contains(owner, "..") || strings.Contains(repo, "..") ||
		owner == "." || owner == ".." || repo == "." || repo == ".." ||
		strings.HasPrefix(repo, ".") || strings.HasSuffix(repo, ".git") || strings.HasSuffix(repo, ".") {
		return fmt.Errorf("%w: repository full_name has unsafe path segment", ErrBinding)
	}
	return nil
}

func isValidOwnerSegment(s string) bool {
	if len(s) == 0 || len(s) > 100 {
		return false
	}
	if !isASCIIAlnum(s[0]) || !isASCIIAlnum(s[len(s)-1]) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isRepoChar(s[i]) {
			return false
		}
	}
	return true
}

func isValidRepoSegment(s string) bool {
	if len(s) == 0 || len(s) > 100 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isRepoChar(s[i]) {
			return false
		}
	}
	return true
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isRepoChar(c byte) bool {
	return isASCIIAlnum(c) || c == '.' || c == '_' || c == '-'
}

func validateBaseURL(raw, name string, allowLoopbackHTTP bool) (*url.URL, error) {
	if raw == "" || hasControlChars(raw) {
		return nil, fmt.Errorf("%s must be a non-empty URL", name)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid URL: %w", name, err)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%s must not contain embedded credentials", name)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("%s must not contain query or fragment", name)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("%s must include a hostname", name)
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%s has invalid port", name)
		}
	}
	if u.Scheme == "https" {
		return u, nil
	}
	if u.Scheme == "http" && allowLoopbackHTTP && isLoopbackHost(host) {
		return u, nil
	}
	return nil, fmt.Errorf("%s must use https (loopback http requires explicit opt-in)", name)
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func hasControlChars(s string) bool {
	return strings.ContainsAny(s, "\r\n\x00")
}

func normalizeTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Round(0)
}

func writeLenPrefixed(w interface{ Write([]byte) (int, error) }, s string) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(s)))
	_, _ = w.Write(lenBuf[:])
	_, _ = w.Write([]byte(s))
}

func redactSecret(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}
