package snapshot

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

var fixtureTopics = [...]string{
	"architecture",
	"scheduler",
	"telemetry",
	"indexing",
	"compaction",
	"retention",
	"federation",
	"routing",
	"checkpoint",
	"replication",
	"catalog",
	"dispatch",
	"storage",
	"recovery",
	"isolation",
	"verification",
}

var fixtureParagraphs = [...]string{
	"Read paths stay isolated from publication writes so admitted readers observe one consistent revision until drained.",
	"Deterministic note layouts let repeated queries verify exact Markdown bytes against the indexed metadata projection.",
	"Checkpointing flushes every committed frame into the standalone database before verification and authenticated sealing.",
	"Bounded lexical queries return opaque handles backed by an in-memory map rather than direct filesystem paths.",
	"Independent fixtures collide on identical relative paths while carrying distinct sentinel tokens and digest hashes.",
	"Private temporary directories hold only the fixed read-only database filename and are removed when the reader closes.",
	"Each immutable revision carries its own random key and nonce bound to format, vault, and revision associated data.",
	"Schema proofs stay intact across standalone packaging so read-only opens neither migrate nor rebuild the index.",
}

func fixturePath(i int) string {
	return fmt.Sprintf("notes/%02d/note-%05d.md", i%64, i)
}

func fixtureDigest(domain, vault, revision string, i int) [32]byte {
	h := sha256.New()
	writeLenPrefixed := func(s string) {
		var buf [4]byte
		binary.BigEndian.PutUint32(buf[:], uint32(len(s)))
		h.Write(buf[:])
		h.Write([]byte(s))
	}
	writeLenPrefixed(domain)
	writeLenPrefixed(vault)
	writeLenPrefixed(revision)
	writeLenPrefixed(strconv.Itoa(i))
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func fixtureQuery(vault, revision string, i int) string {
	sum := fixtureDigest("rhizome-cloudproto-sentinel-v1", vault, revision, i)
	return "rzms" + hex.EncodeToString(sum[:10]) + "9"
}

func fixtureNote(vault, revision string, i int) (string, sourceNote) {
	query := fixtureQuery(vault, revision, i)
	seed := fixtureDigest("rhizome-cloudproto-body-v1", vault, revision, i)
	topicA := fixtureTopics[int(seed[0])%len(fixtureTopics)]
	topicB := fixtureTopics[(int(seed[1])+1)%len(fixtureTopics)]
	corpusTag := "corpus" + hex.EncodeToString(seed[2:6])

	var paragraphCount, growBytes int
	switch sizeTier := i % 10; {
	case sizeTier < 4:
		paragraphCount, growBytes = 1, 420
	case sizeTier < 8:
		paragraphCount, growBytes = 4, 1150
	case sizeTier == 8:
		paragraphCount, growBytes = 9, 2200
	default:
		paragraphCount, growBytes = 14, 3300
	}

	var b strings.Builder
	b.Grow(growBytes)

	b.WriteString("---\n")
	b.WriteString("title: ")
	b.WriteString(fmt.Sprintf("Synthetic Note %05d %s\n", i, topicA))
	b.WriteString("vault_label: ")
	b.WriteString(strconv.Quote(vault))
	b.WriteString("\nrevision_label: ")
	b.WriteString(strconv.Quote(revision))
	b.WriteString("\ntags:\n  - ")
	b.WriteString(topicA)
	b.WriteString("\n  - ")
	b.WriteString(topicB)
	b.WriteString("\n---\n\n")

	b.WriteString(fmt.Sprintf("# Synthetic Note %05d\n\n", i))
	b.WriteString("Sentinel ")
	b.WriteString(query)
	b.WriteString(" identifies note ")
	b.WriteString(strconv.Itoa(i))
	b.WriteString(" in vault ")
	b.WriteString(vault)
	b.WriteString(" revision ")
	b.WriteString(revision)
	b.WriteString(" for topic ")
	b.WriteString(topicA)
	b.WriteString(" and ")
	b.WriteString(topicB)
	b.WriteString(".\n\n")

	if i > 0 {
		b.WriteString("Reference [[note-00000]] and marker ")
		b.WriteString(corpusTag)
		b.WriteString(".\n\n")
	}

	for p := 0; p < paragraphCount; p++ {
		if p > 0 && p%3 == 0 {
			b.WriteString(fmt.Sprintf("## Section %d %s\n\n", p/3, fixtureTopics[(int(seed[6])+p)%len(fixtureTopics)]))
		}
		idx := (int(seed[7+p%24]) + p + i) % len(fixtureParagraphs)
		b.WriteString(fixtureParagraphs[idx])
		b.WriteString(" ")
		b.WriteString(fmt.Sprintf("Detail %05d.%02d %s %s.\n\n", i, p, topicA, corpusTag))
	}

	body := []byte(b.String())
	return query, sourceNote{
		path:   fixturePath(i),
		body:   body,
		sha256: sha256.Sum256(body),
	}
}

// Fixture returns the unique lexical query token and exact Markdown bytes for
// the zero-based synthetic note i in the given vault and revision.
func Fixture(vault, revision string, i int) (query string, expectedBody []byte) {
	if i < 0 || validateLabel(vault) != nil || validateLabel(revision) != nil {
		return "", nil
	}
	query, note := fixtureNote(vault, revision, i)
	return query, note.body
}
