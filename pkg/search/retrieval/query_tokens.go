package retrieval

import (
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/search/queryframe"
)

func filterDocTokens(tokens []string) []string {
	docWords := map[string]struct{}{
		"doc":           {},
		"docs":          {},
		"document":      {},
		"documents":     {},
		"documentation": {},
	}
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if _, ok := docWords[tok]; ok {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func hasNonSingleDigitToken(tokens []string) bool {
	for _, tok := range tokens {
		if !isSingleDigitToken(tok) {
			return true
		}
	}
	return false
}

func isSingleDigitToken(tok string) bool {
	return len(tok) == 1 && tok[0] >= '0' && tok[0] <= '9'
}

func splitSingleDigitTokens(tokens []string) (words, digits []string) {
	for _, tok := range tokens {
		if isSingleDigitToken(tok) {
			digits = append(digits, tok)
		} else {
			words = append(words, tok)
		}
	}
	return words, digits
}

func containsAllTokens(haystack, needles []string) bool {
	for _, needle := range needles {
		if !slices.Contains(haystack, needle) {
			return false
		}
	}
	return true
}

func tokenMatchScore(tokens []string, haystack string) float64 {
	if len(tokens) == 0 {
		return 0
	}
	haystackLower := strings.ToLower(haystack)
	var haystackTerms []string
	hits := 0
	matchedNonDigit := false
	for _, tok := range tokens {
		if isSingleDigitToken(tok) {
			if haystackTerms == nil {
				haystackTerms = queryframe.PhraseTerms(haystack)
			}
			if slices.Contains(haystackTerms, tok) {
				hits++
			}
			continue
		}
		if strings.Contains(haystackLower, tok) {
			hits++
			matchedNonDigit = true
		}
	}
	if !matchedNonDigit {
		return 0
	}
	return float64(hits) / float64(len(tokens))
}
