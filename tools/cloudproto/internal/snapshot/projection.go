package snapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax/sectionparse"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readindex"
)

func verifyStandaloneCopyV2(ctx context.Context, verifyDBPath string, notes []sourceNote) error {
	st, err := readindex.OpenReadOnlyExisting(verifyDBPath, ctx, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		return fmt.Errorf("%w: open standalone copy: %w", ErrDatabaseMismatch, err)
	}
	defer func() { _ = st.Close() }()

	expected := make(map[string]noteExpectation, len(notes))
	decoded := make([]decodedNote, len(notes))
	for i, n := range notes {
		expected[n.path] = noteExpectation{
			sha256Hex: hex.EncodeToString(n.sha256[:]),
			size:      int64(len(n.body)),
		}
		decoded[i] = decodedNote{
			path:     n.path,
			body:     n.body,
			sha256:   n.sha256,
			stableID: n.stableID,
		}
	}
	return verifyDatabaseAndLexicalV2(ctx, st, expected, decoded)
}

type sectionKey struct {
	path      string
	startByte int64
}

type expectedDocSection struct {
	path        string
	title       string
	startByte   int64
	endByte     int64
	content     string
	fingerprint string
}

type expectedFTSDocSection struct {
	path  string
	title string
	body  string
}

func verifyDatabaseAndLexicalV2(ctx context.Context, st *readindex.Index, expected map[string]noteExpectation, notes []decodedNote) error {
	if err := verifyDatabaseAgainstNotes(ctx, st, expected); err != nil {
		return err
	}

	expectedSections := make(map[sectionKey]expectedDocSection, len(notes))
	sectionsByNote := make(map[string][]expectedDocSection, len(notes))
	for _, n := range notes {
		secs := extractExpectedMarkdownSections(n.path, n.body)
		sectionsByNote[n.path] = secs
		for _, sec := range secs {
			key := sectionKey{path: sec.path, startByte: sec.startByte}
			if _, dup := expectedSections[key]; dup {
				return fmt.Errorf("%w: duplicate expected section key", ErrDatabaseMismatch)
			}
			expectedSections[key] = sec
		}
	}

	sectionRows, err := st.DB().QueryContext(ctx, `
		SELECT section_id, path, title, start_byte, end_byte, content, fingerprint
		FROM intel_doc_sections
	`)
	if err != nil {
		return fmt.Errorf("%w: query intel_doc_sections: %w", ErrDatabaseMismatch, err)
	}
	seenSectionKeys := make(map[sectionKey]struct{}, len(expectedSections))
	expectedFTSByID := make(map[string]expectedFTSDocSection, len(expectedSections))
	for sectionRows.Next() {
		var sectionID, secPath, title, content, fingerprint string
		var startByte, endByte int64
		if err := sectionRows.Scan(&sectionID, &secPath, &title, &startByte, &endByte, &content, &fingerprint); err != nil {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: scan intel_doc_sections: %w", ErrDatabaseMismatch, err)
		}
		if sectionID == "" {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: empty section_id in intel_doc_sections", ErrDatabaseMismatch)
		}
		key := sectionKey{path: secPath, startByte: startByte}
		want, ok := expectedSections[key]
		if !ok {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: unexpected section in intel_doc_sections", ErrDatabaseMismatch)
		}
		if _, dup := seenSectionKeys[key]; dup {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: duplicate section in intel_doc_sections", ErrDatabaseMismatch)
		}
		if title != want.title || endByte != want.endByte || content != want.content || fingerprint != want.fingerprint {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: section content mismatch in intel_doc_sections", ErrDatabaseMismatch)
		}
		if _, dup := expectedFTSByID[sectionID]; dup {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: duplicate section_id in intel_doc_sections", ErrDatabaseMismatch)
		}
		seenSectionKeys[key] = struct{}{}
		expectedFTSByID[sectionID] = expectedFTSDocSection{
			path:  secPath,
			title: title,
			body:  content,
		}
	}
	if err := sectionRows.Close(); err != nil {
		return fmt.Errorf("%w: close intel_doc_sections: %w", ErrDatabaseMismatch, err)
	}
	if err := sectionRows.Err(); err != nil {
		return fmt.Errorf("%w: iterate intel_doc_sections: %w", ErrDatabaseMismatch, err)
	}
	if len(seenSectionKeys) != len(expectedSections) {
		return fmt.Errorf("%w: intel_doc_sections count %d does not match expected %d", ErrDatabaseMismatch, len(seenSectionKeys), len(expectedSections))
	}

	ftsRows, err := st.DB().QueryContext(ctx, `
		SELECT rowid, item_type, item_id, path, title, body
		FROM intel_fts
	`)
	if err != nil {
		return fmt.Errorf("%w: query intel_fts: %w", ErrDatabaseMismatch, err)
	}
	seenFTSSectionRowIDs := make(map[string]int64, len(expectedFTSByID))
	for ftsRows.Next() {
		var rowID int64
		var itemType, itemID, ftsPath, title, body string
		if err := ftsRows.Scan(&rowID, &itemType, &itemID, &ftsPath, &title, &body); err != nil {
			_ = ftsRows.Close()
			return fmt.Errorf("%w: scan intel_fts: %w", ErrDatabaseMismatch, err)
		}
		switch itemType {
		case "doc_section":
			want, ok := expectedFTSByID[itemID]
			if !ok {
				_ = ftsRows.Close()
				return fmt.Errorf("%w: unexpected doc_section row in intel_fts", ErrDatabaseMismatch)
			}
			if _, dup := seenFTSSectionRowIDs[itemID]; dup {
				_ = ftsRows.Close()
				return fmt.Errorf("%w: duplicate doc_section row in intel_fts", ErrDatabaseMismatch)
			}
			if ftsPath != want.path || title != want.title || body != want.body {
				_ = ftsRows.Close()
				return fmt.Errorf("%w: doc_section FTS content mismatch", ErrDatabaseMismatch)
			}
			seenFTSSectionRowIDs[itemID] = rowID
		case "note_region_visible", "note_region_supplemental", "ontology_record", "ontology_note_intro":
			if _, ok := expected[ftsPath]; !ok {
				_ = ftsRows.Close()
				return fmt.Errorf("%w: stale note FTS row for absent path", ErrDatabaseMismatch)
			}
		}
	}
	if err := ftsRows.Close(); err != nil {
		return fmt.Errorf("%w: close intel_fts: %w", ErrDatabaseMismatch, err)
	}
	if err := ftsRows.Err(); err != nil {
		return fmt.Errorf("%w: iterate intel_fts: %w", ErrDatabaseMismatch, err)
	}
	if len(seenFTSSectionRowIDs) != len(expectedFTSByID) {
		return fmt.Errorf("%w: intel_fts doc_section count %d does not match expected %d", ErrDatabaseMismatch, len(seenFTSSectionRowIDs), len(expectedFTSByID))
	}

	mapRows, err := st.DB().QueryContext(ctx, `
		SELECT item_id, fts_rowid
		FROM intel_fts_rowid
		WHERE item_type = 'doc_section'
	`)
	if err != nil {
		return fmt.Errorf("%w: query intel_fts_rowid: %w", ErrDatabaseMismatch, err)
	}
	matchedMapRows := 0
	for mapRows.Next() {
		var itemID string
		var ftsRowID int64
		if err := mapRows.Scan(&itemID, &ftsRowID); err != nil {
			_ = mapRows.Close()
			return fmt.Errorf("%w: scan intel_fts_rowid: %w", ErrDatabaseMismatch, err)
		}
		wantRowID, ok := seenFTSSectionRowIDs[itemID]
		if !ok || wantRowID != ftsRowID {
			_ = mapRows.Close()
			return fmt.Errorf("%w: intel_fts_rowid mismatch for doc_section", ErrDatabaseMismatch)
		}
		matchedMapRows++
	}
	if err := mapRows.Close(); err != nil {
		return fmt.Errorf("%w: close intel_fts_rowid: %w", ErrDatabaseMismatch, err)
	}
	if err := mapRows.Err(); err != nil {
		return fmt.Errorf("%w: iterate intel_fts_rowid: %w", ErrDatabaseMismatch, err)
	}
	if matchedMapRows != len(seenFTSSectionRowIDs) {
		return fmt.Errorf("%w: intel_fts_rowid count %d does not match expected %d", ErrDatabaseMismatch, matchedMapRows, len(seenFTSSectionRowIDs))
	}

	return verifyPositiveLexicalMatches(ctx, st, expected, notes, sectionsByNote)
}

func extractExpectedMarkdownSections(notePath string, body []byte) []expectedDocSection {
	content := string(body)
	nodes := sectionparse.Flatten(sectionparse.Parse(notePath, content))
	if len(nodes) == 0 {
		sum := sha256.Sum256(body)
		return []expectedDocSection{{
			path:        notePath,
			title:       path.Base(notePath),
			startByte:   0,
			endByte:     int64(len(content)),
			content:     content,
			fingerprint: hex.EncodeToString(sum[:]),
		}}
	}

	out := make([]expectedDocSection, 0, len(nodes))
	for _, node := range nodes {
		startByte := node.StartByte
		endByte := node.EndByte
		if endByte < startByte {
			endByte = startByte
		}
		secBody := substringBytes(content, startByte, endByte)
		sum := sha256.Sum256([]byte(secBody))
		out = append(out, expectedDocSection{
			path:        notePath,
			title:       node.Title,
			startByte:   int64(startByte),
			endByte:     int64(endByte),
			content:     secBody,
			fingerprint: hex.EncodeToString(sum[:]),
		})
	}
	return out
}

func substringBytes(s string, start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > len(s) {
		end = len(s)
	}
	if start >= end {
		return ""
	}
	return s[start:end]
}
