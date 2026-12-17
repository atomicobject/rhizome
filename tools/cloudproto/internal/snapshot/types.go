package snapshot

import (
	"encoding/hex"
	"errors"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxCiphertextBytes = 128 << 20

	maxLabelBytes        = 64
	maxNoteCount         = 65536
	maxPathBytes         = 512
	maxNoteBodyBytes     = 4 << 20
	maxQueryBytes        = 1024
	maxSearchResults     = 25
	searchFetchFactor    = 4
	maxManifestFileBytes = 32 << 20

	envelopeMagic    = "RCSP"
	envelopeVersion  = byte(1)
	payloadMagic     = "RCPL"
	payloadVersion   = byte(1)
	payloadVersionV2 = byte(2)
	stableIDSize     = 16

	gcmNonceSize       = 12
	gcmTagSize         = 16
	envelopeHeaderSize = 4 + 1 + gcmNonceSize
	minCiphertextBytes = envelopeHeaderSize + gcmTagSize
	maxPlaintextBytes  = MaxCiphertextBytes - minCiphertextBytes

	sqliteHeaderSize  = 100
	sqliteHeaderMagic = "SQLite format 3\x00"

	readerDBFilename = "index.sqlite"
)

var (
	ErrInvalidInput         = errors.New("snapshot: invalid input")
	ErrOversizedCiphertext  = errors.New("snapshot: ciphertext exceeds limit")
	ErrAuthenticationFailed = errors.New("snapshot: authentication failed")
	ErrInvalidPayload       = errors.New("snapshot: invalid payload")
	ErrDatabaseMismatch     = errors.New("snapshot: database verification failed")
	ErrNoteNotFound         = errors.New("snapshot: note not found")
	ErrReaderClosed         = errors.New("snapshot: reader closed")
	ErrInvalidQuery         = errors.New("snapshot: invalid query")
)

type Key [32]byte

type Timings struct {
	Verify, Write, Open time.Duration
}

// ManifestEntry describes one pinned regular Markdown note in a projection
// manifest passed to SealProjection or cloudseal.
type ManifestEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	ID     string `json:"id"`
}

type sourceNote struct {
	path     string
	body     []byte
	sha256   [32]byte
	stableID [stableIDSize]byte
}

func validateLabel(value string) error {
	if len(value) == 0 || len(value) > maxLabelBytes {
		return ErrInvalidInput
	}
	if value == "." || value == ".." {
		return ErrInvalidInput
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '-' && c != '_' && c != '.' {
			return ErrInvalidInput
		}
	}
	return nil
}

func validateNotePath(p string) error {
	if len(p) == 0 || len(p) > maxPathBytes {
		return ErrInvalidPayload
	}
	if !utf8.ValidString(p) {
		return ErrInvalidPayload
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, "//") {
		return ErrInvalidPayload
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f {
			return ErrInvalidPayload
		}
	}
	cleaned := path.Clean(p)
	if cleaned != p || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ErrInvalidPayload
	}
	if !strings.HasSuffix(p, ".md") {
		return ErrInvalidPayload
	}
	return nil
}

func validateProjectionNotePath(p string) error {
	if err := validateNotePath(p); err != nil {
		return err
	}
	if !strings.HasPrefix(p, "notes/") || len(p) <= len("notes/") {
		return ErrInvalidPayload
	}
	return nil
}

func decodeLowerHexExact(s string, dst []byte) error {
	if len(s) != len(dst)*2 {
		return ErrInvalidInput
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ErrInvalidInput
		}
	}
	n, err := hex.Decode(dst, []byte(s))
	if err != nil || n != len(dst) {
		return ErrInvalidInput
	}
	return nil
}
