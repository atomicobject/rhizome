package trials

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

// CheckTransport verifies no raw or base64-encoded canary leaks into wire or log bytes.
func CheckTransport(payload []byte, canaries [][]byte) error {
	for _, token := range canaries {
		if len(token) == 0 {
			continue
		}
		if bytes.Contains(payload, token) {
			return fmt.Errorf("%w: canary in relay traffic", ErrCanaryLeak)
		}
		encoded := make([]byte, base64.StdEncoding.EncodedLen(len(token)))
		base64.StdEncoding.Encode(encoded, token)
		if bytes.Contains(payload, encoded) {
			return fmt.Errorf("%w: canary in relay traffic", ErrCanaryLeak)
		}
	}
	return nil
}

type LogGroupInfo struct {
	Name string
	ARN  string
}

// LogClient inspects run-owned cloud log groups for canary leaks.
type LogClient interface {
	FindLogGroup(ctx context.Context, name string) (LogGroupInfo, error)
	LogGroupTags(ctx context.Context, arn string) (map[string]string, error)
	ScanLogEvents(ctx context.Context, name string, visit func(message string) error) error
}

func CheckLogs(ctx context.Context, logs LogClient, runID string, fixtures []Fixture) (int, error) {
	if logs == nil || strings.TrimSpace(runID) == "" {
		return 0, fmt.Errorf("%w: log client and run ID are required", ErrInvalidInput)
	}
	groups := []string{
		runID + "-authorizer-logs",
		runID + "-authorizer-always-allow-logs",
		"/aws/lambda/" + runID + "-expiry-cleanup",
	}
	var markers [][]byte
	for _, fix := range fixtures {
		keyCopy := make([]byte, len(fix.Key))
		copy(keyCopy, fix.Key[:])
		markers = append(markers, keyCopy)
		if len(fix.Probes) > 0 {
			markers = append(markers, fix.Probes[0].Body, []byte(fix.Probes[0].Query))
		}
	}

	scanned := 0
	for _, name := range groups {
		entry, err := logs.FindLogGroup(ctx, name)
		if err != nil {
			return scanned, err
		}
		if entry.Name != name {
			return scanned, errors.New("unexpected log group name")
		}
		arn := strings.TrimSuffix(entry.ARN, ":*")
		tags, err := logs.LogGroupTags(ctx, arn)
		if err != nil {
			return scanned, err
		}
		if tags["RunId"] != runID {
			return scanned, errors.New("unexpected log group owner")
		}
		err = logs.ScanLogEvents(ctx, name, func(message string) error {
			if checkErr := CheckTransport([]byte(message), markers); checkErr != nil {
				return checkErr
			}
			scanned++
			return nil
		})
		if err != nil {
			return scanned, err
		}
	}
	return scanned, nil
}

type TransferMetrics struct {
	Exchanges          int64
	S3Gets             int64
	S3Puts             int64
	BindMS             float64
	InPutMS            float64
	OutPollMS          float64
	SubstitutedRefs    int64
	SubstitutedBytes   int64
	RelayGuestMS       float64
	RelayObjectFetchMS float64
	RelayObjectBytes   int64
	RelayTotalMS       float64
}

// CheckTransferDelta verifies snapshot transfer chunk and byte counts across
// cold opens (expectedBytes > 0) and warm reads (expectedBytes == 0).
func CheckTransferDelta(before, after TransferMetrics, expectedBytes int64) (TransferMetrics, error) {
	if expectedBytes < 0 {
		return TransferMetrics{}, fmt.Errorf("%w: expected bytes must be >= 0", ErrInvalidInput)
	}
	refs := after.SubstitutedRefs - before.SubstitutedRefs
	size := after.SubstitutedBytes - before.SubstitutedBytes
	wantRefs := int64(0)
	if expectedBytes > 0 {
		wantRefs = (expectedBytes + DefaultChunkBytes - 1) / DefaultChunkBytes
	}
	if refs != wantRefs || size != expectedBytes {
		return TransferMetrics{}, fmt.Errorf("%w: unexpected snapshot transfer", ErrVerification)
	}
	return TransferMetrics{
		Exchanges:          after.Exchanges - before.Exchanges,
		S3Gets:             after.S3Gets - before.S3Gets,
		S3Puts:             after.S3Puts - before.S3Puts,
		BindMS:             round3(after.BindMS - before.BindMS),
		InPutMS:            round3(after.InPutMS - before.InPutMS),
		OutPollMS:          round3(after.OutPollMS - before.OutPollMS),
		SubstitutedRefs:    refs,
		SubstitutedBytes:   size,
		RelayGuestMS:       round3(after.RelayGuestMS - before.RelayGuestMS),
		RelayObjectFetchMS: round3(after.RelayObjectFetchMS - before.RelayObjectFetchMS),
		RelayObjectBytes:   after.RelayObjectBytes - before.RelayObjectBytes,
		RelayTotalMS:       round3(after.RelayTotalMS - before.RelayTotalMS),
	}, nil
}

type KeyWrapper interface {
	Wrap(ctx context.Context, document, secret []byte) ([]byte, error)
}

type AttestVerifier func(ctx context.Context, nonce, document, publicKey []byte) error

// RecipientRegistry enforces unique attested recipient public keys across
// generations for one driver run.
type RecipientRegistry struct {
	mu   sync.Mutex
	used map[[32]byte]struct{}
}

func NewRecipientRegistry() *RecipientRegistry {
	return &RecipientRegistry{used: make(map[[32]byte]struct{})}
}

// OpenGuard enforces single registration, document binding, challenge-before-release
// ordering, and pre/post-KMS authorization checks for one guest open.
type OpenGuard struct {
	registry    *RecipientRegistry
	verify      AttestVerifier
	key         KeyWrapper
	clock       func() time.Time
	mu          sync.Mutex
	recipient   []byte
	attested    bool
	challenged  bool
	released    bool
	inFlight    bool
	attestMS    float64
	challengeMS float64
	releaseMS   float64
}

func (r *RecipientRegistry) NewOpenGuard(verify AttestVerifier, key KeyWrapper, clock func() time.Time) (*OpenGuard, error) {
	if r == nil || verify == nil || key == nil {
		return nil, fmt.Errorf("%w: registry, verifier, and key wrapper are required", ErrInvalidInput)
	}
	if clock == nil {
		clock = time.Now
	}
	return &OpenGuard{
		registry: r,
		verify:   verify,
		key:      key,
		clock:    clock,
	}, nil
}

func (g *OpenGuard) Attest(ctx context.Context, nonce, document, publicKey []byte) error {
	start := g.clock()
	if err := g.verify(ctx, nonce, document, publicKey); err != nil {
		return err
	}
	fingerprint := sha256.Sum256(publicKey)

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.attested {
		return fmt.Errorf("%w: repeated registration", hosted.ErrDenied)
	}

	g.registry.mu.Lock()
	if _, seen := g.registry.used[fingerprint]; seen {
		g.registry.mu.Unlock()
		return fmt.Errorf("%w: repeated registration", hosted.ErrDenied)
	}
	g.registry.used[fingerprint] = struct{}{}
	g.registry.mu.Unlock()

	g.recipient = bytes.Clone(document)
	g.attested = true
	g.attestMS = elapsedMS(start, g.clock())
	return nil
}

func (g *OpenGuard) Wrap(ctx context.Context, document, secret []byte, authorize hosted.Authorize) ([]byte, error) {
	if authorize == nil {
		return nil, fmt.Errorf("%w: authorization callback required", hosted.ErrDenied)
	}
	g.mu.Lock()
	if !g.attested || !bytes.Equal(g.recipient, document) {
		g.mu.Unlock()
		return nil, fmt.Errorf("%w: unregistered recipient", hosted.ErrDenied)
	}
	isRelease := secret == nil
	if g.inFlight || g.released || g.challenged != isRelease {
		g.mu.Unlock()
		return nil, fmt.Errorf("%w: out-of-order envelope", hosted.ErrDenied)
	}
	g.inFlight = true
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.inFlight = false
		g.mu.Unlock()
	}()

	if err := authorize(ctx); err != nil {
		return nil, err
	}
	start := g.clock()
	envelope, err := g.key.Wrap(ctx, document, secret)
	if err != nil {
		return nil, err
	}
	dur := elapsedMS(start, g.clock())
	if err := authorize(ctx); err != nil {
		return nil, err
	}

	g.mu.Lock()
	if isRelease {
		g.released = true
		g.releaseMS = dur
	} else {
		g.challenged = true
		g.challengeMS = dur
	}
	g.mu.Unlock()
	return envelope, nil
}

func (g *OpenGuard) Complete() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.challenged || !g.released {
		return fmt.Errorf("%w: incomplete bootstrap", ErrVerification)
	}
	return nil
}

func (g *OpenGuard) StagesMS() map[string]float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make(map[string]float64, 3)
	if g.attested {
		out["attestation_ms"] = g.attestMS
	}
	if g.challenged {
		out["challenge_ms"] = g.challengeMS
	}
	if g.released {
		out["release_ms"] = g.releaseMS
	}
	return out
}

// RetirementInvoker triggers the cloud expiry cleanup function for a reservation task.
type RetirementInvoker interface {
	InvokeRetirement(ctx context.Context, taskHandle string) (retiredHandle string, err error)
}

// RehearseRetirement verifies that the external cleanup function retires the
// single reservation task without masking failures via local stops.
func RehearseRetirement(ctx context.Context, runner *Runner, invoker RetirementInvoker) error {
	if runner == nil || invoker == nil {
		return fmt.Errorf("%w: runner and retirement invoker are required", ErrInvalidInput)
	}
	if err := runner.SetFloor(ctx, 1); err != nil {
		return err
	}
	reservations := runner.Reservations()
	if len(reservations) != 1 {
		return fmt.Errorf("%w: expected 1 reservation task, got %d", ErrVerification, len(reservations))
	}
	task := reservations[0]
	retired, err := invoker.InvokeRetirement(ctx, task)
	if err != nil {
		return fmt.Errorf("reservation cleanup invocation failed: %w", err)
	}
	if retired != task {
		return fmt.Errorf("%w: reservation cleanup mismatch", ErrVerification)
	}
	runner.ClearReservations()
	return runner.WaitHosts(ctx, 0)
}
