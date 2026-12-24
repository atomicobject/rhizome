package query

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

func (idx *schemaMapIndex) rankTypesAbout(about string) []string {
	tokens := searchTokens(about)
	queryCompact := compactSearchKey(about)
	if len(tokens) == 0 && queryCompact == "" {
		return nil
	}
	type scoredType struct {
		name    string
		score   int
		hasRoot bool
	}
	var scored []scoredType
	for _, name := range idx.domainTypes {
		entry := idx.entry(name)
		score := idx.scoreEntryAbout(entry, queryCompact, tokens)
		if score > 0 {
			scored = append(scored, scoredType{name: name, score: score, hasRoot: entry.Root != nil})
		}
	}
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if scored[i].hasRoot != scored[j].hasRoot {
			return scored[i].hasRoot
		}
		return scored[i].name < scored[j].name
	})
	out := make([]string, len(scored))
	for i, item := range scored {
		out[i] = item.name
	}
	return out
}

func (idx *schemaMapIndex) scoreEntryAbout(entry SchemaMapType, queryCompact string, tokens []string) int {
	nameKeys := []string{entry.Name, entry.Label}
	if entry.Root != nil {
		nameKeys = append(nameKeys, entry.Root.Name)
	}
	nameKeys = append(nameKeys, entry.Aliases...)

	nameTokenSet := map[string]bool{}
	score := 0
	for _, key := range nameKeys {
		compact := compactSearchKey(key)
		if compact == "" {
			continue
		}
		if queryCompact != "" {
			if compact == queryCompact {
				score += 100
			} else if len(queryCompact) >= 3 && strings.Contains(compact, queryCompact) {
				score += 60
			}
		}
		for _, tok := range searchTokens(key) {
			nameTokenSet[tok] = true
		}
	}

	fieldTokenSet := map[string]bool{}
	descTokenSet := map[string]bool{}
	addTokens := func(target map[string]bool, raw string) {
		for _, tok := range searchTokens(raw) {
			target[tok] = true
		}
	}
	if nt := idx.schema.Types[entry.Name]; nt != nil {
		addTokens(descTokenSet, nt.Description)
		for _, f := range nt.Fields {
			if f != nil {
				addTokens(descTokenSet, f.Description)
			}
		}
	} else if iface := idx.schema.Interfaces[entry.Name]; iface != nil {
		addTokens(descTokenSet, iface.Description)
		for _, f := range iface.Fields {
			if f != nil {
				addTokens(descTokenSet, f.Description)
			}
		}
	} else {
		addTokens(descTokenSet, entry.Description)
	}
	for _, f := range entry.Fields {
		addTokens(fieldTokenSet, f.Name)
		for _, ev := range f.EnumValues {
			addTokens(descTokenSet, ev)
		}
	}
	for _, rel := range entry.Outbound {
		addTokens(fieldTokenSet, rel.Field)
		addTokens(fieldTokenSet, rel.Target)
	}
	for _, rel := range entry.Inbound {
		addTokens(fieldTokenSet, rel.Field)
		addTokens(fieldTokenSet, rel.ViaField)
		addTokens(fieldTokenSet, rel.Source)
	}

	matchedTokens := 0
	for _, tok := range tokens {
		tokMatched := false
		switch {
		case nameTokenSet[tok]:
			score += 30
			tokMatched = true
		case hasPrefixOrSubstringToken(nameTokenSet, tok):
			score += 18
			tokMatched = true
		}
		switch {
		case fieldTokenSet[tok]:
			score += 20
			tokMatched = true
		case hasPrefixOrSubstringToken(fieldTokenSet, tok):
			score += 10
			tokMatched = true
		}
		if descTokenSet[tok] || hasPrefixOrSubstringToken(descTokenSet, tok) {
			score += 8
			tokMatched = true
		}
		if tokMatched {
			matchedTokens++
		}
	}
	if len(tokens) > 0 && matchedTokens > 0 {
		score += (25 * matchedTokens) / len(tokens)
	}
	return score
}

func hasPrefixOrSubstringToken(set map[string]bool, query string) bool {
	if len(query) < 3 {
		return false
	}
	for tok := range set {
		if strings.Contains(tok, query) || (len(tok) >= 3 && strings.Contains(query, tok)) {
			return true
		}
	}
	return false
}

func unknownPublicTypeError(schema *ontoschema.Schema, exec *ExecutableSchema, requested string) error {
	suggestions := nearbyPublicTypes(schema, exec, requested, schemaMapMaxSuggestions)
	if len(suggestions) > 0 {
		return fmt.Errorf("public query type %q not found; nearby public types: %s", requested, strings.Join(suggestions, ", "))
	}
	return fmt.Errorf("public query type %q not found", requested)
}

func nearbyPublicTypes(schema *ontoschema.Schema, exec *ExecutableSchema, requested string, limit int) []string {
	queryCompact := compactSearchKey(requested)
	queryTokens := searchTokens(requested)
	if queryCompact == "" && len(queryTokens) == 0 {
		return nil
	}

	candidateSet := map[string]bool{}
	if schema != nil {
		for name := range schema.Types {
			if publicDiscoveryType(name) && exec.Schema.Types[name] != nil {
				candidateSet[name] = true
			}
		}
		for name := range schema.Interfaces {
			if publicDiscoveryType(name) && exec.Schema.Types[name] != nil {
				candidateSet[name] = true
			}
		}
	}
	if len(candidateSet) == 0 && exec != nil && exec.Schema != nil {
		for name, def := range exec.Schema.Types {
			if publicDiscoveryType(name) && !def.BuiltIn && (def.Kind == ast.Object || def.Kind == ast.Interface) && name != exec.Schema.Query.Name {
				candidateSet[name] = true
			}
		}
	}

	type scoredCandidate struct {
		name  string
		score int
	}
	var matches []scoredCandidate
	for _, name := range sortedDiscoveryNames(candidateSet) {
		best := 0
		keys := []string{name, queryRootFieldName(name)}
		if schema != nil {
			if nt := schema.Types[name]; nt != nil {
				if nt.Label != "" {
					keys = append(keys, nt.Label)
				}
				if nt.PluralLabel != "" {
					keys = append(keys, nt.PluralLabel)
				}
				keys = append(keys, nt.DeclaredTypes...)
			}
		}
		for _, key := range keys {
			candCompact := compactSearchKey(key)
			if candCompact == "" {
				continue
			}
			s := 0
			switch {
			case candCompact == queryCompact:
				s = 100
			case strings.HasPrefix(candCompact, queryCompact) || strings.HasPrefix(queryCompact, candCompact):
				if min(len(candCompact), len(queryCompact)) >= 3 {
					s = 75
				}
			case len(queryCompact) >= 3 && (strings.Contains(candCompact, queryCompact) || strings.Contains(queryCompact, candCompact)):
				s = 60
			default:
				dist := levenshteinDistance(queryCompact, candCompact)
				maxDist := max(2, max(len(queryCompact), len(candCompact))/3)
				if len(queryCompact) >= 3 && dist <= maxDist {
					s = 50 - dist*8
				}
			}
			if s > best {
				best = s
			}
		}
		if len(queryTokens) > 0 {
			candTokens := map[string]bool{}
			for _, tok := range searchTokens(name) {
				candTokens[tok] = true
			}
			overlap := 0
			for _, qt := range queryTokens {
				if candTokens[qt] || hasPrefixOrSubstringToken(candTokens, qt) {
					overlap++
				}
			}
			if overlap > 0 {
				tokenScore := 30 + (20*overlap)/len(queryTokens)
				if tokenScore > best {
					best = tokenScore
				}
			}
		}
		if best > 0 {
			matches = append(matches, scoredCandidate{name: name, score: best})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].name < matches[j].name
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i] = m.name
	}
	return out
}

func compactSearchKey(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func searchTokens(raw string) []string {
	runes := []rune(raw)
	var parts []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(cur) > 0 && unicode.IsUpper(r) {
			prev := cur[len(cur)-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()

	seen := map[string]bool{}
	var longTokens, allTokens []string
	for _, tok := range parts {
		if seen[tok] {
			continue
		}
		seen[tok] = true
		allTokens = append(allTokens, tok)
		if len(tok) >= 2 {
			longTokens = append(longTokens, tok)
		}
	}
	if len(longTokens) > 0 {
		return longTokens
	}
	return allTokens
}

func levenshteinDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min(min(curr[j-1]+1, prev[j]+1), prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}
