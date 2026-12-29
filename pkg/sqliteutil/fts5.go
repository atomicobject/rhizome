package sqliteutil

import (
	"slices"
	"strings"
	"unicode"
)

// FTS5QueryFromText converts free-form user text into a safe FTS5 MATCH expression.
//
// It intentionally does not accept FTS5 query syntax; it extracts "word-ish" tokens
// and joins them with OR to produce a broad-but-rankable lexical query.
func FTS5QueryFromText(text string) string {
	baseExpr, digitExpr := FTS5QueryPartsFromText(text)
	if baseExpr == "" {
		return ""
	}
	if digitExpr == "" {
		return baseExpr
	}
	// Partition into disjoint branches so rows without the digit match only the
	// NOT branch (preserving exact 1x base BM25) and rows with both match only
	// the AND branch (1x base + 1x digit BM25), while unrelated digit-only rows
	// never match.
	return "((" + baseExpr + ") NOT (" + digitExpr + ")) OR ((" + baseExpr + ") AND (" + digitExpr + "))"
}

// FTS5QueryPartsFromText separates base lexical terms from optional
// distinguishing single-digit terms so callers such as intel search can gate
// digit credit on a non-path base match and keep hit flags derived from base
// terms only.
func FTS5QueryPartsFromText(text string) (baseExpr, digitExpr string) {
	rawTokens := fts5Tokens(text)
	if len(rawTokens) == 0 {
		return "", ""
	}

	tokens := slices.Clone(rawTokens)
	// Remove stopwords only when the query is "sentence-y" enough.
	if len(tokens) >= 4 {
		tokens = slices.DeleteFunc(tokens, isStopword)
	}

	// Retain a distinguishing single digit only alongside a meaningful
	// non-stopword word token; bare numbers, stopword-only queries, and
	// single-letter noise stay dropped.
	keepSingleDigits := hasContextualWordToken(tokens)
	tooShort := func(tok string) bool {
		if len(tok) >= 2 {
			return false
		}
		return !(keepSingleDigits && isSingleDigit(tok))
	}
	tokens = slices.DeleteFunc(tokens, tooShort)

	// If we stripped everything, fall back to the raw tokens without ultra-short noise.
	if len(tokens) == 0 {
		tokens = slices.DeleteFunc(rawTokens, func(tok string) bool { return len(tok) < 2 })
	}

	// Deduplicate (preserving order). Count only base terms toward maxBaseTokens
	// so numbered lists cannot crowd out real words; digits are naturally capped at 10.
	seen := make(map[string]struct{}, len(tokens))
	baseTerms := make([]string, 0, len(tokens))
	var digitTerms []string
	const maxBaseTokens = 12
	for _, tok := range tokens {
		if _, ok := seen[tok]; ok {
			continue
		}
		seen[tok] = struct{}{}
		quoted := `"` + tok + `"`
		if isSingleDigit(tok) {
			digitTerms = append(digitTerms, quoted)
			continue
		}
		if len(baseTerms) < maxBaseTokens {
			baseTerms = append(baseTerms, quoted)
		}
	}

	if len(baseTerms) == 0 {
		return "", ""
	}
	return strings.Join(baseTerms, " OR "), strings.Join(digitTerms, " OR ")
}

func isSingleDigit(tok string) bool {
	return len(tok) == 1 && tok[0] >= '0' && tok[0] <= '9'
}

func hasContextualWordToken(tokens []string) bool {
	for _, tok := range tokens {
		if len(tok) < 2 || isStopword(tok) {
			continue
		}
		for _, r := range tok {
			if unicode.IsLetter(r) {
				return true
			}
		}
	}
	return false
}

// FTS5AllTermsQuery converts free-form text into a safe FTS5 MATCH expression
// that requires every whitespace-separated word in the title or body column.
// Each word is passed as a quoted string, so the index tokenizer decides where
// it splits: "H₂O" stays one token and "soc_2" must appear as the phrase
// "soc 2". No word is dropped. It returns "" when the text has no words.
func FTS5AllTermsQuery(text string) string {
	seen := map[string]struct{}{}
	var out []string
	for _, word := range strings.Fields(strings.ToLower(text)) {
		// A chunk without a token character (unicode61: letters, numbers,
		// private use) yields no token, and an empty phrase must not reach MATCH.
		if strings.IndexFunc(word, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Co, r) }) < 0 {
			continue
		}
		if _, ok := seen[word]; ok {
			continue
		}
		seen[word] = struct{}{}
		out = append(out, `"`+strings.ReplaceAll(word, `"`, `""`)+`"`)
	}
	if len(out) == 0 {
		return ""
	}
	return "{title body} : (" + strings.Join(out, " AND ") + ")"
}

func fts5Tokens(text string) []string {
	// We only emit tokens that are safe as FTS5 phrase terms, so we can quote
	// each term and avoid operator parsing ("OR", "NOT", etc).
	var out []string
	var buf []rune

	flush := func() {
		if len(buf) == 0 {
			return
		}
		out = append(out, strings.ToLower(string(buf)))
		buf = buf[:0]
	}

	for _, r := range text {
		// Keep letters/digits/underscore, treat everything else as a separator.
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			buf = append(buf, r)
			continue
		}
		flush()
	}
	flush()
	return out
}

func isStopword(tok string) bool {
	switch tok {
	case "a", "an", "and", "are", "as", "at",
		"be", "been", "being", "by",
		"did", "do", "does",
		"for", "from",
		"have", "has",
		"how",
		"i", "in", "is", "it",
		"not",
		"of", "on", "or",
		"that", "the", "their", "these", "this", "those", "to",
		"was", "we", "were", "what", "when", "where", "who", "why", "with",
		"you":
		return true
	default:
		return false
	}
}
