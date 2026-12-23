package schema

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/vektah/gqlparser/v2/lexer"

	"github.com/atomicobject/rhizome/pkg/paths"
)

// presentationArgs are the type-level @display arguments. They name and group
// types on screen and never reach a stored ontology row.
var presentationArgs = map[string]bool{"singular": true, "plural": true, "group": true, "parent": true}

// documentationDirectives tell people and agents how to use a type or field.
// Guides, validation and capabilities read them from the compiled schema.
var documentationDirectives = map[string]bool{"guidance": true, "policy": true}

// hashAuthoredFiles fingerprints each file's repository-relative path and the
// bytes content returns for it.
func hashAuthoredFiles(files []authoredSchemaFile, content func([]byte) []byte) string {
	hasher := sha256.New()
	for _, file := range files {
		_, _ = hasher.Write([]byte(file.rel))
		_, _ = hasher.Write([]byte{0})
		_, _ = hasher.Write(content(file.data))
		_, _ = hasher.Write([]byte{0})
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func sourceHash(files []authoredSchemaFile, pathCase paths.CasePolicy) string {
	return withPathCase(hashAuthoredFiles(files, func(data []byte) []byte { return data }), pathCase)
}

func materializationHash(files []authoredSchemaFile, pathCase paths.CasePolicy) string {
	return withPathCase(hashAuthoredFiles(files, materializedSDL), pathCase)
}

// withPathCase qualifies a schema hash by case policy. Path selectors admit
// different notes under each policy, so a vault copied to a filesystem with
// the other policy rematerializes; exact roots keep the authored hash.
func withPathCase(hash string, pathCase paths.CasePolicy) string {
	if pathCase == paths.CaseExact {
		return hash
	}
	return hash + "-case" + pathCase.String()
}

// materializedSDL returns the tokens of an authored file that can change a
// stored row. It leaves out comments, descriptions, @guidance, @policy, and the
// type-level @display directives that only name and group a type: those are read
// from the compiled schema. Working on tokens also leaves out formatting, so the
// space around removed text never matters. SDL that does not lex is returned as
// written.
func materializedSDL(data []byte) []byte {
	tokens, ok := lexSDL(string(data))
	if !ok {
		return data
	}
	var out bytes.Buffer
	braces, brackets := 0, 0
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		switch token.Kind {
		case lexer.BraceL:
			braces++
		case lexer.BraceR:
			braces--
		case lexer.BracketL:
			brackets++
		case lexer.BracketR:
			brackets--
		case lexer.String, lexer.BlockString:
			if brackets == 0 && (i == 0 || tokens[i-1].Kind != lexer.Colon && tokens[i-1].Kind != lexer.Equals) {
				continue // a description, because every string value follows one of these
			}
		case lexer.At:
			last := documentationDirectiveEnd(tokens, i)
			if last < 0 && braces == 0 {
				last = presentationDirectiveEnd(tokens, i)
			}
			if last >= 0 {
				i = last
				continue
			}
		}
		fmt.Fprintf(&out, "%d %q\n", token.Kind, token.Value)
	}
	return out.Bytes()
}

// documentationDirectiveEnd returns the index of the last token of a @guidance
// or @policy directive that starts at tokens[at], and -1 for anything else.
func documentationDirectiveEnd(tokens []lexer.Token, at int) int {
	if at+1 >= len(tokens) || !documentationDirectives[tokens[at+1].Value] {
		return -1
	}
	if at+2 >= len(tokens) || tokens[at+2].Kind != lexer.ParenL {
		return at + 1
	}
	return closingParen(tokens, at+2)
}

// presentationDirectiveEnd returns the index of the closing parenthesis when
// tokens[at] starts a @display directive holding only presentation strings, and
// -1 otherwise.
func presentationDirectiveEnd(tokens []lexer.Token, at int) int {
	if at+2 >= len(tokens) || tokens[at+1].Value != "display" || tokens[at+2].Kind != lexer.ParenL {
		return -1
	}
	for next := at + 3; next < len(tokens); next += 3 {
		if tokens[next].Kind == lexer.ParenR {
			return next
		}
		if next+2 >= len(tokens) || !presentationArgs[tokens[next].Value] || tokens[next+1].Kind != lexer.Colon {
			return -1
		}
		if value := tokens[next+2].Kind; value != lexer.String && value != lexer.BlockString {
			return -1
		}
	}
	return -1
}
