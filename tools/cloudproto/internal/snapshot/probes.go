package snapshot

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/store"
)

func verifyPositiveLexicalMatches(
	ctx context.Context,
	st *store.Store,
	expected map[string]noteExpectation,
	notes []decodedNote,
	sectionsByNote map[string][]expectedDocSection,
) error {
	if len(notes) == 0 {
		rows, err := st.SearchIntelFTSFiltered(ctx, "notes", 10, store.IntelSearchFilters{Types: []string{"note"}})
		if err != nil {
			return fmt.Errorf("%w: empty vault lexical probe failed: %w", ErrDatabaseMismatch, err)
		}
		if len(rows) != 0 {
			return fmt.Errorf("%w: empty vault lexical probe returned %d hits", ErrDatabaseMismatch, len(rows))
		}
		return nil
	}

	type noteCandidates struct {
		path   string
		tokens []string
	}
	candidates := make([]noteCandidates, len(notes))
	docFreq := make(map[string]int, len(notes)*4)

	for i, n := range notes {
		toks := selectCandidateProbeTokens(n.path, sectionsByNote[n.path])
		if len(toks) == 0 {
			return fmt.Errorf("%w: no lexical probe tokens available at index %d", ErrDatabaseMismatch, i)
		}
		candidates[i] = noteCandidates{path: n.path, tokens: toks}
		for _, tok := range toks {
			docFreq[tok]++
		}
	}

	chosenToken := make([]string, len(notes))
	for i, cand := range candidates {
		best := cand.tokens[0]
		bestFreq := docFreq[best]
		for _, tok := range cand.tokens[1:] {
			f := docFreq[tok]
			if f < bestFreq || (f == bestFreq && tok < best) {
				best = tok
				bestFreq = f
			}
		}
		chosenToken[i] = best
	}

	// Verify positive FTS5 inverted-index MATCH for every single note inside one
	// read transaction using a prepared statement.
	tx, err := st.DB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("%w: begin lexical verification tx: %w", ErrDatabaseMismatch, err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		SELECT 1
		FROM intel_fts
		WHERE intel_fts MATCH ?
		  AND item_type = 'doc_section'
		  AND path = ?
		LIMIT 1
	`)
	if err != nil {
		return fmt.Errorf("%w: prepare lexical verification query: %w", ErrDatabaseMismatch, err)
	}
	defer func() { _ = stmt.Close() }()

	for i, n := range notes {
		ftsQuery := sqliteutil.FTS5QueryFromText(chosenToken[i])
		if ftsQuery == "" {
			return fmt.Errorf("%w: empty FTS5 probe query at index %d", ErrDatabaseMismatch, i)
		}
		var present int
		if err := stmt.QueryRowContext(ctx, ftsQuery, n.path).Scan(&present); err != nil {
			return fmt.Errorf("%w: positive lexical match missing at index %d: %w", ErrDatabaseMismatch, i, err)
		}
	}
	if err := stmt.Close(); err != nil {
		return fmt.Errorf("%w: close lexical verification stmt: %w", ErrDatabaseMismatch, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: commit lexical verification tx: %w", ErrDatabaseMismatch, err)
	}

	// Also exercise the full SearchIntelFTSFiltered retrieval path on
	// representative notes without assuming synthetic sentinels.
	probeLimit := maxSearchResults * searchFetchFactor
	probeIndices := selectRepresentativeProbeIndices(len(notes), chosenToken, docFreq)
	for _, idx := range probeIndices {
		notePath := notes[idx].path
		query := chosenToken[idx]
		rows, err := st.SearchIntelFTSFiltered(ctx, query, probeLimit, store.IntelSearchFilters{Types: []string{"note"}})
		if err != nil {
			return fmt.Errorf("%w: lexical search probe failed at index %d: %w", ErrDatabaseMismatch, idx, err)
		}
		if len(rows) == 0 {
			return fmt.Errorf("%w: lexical search probe returned zero hits at index %d", ErrDatabaseMismatch, idx)
		}
		foundTarget := false
		for _, row := range rows {
			if _, ok := expected[row.Path]; !ok {
				return fmt.Errorf("%w: lexical search probe returned unexpected path at index %d", ErrDatabaseMismatch, idx)
			}
			if row.Path == notePath {
				foundTarget = true
			}
		}
		if len(rows) < probeLimit && !foundTarget {
			return fmt.Errorf("%w: lexical search probe did not return expected note at index %d", ErrDatabaseMismatch, idx)
		}
	}
	return nil
}

func selectRepresentativeProbeIndices(count int, chosenToken []string, docFreq map[string]int) []int {
	if count == 0 {
		return nil
	}
	seen := make(map[int]struct{}, 8)
	out := make([]int, 0, 8)
	add := func(idx int) {
		if idx < 0 || idx >= count {
			return
		}
		if _, ok := seen[idx]; ok {
			return
		}
		seen[idx] = struct{}{}
		out = append(out, idx)
	}
	add(0)
	if count > 2 {
		add(count / 2)
	}
	if count > 1 {
		add(count - 1)
	}
	for i := 0; i < count && len(out) < 8; i++ {
		if docFreq[chosenToken[i]] == 1 {
			add(i)
		}
	}
	return out
}

func selectCandidateProbeTokens(notePath string, sections []expectedDocSection) []string {
	var bodyASCII, bodyUnicode []string
	var titleASCII, titleUnicode []string
	for _, sec := range sections {
		a, u := extractFTSProbeTokens(sec.content)
		bodyASCII = append(bodyASCII, a...)
		bodyUnicode = append(bodyUnicode, u...)
		ta, tu := extractFTSProbeTokens(sec.title)
		titleASCII = append(titleASCII, ta...)
		titleUnicode = append(titleUnicode, tu...)
	}
	if toks := dedupeValidFTSTokens(bodyASCII); len(toks) > 0 {
		return toks
	}
	if toks := dedupeValidFTSTokens(bodyUnicode); len(toks) > 0 {
		return toks
	}
	if toks := dedupeValidFTSTokens(titleASCII); len(toks) > 0 {
		return toks
	}
	if toks := dedupeValidFTSTokens(titleUnicode); len(toks) > 0 {
		return toks
	}
	pa, pu := extractFTSProbeTokens(notePath)
	if toks := dedupeValidFTSTokens(pa); len(toks) > 0 {
		return toks
	}
	return dedupeValidFTSTokens(pu)
}

func dedupeValidFTSTokens(tokens []string) []string {
	if len(tokens) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if len(tok) < 2 {
			continue
		}
		if _, dup := seen[tok]; dup {
			continue
		}
		if sqliteutil.FTS5QueryFromText(tok) != `"`+tok+`"` {
			continue
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}
	return out
}

func isASCIILetterOrDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func isFTSTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func extractFTSProbeTokens(s string) (asciiTokens []string, unicodeTokens []string) {
	runes := []rune(s)
	n := len(runes)
	i := 0
	for i < n {
		if !isFTSTokenRune(runes[i]) {
			i++
			continue
		}
		start := i
		allASCII := true
		for i < n && isFTSTokenRune(runes[i]) {
			if !isASCIILetterOrDigit(runes[i]) {
				allASCII = false
			}
			i++
		}
		end := i

		// Skip runs adjacent to combining marks or private-use runes so our
		// tokenization matches SQLite FTS5 unicode61/porter boundaries exactly.
		if start > 0 && (unicode.IsMark(runes[start-1]) || unicode.Is(unicode.Co, runes[start-1])) {
			continue
		}
		if end < n && (unicode.IsMark(runes[end]) || unicode.Is(unicode.Co, runes[end])) {
			continue
		}
		tok := strings.ToLower(string(runes[start:end]))
		if len(tok) < 2 {
			continue
		}
		if allASCII {
			asciiTokens = append(asciiTokens, tok)
		} else {
			unicodeTokens = append(unicodeTokens, tok)
		}
	}
	return asciiTokens, unicodeTokens
}
