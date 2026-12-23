package schema

import (
	"unicode/utf8"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/lexer"
)

// lexSDL returns the tokens of input without its comments, and false when input
// does not lex. Token positions count runes.
func lexSDL(input string) ([]lexer.Token, bool) {
	if !utf8.ValidString(input) {
		return nil, false
	}
	var tokens []lexer.Token
	lex := lexer.New(&ast.Source{Input: input})
	for {
		token, err := lex.ReadToken()
		if err != nil {
			return nil, false
		}
		switch token.Kind {
		case lexer.EOF:
			return tokens, true
		case lexer.Comment:
		default:
			tokens = append(tokens, token)
		}
	}
}

// closingParen returns the index of the parenthesis that closes tokens[open],
// or -1.
func closingParen(tokens []lexer.Token, open int) int {
	depth := 0
	for i := open; i < len(tokens); i++ {
		switch tokens[i].Kind {
		case lexer.ParenL:
			depth++
		case lexer.ParenR:
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}
