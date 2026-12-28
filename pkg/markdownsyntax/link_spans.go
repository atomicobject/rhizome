package markdownsyntax

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type sealHasher struct {
	h   hash.Hash
	buf [4096]byte
}

var sealHasherPool = sync.Pool{
	New: func() any {
		return &sealHasher{h: sha256.New()}
	},
}

func acquireSealHasher() *sealHasher {
	return sealHasherPool.Get().(*sealHasher)
}

func releaseSealHasher(s *sealHasher) {
	sealHasherPool.Put(s)
}

func (s *sealHasher) reset() {
	s.h.Reset()
}

func (s *sealHasher) writeBytes(b []byte) {
	_, _ = s.h.Write(b)
}

func (s *sealHasher) writeRawString(str string) {
	for i := 0; i < len(str); i += len(s.buf) {
		n := copy(s.buf[:], str[i:])
		_, _ = s.h.Write(s.buf[:n])
	}
}

func (s *sealHasher) writeString(str string) {
	binary.LittleEndian.PutUint64(s.buf[:8], uint64(len(str)))
	_, _ = s.h.Write(s.buf[:8])
	s.writeRawString(str)
}

func (s *sealHasher) writeInt(v int) {
	binary.LittleEndian.PutUint64(s.buf[:8], uint64(v))
	_, _ = s.h.Write(s.buf[:8])
}

func (s *sealHasher) writeBool(v bool) {
	if v {
		s.buf[0] = 1
	} else {
		s.buf[0] = 0
	}
	_, _ = s.h.Write(s.buf[:1])
}

func (s *sealHasher) writeSpan(sp Span) {
	binary.LittleEndian.PutUint64(s.buf[0:8], uint64(sp.Start))
	binary.LittleEndian.PutUint64(s.buf[8:16], uint64(sp.End))
	if sp.Present {
		s.buf[16] = 1
	} else {
		s.buf[16] = 0
	}
	_, _ = s.h.Write(s.buf[:17])
}

func (s *sealHasher) writeStructuredLink(link StructuredLink) {
	s.writeString(string(link.Kind))
	s.writeBool(link.Embed)
	s.writeString(link.Target)
	s.writeString(link.Path)
	s.writeString(link.Fragment)
	s.writeString(link.Display)
	s.writeSpan(link.RawSpan)
	s.writeSpan(link.TargetSpan)
	s.writeSpan(link.PathSpan)
	s.writeSpan(link.FragmentSpan)
	s.writeSpan(link.DisplaySpan)
	s.writeInt(link.scanIndex)
	s.writeInt(link.scanCount)
}

func (s *sealHasher) contentDigest(content string) [sha256.Size]byte {
	s.reset()
	s.writeRawString(content)
	var out [sha256.Size]byte
	copy(out[:], s.h.Sum(s.buf[:0]))
	return out
}

func (s *sealHasher) encodeDigestHex(digest [sha256.Size]byte) string {
	hex.Encode(s.buf[:sha256.Size*2], digest[:])
	return string(s.buf[:sha256.Size*2])
}

func (s *sealHasher) sumHex() string {
	sum := s.h.Sum(s.buf[:0])
	hex.Encode(s.buf[sha256.Size:sha256.Size*3], sum)
	return string(s.buf[sha256.Size : sha256.Size*3])
}

func (s *sealHasher) linkSeal(contentDigest [sha256.Size]byte, link StructuredLink) string {
	s.reset()
	s.writeRawString("structured-link-seal-v1\x00")
	s.writeBytes(contentDigest[:])
	s.writeStructuredLink(link)
	return s.sumHex()
}

func (s *sealHasher) snapshotSeal(snapshot StructuredLinkScanSnapshot) string {
	s.reset()
	s.writeRawString("structured-link-snapshot-seal-v1\x00")
	s.writeString(snapshot.SourceFingerprint)
	s.writeInt(len(snapshot.Links))
	for _, link := range snapshot.Links {
		s.writeStructuredLink(link)
		s.writeString(link.sourceSeal)
	}
	s.writeInt(len(snapshot.protected))
	for _, span := range snapshot.protected {
		s.writeSpan(span)
	}
	return s.sumHex()
}

// StructuredLinkKind identifies the authored Markdown link syntax.
type StructuredLinkKind string

const (
	StructuredLinkWikilink StructuredLinkKind = "wikilink"
	StructuredLinkMarkdown StructuredLinkKind = "markdown"
)

// StructuredLink describes an internal wikilink or Markdown link without
// resolving it. Component spans exclude syntax delimiters such as # and |.
type StructuredLink struct {
	Kind     StructuredLinkKind
	Embed    bool
	Target   string
	Path     string
	Fragment string
	Display  string

	RawSpan      Span
	TargetSpan   Span
	PathSpan     Span
	FragmentSpan Span
	DisplaySpan  Span

	sourceSeal string
	scanIndex  int
	scanCount  int
}

// ResolverInput returns the authored target that shared link resolution takes
// for this scanned link, without the angle brackets or title of a Markdown
// destination. It performs no resolution or vault access.
func (link StructuredLink) ResolverInput() string {
	return filepath.ToSlash(link.Target)
}

// MarkdownLinkValue returns the target of a value that is one whole internal
// Markdown link, such as a link field written `[Ada](../people/ada.md)`.
func MarkdownLinkValue(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "[") || !strings.HasSuffix(value, ")") {
		return "", false
	}
	for _, link := range collectStructuredLinks(value, nil) {
		if link.Kind == StructuredLinkMarkdown && link.RawSpan.Text(value) == value {
			return link.ResolverInput(), true
		}
	}
	return "", false
}

// ScanStructuredLinks discovers internal links in source order. It skips
// fenced and inline code, and excludes external Markdown targets. All offsets
// are byte offsets into content so callers can construct precise edits.
func ScanStructuredLinks(content string) []StructuredLink {
	snapshot := ScanStructuredLinkSnapshot(content)
	return append([]StructuredLink(nil), snapshot.Links...)
}

// ScanCommentLinks scans already extracted source comments/docstrings. Explicit
// links in their inline or fenced code examples remain coderefs; ordinary note
// scanning continues to protect those spans through ScanStructuredLinks.
func ScanCommentLinks(content string) []StructuredLink {
	return scanStructuredLinksWithProtected(content, nil)
}

func scanStructuredLinksWithProtected(content string, protected []Span) []StructuredLink {
	links := collectStructuredLinks(content, protected)
	if len(links) == 0 {
		return links
	}
	hasher := acquireSealHasher()
	defer releaseSealHasher(hasher)
	digest := hasher.contentDigest(content)
	sealStructuredLinks(links, hasher, digest)
	return links
}

func collectStructuredLinks(content string, protected []Span) []StructuredLink {
	links := scanStructuredWikilinks(content, protected)
	excluded := append([]Span(nil), protected...)
	for _, link := range links {
		excluded = append(excluded, link.RawSpan)
	}
	sort.Slice(excluded, func(i, j int) bool { return excluded[i].Start < excluded[j].Start })
	links = append(links, scanStructuredMarkdownLinks(content, DefaultMdLinkOptions, excluded)...)
	sort.SliceStable(links, func(i, j int) bool {
		if links[i].RawSpan.Start != links[j].RawSpan.Start {
			return links[i].RawSpan.Start < links[j].RawSpan.Start
		}
		return links[i].Kind < links[j].Kind
	})
	return links
}

func sealStructuredLinks(links []StructuredLink, hasher *sealHasher, contentDigest [sha256.Size]byte) {
	for index := range links {
		links[index].scanIndex = index
		links[index].scanCount = len(links)
		links[index].sourceSeal = hasher.linkSeal(contentDigest, links[index])
	}
}

func scanStructuredWikilinks(content string, protected []Span) []StructuredLink {
	var links []StructuredLink
	tables := escapedAliasTables(content)
	segmentStart := 0
	for _, span := range protected {
		links = append(links, scanStructuredWikilinkSegment(content, tables, segmentStart, span.Start)...)
		segmentStart = span.End
	}
	links = append(links, scanStructuredWikilinkSegment(content, tables, segmentStart, len(content))...)
	return links
}

func scanStructuredWikilinkSegment(content string, tables []Span, start, end int) []StructuredLink {
	var links []StructuredLink
	for cursor := start; cursor < end; {
		open := indexUnescapedToken(content[:end], cursor, "[[")
		if open < 0 {
			break
		}
		closeStart := -1
		for scan := open + 2; scan+1 < end; scan++ {
			token := content[scan : scan+2]
			if token != "[[" && token != "]]" {
				continue
			}
			if isBackslashEscaped(content, scan) {
				continue
			}
			switch token {
			case "[[":
				open = scan
				scan++
			case "]]":
				closeStart = scan
			}
			if closeStart >= 0 {
				break
			}
		}
		if closeStart < 0 {
			break
		}
		if open > start && content[open-1] == '!' && isBackslashEscaped(content, open-1) {
			cursor = closeStart + 2
			continue
		}

		rawStart := open
		embed := open > start && content[open-1] == '!' && !isBackslashEscaped(content, open-1)
		if embed {
			rawStart--
		}
		innerStart, innerEnd := open+2, closeStart
		targetEnd := innerEnd
		displaySpan := Span{}
		if pipe := strings.IndexByte(content[innerStart:innerEnd], '|'); pipe >= 0 {
			targetEnd = innerStart + pipe
			displaySpan = linkSpan(targetEnd+1, innerEnd)
			if isBackslashEscaped(content, targetEnd) && Contains(tables, targetEnd) {
				targetEnd--
			}
		}
		link := structuredLink(content, StructuredLinkWikilink, embed,
			linkSpan(rawStart, closeStart+2), linkSpan(innerStart, targetEnd), displaySpan)
		links = append(links, link)
		cursor = closeStart + 2
	}
	return links
}

func structuredLink(
	content string,
	kind StructuredLinkKind,
	embed bool,
	rawSpan Span,
	targetSpan Span,
	displaySpan Span,
) StructuredLink {
	pathSpan := targetSpan
	fragmentSpan := Span{}
	if hash := strings.IndexByte(targetSpan.Text(content), '#'); hash >= 0 {
		pathSpan.End = targetSpan.Start + hash
		fragmentSpan = linkSpan(pathSpan.End+1, targetSpan.End)
	}
	return StructuredLink{
		Kind:         kind,
		Embed:        embed,
		Target:       targetSpan.Text(content),
		Path:         pathSpan.Text(content),
		Fragment:     fragmentSpan.Text(content),
		Display:      displaySpan.Text(content),
		RawSpan:      rawSpan,
		TargetSpan:   targetSpan,
		PathSpan:     pathSpan,
		FragmentSpan: fragmentSpan,
		DisplaySpan:  displaySpan,
	}
}

// ValidateStructuredLinkSource reports whether link is an unchanged result of
// scanning the supplied content. Hand-built or caller-mutated values fail.
func ValidateStructuredLinkSource(content string, link StructuredLink) bool {
	if link.sourceSeal == "" {
		return false
	}
	hasher := acquireSealHasher()
	defer releaseSealHasher(hasher)
	digest := hasher.contentDigest(content)
	return link.sourceSeal == hasher.linkSeal(digest, link)
}

// ValidateStructuredLinkScan reports whether links is the complete, ordered
// scan snapshot for content. Dropped, duplicated, or reordered links fail.
func ValidateStructuredLinkScan(content string, links []StructuredLink) bool {
	if len(links) == 0 {
		return false
	}
	hasher := acquireSealHasher()
	defer releaseSealHasher(hasher)
	digest := hasher.contentDigest(content)
	for index, link := range links {
		if link.scanIndex != index || link.scanCount != len(links) || link.sourceSeal == "" || link.sourceSeal != hasher.linkSeal(digest, link) {
			return false
		}
	}
	return true
}
