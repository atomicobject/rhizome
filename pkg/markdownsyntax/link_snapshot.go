package markdownsyntax

import "fmt"

// StructuredLinkScanSnapshot is an opaque attestation of one complete source
// scan. SourceFingerprint is stable across processes; sealed proves this value
// and its ordered links came from ScanStructuredLinkSnapshot in this process.
type StructuredLinkScanSnapshot struct {
	Links             []StructuredLink `json:"links"`
	SourceFingerprint string           `json:"sourceFingerprint"`

	sealed    string
	protected []Span
}

// ScanStructuredLinkSnapshot scans content once and seals even an empty result.
func ScanStructuredLinkSnapshot(content string) StructuredLinkScanSnapshot {
	protected := ProtectedSpans(content)
	links := collectStructuredLinks(content, protected)
	hasher := acquireSealHasher()
	defer releaseSealHasher(hasher)
	digest := hasher.contentDigest(content)
	sealStructuredLinks(links, hasher, digest)
	snapshot := StructuredLinkScanSnapshot{
		Links:             links,
		SourceFingerprint: hasher.encodeDigestHex(digest),
		protected:         protected,
	}
	snapshot.sealed = hasher.snapshotSeal(snapshot)
	return snapshot
}

// StructuredLinkSourceFingerprint returns the stable identity of source bytes.
func StructuredLinkSourceFingerprint(content string) string {
	hasher := acquireSealHasher()
	defer releaseSealHasher(hasher)
	digest := hasher.contentDigest(content)
	return hasher.encodeDigestHex(digest)
}

// Validate reports whether the snapshot and its ordered members are unchanged.
func (snapshot StructuredLinkScanSnapshot) Validate() error {
	if snapshot.SourceFingerprint == "" || snapshot.sealed == "" {
		return fmt.Errorf("structured link scan snapshot is not sealed")
	}
	for index, link := range snapshot.Links {
		if link.scanIndex != index || link.scanCount != len(snapshot.Links) || link.sourceSeal == "" {
			return fmt.Errorf("structured link scan snapshot members changed after scanning")
		}
	}
	if structuredLinkSnapshotSeal(snapshot) != snapshot.sealed {
		return fmt.Errorf("structured link scan snapshot changed after scanning")
	}
	return nil
}

// ValidatedSnapshot returns a detached copy after verifying the opaque seal.
func (snapshot StructuredLinkScanSnapshot) ValidatedSnapshot() (*StructuredLinkScanSnapshot, error) {
	if err := snapshot.Validate(); err != nil {
		return nil, err
	}
	out := snapshot
	out.Links = append([]StructuredLink(nil), snapshot.Links...)
	out.protected = append([]Span(nil), snapshot.protected...)
	return &out, nil
}

func structuredLinkSnapshotSeal(snapshot StructuredLinkScanSnapshot) string {
	hasher := acquireSealHasher()
	defer releaseSealHasher(hasher)
	return hasher.snapshotSeal(snapshot)
}
