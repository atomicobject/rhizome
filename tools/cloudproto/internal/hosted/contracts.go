// Package hosted defines the boundaries between a trusted controller, a
// publisher and the disposable readers. A controller serves one binding.
package hosted

import (
	"context"
	"errors"
	"time"
)

var (
	ErrDenied       = errors.New("access denied")
	ErrStale        = errors.New("stale publication")
	ErrRemoved      = errors.New("unknown note")
	ErrDisconnected = errors.New("reader disconnected")
	ErrCapacity     = errors.New("reader capacity unavailable")
)

type Status struct {
	Generation int64  `json:"generation"`
	Revision   string `json:"revision"`
	Stale      bool   `json:"stale"`
	Reason     string `json:"reason"`
}

type Binding struct {
	InstallationID, OwnerID, RepoID int64
	Branch                          string
}
type Delivery struct {
	ID, Kind string
	UserID   int64 // Zero when the affected person is unknown.
	Scope    Invalidation
}
type Invalidation uint8

const (
	SyncOnly Invalidation = iota
	InvalidateUsers
	InvalidateBinding
)

type Entry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	ID     string `json:"id"`
}
type Snapshot struct {
	Revision   string
	Key        [32]byte
	Ciphertext []byte
	Manifest   []Entry
}

type Backend interface {
	Status(context.Context, string) (Status, error)
	Changed(subject string, previous Status) bool
	Search(ctx context.Context, subject string, generation int64, query string) ([]string, error)
	Read(ctx context.Context, subject string, generation int64, handle string) ([]byte, error)
	Label(generation int64, stable string) string
}

// Source belongs to a single installation, owner, repository and branch.
// Link checks current local identity and credential expiry without a network
// call. Authorize must validate that same credential before and after I/O.
type Link struct {
	UserID      int64
	Fingerprint [32]byte
	Expires     time.Time
}
type Source interface {
	Binding() Binding
	InvalidateInstallationToken()
	Link(subject string) (Link, error)
	Authorize(ctx context.Context, subject, revision string, link Link) error
	Tip(context.Context) (string, error)
	Fetch(ctx context.Context, mirror, revision string) error
}
type Publisher interface {
	Ancestor(ctx context.Context, older, newer string) (bool, error)
	Build(ctx context.Context, revision string, published []Entry) (Snapshot, error)
	Close() error
}

type Authorize func(context.Context) error
type Assignment struct {
	Run, Vault, Revision, Lease string
	Generation                  int64
	Ciphertext                  []byte
	Attest                      func(ctx context.Context, nonce, document, publicKey []byte) error
	// A nil challenge asks for the vault data key after proof of possession.
	Wrap func(ctx context.Context, document, challenge []byte) ([]byte, error)
}
type Reply struct {
	Handles []string
	Body    []byte
}
type Metrics struct {
	Preboot, Open           time.Duration
	PeakRSSKiB, ObjectBytes int64
}
type Guest interface {
	Recipient() (fingerprint, challenge string)
	Alive() bool
	Open(context.Context, Assignment, Authorize) error
	Request(ctx context.Context, subject, operation, value string, check Authorize) (Reply, error)
	Metrics() Metrics
	Close() error
}

type Claim interface {
	Guest() Guest
	HostID() string
	Healthy() bool
	// Activate holds ownership through the final, local publication transaction.
	Activate(commit func() error) error
	Release() error
}
type Pool interface {
	Acquire(ctx context.Context, vault string, replacing bool) (Claim, error)
	Maintain(context.Context) ([]string, error)
	Close() error
}
