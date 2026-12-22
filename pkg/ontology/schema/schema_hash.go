package schema

import (
	"crypto/sha256"
	"encoding/hex"
	"unicode/utf8"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/lexer"

	"github.com/atomicobject/rhizome/pkg/paths"
)

// presentationArgs are the type-level @display arguments. They name and group
// types on screen and never reach a stored ontology row.
var presentationArgs = map[string]bool{"singular": true, "plural": true, "group": true, "parent": true}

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
	return withPathCase(hashAuthoredFiles(files, withoutTypePresentation), pathCase)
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

// withoutTypePresentation drops type and interface @display directives whose
// arguments are all presentation text, along with the space before them, so
// adding, editing, or removing one leaves the same bytes. Everything else,
// including comments outside the directive, field-level @display, and SDL that
// does not lex, is kept as written.
func withoutTypePresentation(data []byte) []byte {
	if !utf8.Valid(data) {
		return data
	}
	var tokens []lexer.Token
	lex := lexer.New(&ast.Source{Input: string(data)})
	for {
		token, err := lex.ReadToken()
		if err != nil {
			return data
		}
		if token.Kind == lexer.EOF {
			break
		}
		tokens = append(tokens, token)
	}
	runes := []rune(string(data))
	var kept []rune
	copied, depth := 0, 0
	for i := 0; i < len(tokens); i++ {
		switch tokens[i].Kind {
		case lexer.BraceL:
			depth++
		case lexer.BraceR:
			depth--
		case lexer.At:
			last := presentationDirectiveEnd(tokens, i)
			if depth != 0 || i == 0 || last < 0 {
				continue
			}
			cut := tokens[i-1].Pos.End
			if tokens[i-1].Kind == lexer.Comment && !endsLine(runes[tokens[last].Pos.End:]) {
				// Keep the line break, or the comment would absorb what follows.
				cut = tokens[i].Pos.Start
			}
			kept = append(kept, runes[copied:cut]...)
			copied = tokens[last].Pos.End
			i = last
		}
	}
	if copied == 0 {
		return data
	}
	return []byte(string(append(kept, runes[copied:]...)))
}

func endsLine(rest []rune) bool {
	for _, r := range rest {
		if r != ' ' && r != '\t' {
			return r == '\n' || r == '\r'
		}
	}
	return true
}

// presentationDirectiveEnd returns the index of the closing parenthesis when
// tokens[at] starts a @display directive holding only presentation strings,
// with any comments between them, and -1 otherwise.
func presentationDirectiveEnd(tokens []lexer.Token, at int) int {
	next := at
	read := func() lexer.Token {
		for next++; next < len(tokens); next++ {
			if tokens[next].Kind != lexer.Comment {
				return tokens[next]
			}
		}
		return lexer.Token{Kind: lexer.EOF}
	}
	if read().Value != "display" || read().Kind != lexer.ParenL {
		return -1
	}
	for {
		name := read()
		if name.Kind == lexer.ParenR {
			return next
		}
		if !presentationArgs[name.Value] || read().Kind != lexer.Colon {
			return -1
		}
		if value := read().Kind; value != lexer.String && value != lexer.BlockString {
			return -1
		}
	}
}
