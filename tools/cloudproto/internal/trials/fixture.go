package trials

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var errContextDeadline = context.DeadlineExceeded

// maxBroadSearchResults matches snapshot.Reader's bounded lexical search limit.
const maxBroadSearchResults = 25

// BroadTerms are the shared multi-note search terms exercised across fixtures.
var BroadTerms = []string{"revision", "synthetic", "topic", "note"}

type Probe struct {
	Query string
	Body  []byte
}

type Fixture struct {
	// BroadMatches gives the probe indices matched by each query before
	// ranking and limiting. Custom fixtures supply their index's truth set.
	BroadMatches map[string][]int
	Vault        string
	Revision     string
	NoteCount    int
	Key          [32]byte
	Ciphertext   []byte
	Probes       []Probe
	BuildMS      float64
}

type WorkloadKind string

const (
	KindUniqueSearch WorkloadKind = "unique_search"
	KindBroadSearch  WorkloadKind = "broad_search"
	KindRead         WorkloadKind = "read"
)

type WorkloadItem struct {
	Index     int
	Subject   string
	Operation string
	Kind      WorkloadKind
	NoteIndex int
	Term      string
}

type WorkloadPlan struct {
	SampleIndices []int
	BroadTerms    []string
	WarmupItems   []WorkloadItem
	MeasuredItems []WorkloadItem
}

type FixtureBuilder func(ctx context.Context, artifacts string, noteCount int) (Fixture, error)

type rawProbeRecord struct {
	Query string `json:"query"`
	Body  string `json:"body"`
}

func DecodeProbes(raw []byte) ([]Probe, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("%w: probes must be a JSON array", ErrInvalidInput)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var records []rawProbeRecord
	if err := dec.Decode(&records); err != nil {
		return nil, fmt.Errorf("%w: decode probes JSON: %v", ErrInvalidInput, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing probes JSON content", ErrInvalidInput)
	}
	probes := make([]Probe, len(records))
	for i, rec := range records {
		if rec.Query == "" {
			return nil, fmt.Errorf("%w: probe %d has empty query", ErrInvalidInput, i)
		}
		body, err := base64.StdEncoding.Strict().DecodeString(rec.Body)
		if err != nil {
			return nil, fmt.Errorf("%w: probe %d invalid base64 body: %v", ErrInvalidInput, i, err)
		}
		probes[i] = Probe{Query: rec.Query, Body: body}
	}
	return probes, nil
}

func ValidateArtifacts(artifacts string) error {
	if strings.TrimSpace(artifacts) == "" {
		return fmt.Errorf("%w: artifacts directory is required", ErrInvalidInput)
	}
	info, err := os.Stat(artifacts)
	if err != nil {
		return fmt.Errorf("%w: artifacts directory unavailable: %v", ErrInvalidInput, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: artifacts path is not a directory", ErrInvalidInput)
	}
	for _, name := range []string{"rzm-cli", "cloudpublish"} {
		p := filepath.Join(artifacts, name)
		st, err := os.Stat(p)
		if err != nil {
			return fmt.Errorf("%w: missing artifact binary %s: %v", ErrInvalidInput, name, err)
		}
		if !st.Mode().IsRegular() || st.Size() == 0 {
			return fmt.Errorf("%w: artifact binary %s is empty or not a regular file", ErrInvalidInput, name)
		}
		if st.Mode().Perm()&0o111 == 0 {
			return fmt.Errorf("%w: artifact binary %s is not executable", ErrInvalidInput, name)
		}
	}
	return nil
}

func BuildFixture(ctx context.Context, artifacts string, noteCount int) (Fixture, error) {
	if noteCount < 1 {
		return Fixture{}, fmt.Errorf("%w: noteCount must be >= 1", ErrInvalidInput)
	}
	if err := ValidateArtifacts(artifacts); err != nil {
		return Fixture{}, err
	}
	vaultSuffix, err := randomHex(4)
	if err != nil {
		return Fixture{}, err
	}
	revSuffix, err := randomHex(6)
	if err != nil {
		return Fixture{}, err
	}
	vault := fmt.Sprintf("bench-%d-%s", noteCount, vaultSuffix)
	revision := fmt.Sprintf("r1-%s", revSuffix)

	start := time.Now()
	tmpDir, err := os.MkdirTemp("", "rzm-cmp-pub-")
	if err != nil {
		return Fixture{}, fmt.Errorf("create fixture temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	outDir := filepath.Join(tmpDir, "out")
	cmd := exec.CommandContext(
		ctx,
		filepath.Join(artifacts, "cloudpublish"),
		"--cli", filepath.Join(artifacts, "rzm-cli"),
		"--vault", vault,
		"--revision", revision,
		"--count", strconv.Itoa(noteCount),
		"--out", outDir,
	)
	cmd.Stdout = io.Discard
	var stderrBuf limitedBuffer
	stderrBuf.limit = 512
	cmd.Stderr = &stderrBuf

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return Fixture{}, deadlineErr("cloudpublish")
		}
		tail := truncateUTF8(strings.TrimSpace(stderrBuf.String()), 256)
		return Fixture{}, fmt.Errorf("cloudpublish failed (%v): %s", err, tail)
	}

	keyBytes, err := os.ReadFile(filepath.Join(outDir, "key.bin"))
	if err != nil {
		return Fixture{}, fmt.Errorf("read key.bin: %w", err)
	}
	if len(keyBytes) != 32 {
		return Fixture{}, fmt.Errorf("cloudpublish produced %d-byte key, want 32", len(keyBytes))
	}
	var key [32]byte
	copy(key[:], keyBytes)

	ciphertext, err := os.ReadFile(filepath.Join(outDir, "ciphertext.bin"))
	if err != nil {
		return Fixture{}, fmt.Errorf("read ciphertext.bin: %w", err)
	}
	if len(ciphertext) == 0 {
		return Fixture{}, errors.New("cloudpublish produced empty ciphertext")
	}

	rawProbes, err := os.ReadFile(filepath.Join(outDir, "probes.json"))
	if err != nil {
		return Fixture{}, fmt.Errorf("read probes.json: %w", err)
	}
	probes, err := DecodeProbes(rawProbes)
	if err != nil {
		return Fixture{}, err
	}
	if len(probes) != noteCount {
		return Fixture{}, fmt.Errorf("cloudpublish probe count mismatch: got %d, want %d", len(probes), noteCount)
	}

	// Every generated fixtureNote contains all four terms in its
	// introductory paragraph or heading, independently of reader behavior.
	all := make([]int, noteCount)
	for i := range all {
		all[i] = i
	}
	matches := make(map[string][]int, len(BroadTerms))
	for _, term := range BroadTerms {
		matches[term] = all
	}
	return Fixture{
		BroadMatches: matches,
		Vault:        vault,
		Revision:     revision,
		NoteCount:    noteCount,
		Key:          key,
		Ciphertext:   ciphertext,
		Probes:       probes,
		BuildMS:      elapsedMS(start, time.Now()),
	}, nil
}

func BuildWorkloadPlan(fix Fixture, count, warmup int) (WorkloadPlan, error) {
	total := len(fix.Probes)
	if total == 0 {
		return WorkloadPlan{}, fmt.Errorf("%w: fixture has no probes", ErrInvalidInput)
	}
	if count < 1 {
		return WorkloadPlan{}, fmt.Errorf("%w: count must be >= 1", ErrInvalidInput)
	}
	if warmup < 0 {
		return WorkloadPlan{}, fmt.Errorf("%w: warmup must be >= 0", ErrInvalidInput)
	}

	var sampleIndices []int
	if total <= 12 {
		sampleIndices = make([]int, total)
		for i := range total {
			sampleIndices[i] = i
		}
	} else {
		sampleIndices = make([]int, 12)
		for n := range 12 {
			sampleIndices[n] = n * (total - 1) / 11
		}
	}

	var broadTerms []string
	if total >= 2 && fix.BroadMatches == nil {
		return WorkloadPlan{}, fmt.Errorf("%w: missing fixture search expectations", ErrInvalidInput)
	}
	for _, term := range BroadTerms {
		indices := fix.BroadMatches[term]
		seen := make(map[int]bool, len(indices))
		for _, i := range indices {
			if i < 0 || i >= total || seen[i] {
				return WorkloadPlan{}, fmt.Errorf("%w: invalid fixture hit index", ErrInvalidInput)
			}
			seen[i] = true
		}
		if len(indices) >= 2 {
			broadTerms = append(broadTerms, term)
		}
	}

	makeItems := func(nItems, offset int) []WorkloadItem {
		items := make([]WorkloadItem, nItems)
		sampleN := len(sampleIndices)
		broadN := len(broadTerms)
		for i := range nItems {
			slot := (i + offset) / 4
			phase := i % 4
			subject := fmt.Sprintf("u%d", (i%4)+1)
			switch {
			case phase == 0:
				items[i] = WorkloadItem{
					Index:     i,
					Subject:   subject,
					Operation: "search",
					Kind:      KindUniqueSearch,
					NoteIndex: sampleIndices[slot%sampleN],
				}
			case phase == 1:
				items[i] = WorkloadItem{
					Index:     i,
					Subject:   subject,
					Operation: "read",
					Kind:      KindRead,
					NoteIndex: sampleIndices[(slot*5+1)%sampleN],
				}
			case phase == 2 && broadN > 0:
				items[i] = WorkloadItem{
					Index:     i,
					Subject:   subject,
					Operation: "search",
					Kind:      KindBroadSearch,
					NoteIndex: -1,
					Term:      broadTerms[slot%broadN],
				}
			case phase == 2:
				items[i] = WorkloadItem{
					Index:     i,
					Subject:   subject,
					Operation: "search",
					Kind:      KindUniqueSearch,
					NoteIndex: sampleIndices[(slot*5+2)%sampleN],
				}
			default:
				items[i] = WorkloadItem{
					Index:     i,
					Subject:   subject,
					Operation: "read",
					Kind:      KindRead,
					NoteIndex: sampleIndices[(slot*7+3)%sampleN],
				}
			}
		}
		return items
	}

	return WorkloadPlan{
		SampleIndices: sampleIndices,
		BroadTerms:    broadTerms,
		WarmupItems:   makeItems(warmup, 7),
		MeasuredItems: makeItems(count, 0),
	}, nil
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}
