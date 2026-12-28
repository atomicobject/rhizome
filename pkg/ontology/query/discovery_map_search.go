package query

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/validator/core"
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
		entry, fields := idx.identify(name)
		score := idx.scoreEntryAbout(entry, fields, queryCompact, tokens)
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

func (idx *schemaMapIndex) scoreEntryAbout(entry SchemaMapType, fields []*ontoschema.Field, queryCompact string, tokens []string) int {
	nameKeys := []string{entry.Name, entry.Label}
	if t := idx.schema.Types[entry.Name]; t != nil {
		nameKeys = append(nameKeys, t.PluralLabel)
	} else if it := idx.schema.Interfaces[entry.Name]; it != nil {
		nameKeys = append(nameKeys, it.PluralLabel)
	}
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
	// Search declared fields only. Universal helpers like path and ref and
	// scalar types like Int would match almost every root.
	if nt := idx.schema.Types[entry.Name]; nt != nil {
		addTokens(descTokenSet, nt.Description)
	} else if it := idx.schema.Interfaces[entry.Name]; it != nil {
		addTokens(descTokenSet, it.Description)
	}
	for _, f := range fields {
		if f == nil || !publicDiscoveryType(f.TypeName) {
			continue
		}
		addTokens(fieldTokenSet, f.Name)
		addTokens(fieldTokenSet, fieldStorage(f).edgeName)
		addTokens(descTokenSet, f.Description)
		switch f.Kind {
		case ontoschema.FieldKindEnum:
			if enum := idx.schema.EnumTypes[f.TypeName]; enum != nil {
				for _, v := range enum.Values {
					if v != nil {
						addTokens(descTokenSet, v.Name)
					}
				}
			}
		case ontoschema.FieldKindScalar:
		default:
			addTokens(fieldTokenSet, f.TypeName)
		}
	}
	for _, rel := range idx.inboundEdgesFor(entry.Name, false) {
		addTokens(fieldTokenSet, rel.viaField)
		addTokens(fieldTokenSet, rel.edgeName)
		addTokens(fieldTokenSet, rel.source)
	}

	matchedTokens := 0
	for _, tok := range tokens {
		tokMatched := false
		switch {
		case nameTokenSet[tok]:
			score += 30
			tokMatched = true
		case hasRelatedToken(nameTokenSet, tok):
			score += 18
			tokMatched = true
		}
		switch {
		case fieldTokenSet[tok]:
			score += 20
			tokMatched = true
		case hasRelatedToken(fieldTokenSet, tok):
			score += 10
			tokMatched = true
		}
		if descTokenSet[tok] || hasRelatedToken(descTokenSet, tok) {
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

func hasRelatedToken(set map[string]bool, query string) bool {
	if len(query) < 3 {
		return false
	}
	if strings.HasSuffix(query, "ies") && set[strings.TrimSuffix(query, "ies")+"y"] {
		return true
	}
	for tok := range set {
		if strings.HasPrefix(tok, query) || (len(tok) >= 3 && (query == tok+"s" || query == tok+"es")) {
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
	// Use the same spelling repair as GraphQL. Only compare identifiers, never
	// an arbitrary question or an internal execution type.
	if len(requested) > 128 || strings.ContainsAny(requested, " \t\r\n") {
		return nil
	}
	names := map[string]bool{}
	for name := range schema.Types {
		if publicDiscoveryType(name) && exec.Schema.Types[name] != nil {
			names[name] = true
		}
	}
	for name := range schema.Interfaces {
		if publicDiscoveryType(name) && exec.Schema.Types[name] != nil {
			names[name] = true
		}
	}
	suggestions := core.SuggestionList(requested, sortedStringKeys(names))
	return append([]string(nil), suggestions[:min(limit, len(suggestions))]...)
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
