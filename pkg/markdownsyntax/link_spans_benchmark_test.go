package markdownsyntax

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func buildStructuredLinkBenchmarkNote(linkCount int) string {
	var b strings.Builder
	b.WriteString("---\ntitle: Benchmark Note\ntags: [perf, benchmark]\n---\n# Benchmark Note\n\n")
	// Include realistic prose (~16 KiB) so full-content hashing per link shows its true cost.
	prose := strings.Repeat("This paragraph represents typical markdown note prose describing design constraints and rationale. ", 2) + "\n\n"
	for i := 0; i < 80; i++ {
		b.WriteString(prose)
	}
	for i := 0; i < linkCount; i++ {
		if i%2 == 0 {
			fmt.Fprintf(&b, "Reference %d to [[notes/target-%d#^block-%d|Target %d]] in prose.\n", i, i, i, i)
		} else {
			fmt.Fprintf(&b, "Reference %d to [Target %d](notes/target-%d.md#section-%d) in prose.\n", i, i, i, i)
		}
	}
	return b.String()
}

func BenchmarkScanStructuredLinkSnapshot(b *testing.B) {
	for _, links := range []int{1, 10, 100} {
		content := buildStructuredLinkBenchmarkNote(links)
		b.Run(fmt.Sprintf("links=%d", links), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				snap := ScanStructuredLinkSnapshot(content)
				if len(snap.Links) != links {
					b.Fatalf("got %d links, want %d", len(snap.Links), links)
				}
			}
		})
	}
}

func BenchmarkStructuredLinkSourceFingerprint(b *testing.B) {
	content := buildStructuredLinkBenchmarkNote(10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if fp := StructuredLinkSourceFingerprint(content); len(fp) != 64 {
			b.Fatalf("unexpected fingerprint len %d", len(fp))
		}
	}
}

func TestStructuredLinkScanDigestsContentOncePerScan(t *testing.T) {
	// Verify behavioral parity across all scan/validate entry points and check
	// via allocations that sealing neither copies the full note per link nor
	// JSON-marshals per link.
	for _, linkCount := range []int{1, 10, 100} {
		content := buildStructuredLinkBenchmarkNote(linkCount)
		t.Run(fmt.Sprintf("links=%d", linkCount), func(t *testing.T) {
			snap := ScanStructuredLinkSnapshot(content)
			if len(snap.Links) != linkCount {
				t.Fatalf("got %d links, want %d", len(snap.Links), linkCount)
			}
			if err := snap.Validate(); err != nil {
				t.Fatalf("ScanStructuredLinkSnapshot failed validation: %v", err)
			}

			links := ScanStructuredLinks(content)
			if len(links) != linkCount {
				t.Fatalf("got %d links, want %d", len(links), linkCount)
			}
			if !ValidateStructuredLinkScan(content, links) {
				t.Fatal("ValidateStructuredLinkScan rejected valid scan")
			}

			commentLinks := ScanCommentLinks(content)
			if len(commentLinks) != linkCount {
				t.Fatalf("got %d comment links, want %d", len(commentLinks), linkCount)
			}
			if !ValidateStructuredLinkScan(content, commentLinks) {
				t.Fatal("ValidateStructuredLinkScan rejected valid comment links")
			}

			// StructuredLinkSourceFingerprint hashes content into a pooled buffer,
			// never allocating a []byte(content) copy regardless of content size.
			fpAllocs := testing.AllocsPerRun(20, func() {
				if fp := StructuredLinkSourceFingerprint(content); len(fp) != 64 {
					t.Fatalf("unexpected fingerprint len %d", len(fp))
				}
			})
			if fpAllocs > 8 {
				t.Fatalf("StructuredLinkSourceFingerprint allocated %.1f allocs/run, want <= 8", fpAllocs)
			}

			// ValidateStructuredLinkScan hashes content once and seals each link
			// without json.Marshal or per-link content copies (~2 allocs per link).
			validateAllocs := testing.AllocsPerRun(20, func() {
				if !ValidateStructuredLinkScan(content, links) {
					t.Fatal("ValidateStructuredLinkScan rejected valid scan")
				}
			})
			maxValidateAllocs := float64(linkCount*2 + 10)
			if validateAllocs > maxValidateAllocs {
				t.Fatalf("ValidateStructuredLinkScan(%d links) allocated %.1f allocs/run, want <= %.0f", linkCount, validateAllocs, maxValidateAllocs)
			}

			// ScanStructuredLinkSnapshot stays bounded well below per-link JSON
			// marshaling / full-note hashing budgets (headroom accounts for -race pool drops).
			scanAllocs := testing.AllocsPerRun(20, func() {
				got := ScanStructuredLinkSnapshot(content)
				if len(got.Links) != linkCount {
					t.Fatalf("got %d links, want %d", len(got.Links), linkCount)
				}
			})
			maxScanAllocs := float64(linkCount*4 + 120)
			if scanAllocs > maxScanAllocs {
				t.Fatalf("ScanStructuredLinkSnapshot(%d links) allocated %.1f allocs/run, want <= %.0f", linkCount, scanAllocs, maxScanAllocs)
			}
		})
	}

	// Allocation count for ValidateStructuredLinkScan and StructuredLinkSourceFingerprint
	// must stay constant even when prose grows 8x (no []byte(content) copy per call/link).
	largeProse := strings.Repeat(buildStructuredLinkBenchmarkNote(0), 8) + "\n[[a]]\n[[b]]\n[[c]]\n"
	largeLinks := ScanStructuredLinks(largeProse)
	if len(largeLinks) != 3 {
		t.Fatalf("got %d links in large note, want 3", len(largeLinks))
	}
	largeValidateAllocs := testing.AllocsPerRun(20, func() {
		if !ValidateStructuredLinkScan(largeProse, largeLinks) {
			t.Fatal("ValidateStructuredLinkScan rejected valid large-note scan")
		}
	})
	if largeValidateAllocs > 16 {
		t.Fatalf("ValidateStructuredLinkScan on large note allocated %.1f allocs/run, want <= 16", largeValidateAllocs)
	}
}

func TestStructuredLinkSourceFingerprintMatchesStandardSHA256(t *testing.T) {
	cases := []string{
		"",
		"short note [[a]]",
		"unicode 💡 café [[SPEC-0001#日本語|表示]]",
		buildStructuredLinkBenchmarkNote(50),
	}
	for i, content := range cases {
		sum := sha256.Sum256([]byte(content))
		want := hex.EncodeToString(sum[:])
		if got := StructuredLinkSourceFingerprint(content); got != want {
			t.Fatalf("case %d: got %s, want %s", i, got, want)
		}
	}
}

func TestStructuredLinkSealRejectsFieldBoundaryCollisionsAndTampering(t *testing.T) {
	hasher := acquireSealHasher()
	defer releaseSealHasher(hasher)
	digest := hasher.contentDigest("sample")

	a := StructuredLink{Kind: StructuredLinkWikilink, Path: "ab", Fragment: "c"}
	b := StructuredLink{Kind: StructuredLinkWikilink, Path: "a", Fragment: "bc"}
	if hasher.linkSeal(digest, a) == hasher.linkSeal(digest, b) {
		t.Fatal("length-prefixed seal fields must not collide across field boundaries")
	}

	content := "[[a#b|c]] and [d](e.md#f)"
	snap := ScanStructuredLinkSnapshot(content)
	if err := snap.Validate(); err != nil {
		t.Fatalf("fresh snapshot failed validation: %v", err)
	}
	tampered := snap
	tampered.Links = append([]StructuredLink(nil), snap.Links...)
	tampered.Links[0].Embed = true
	if err := tampered.Validate(); err == nil {
		t.Fatal("tampered Embed field must fail snapshot validation")
	}
	if ValidateStructuredLinkSource(content, tampered.Links[0]) {
		t.Fatal("tampered Embed field must fail source validation")
	}
}

func TestStructuredLinkScanConcurrentPoolSafety(t *testing.T) {
	content := buildStructuredLinkBenchmarkNote(25)
	want := ScanStructuredLinkSnapshot(content)
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				got := ScanStructuredLinkSnapshot(content)
				if err := got.Validate(); err != nil {
					errs <- err
					return
				}
				if got.SourceFingerprint != want.SourceFingerprint || got.sealed != want.sealed {
					errs <- fmt.Errorf("non-deterministic seal under concurrency")
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
