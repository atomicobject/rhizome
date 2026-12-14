//go:build cgo

package codeanchor

import (
	"bytes"
	"regexp"
	"time"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

var (
	tsTypeofImportRe = regexp.MustCompile(`\btypeof\s+import\s*\(\s*(?:"[^"\n]*"|'[^'\n]*')\s*\)`)
	tsAbstractPropRe = regexp.MustCompile(`\babstract\s*\?\s*:`)
	tsLtUniqueRe     = regexp.MustCompile(`<\s*unique\b`)
	tsSymbolWordRe   = regexp.MustCompile(`^[ \t]+symbol\b`)
)

// recoverTSTree attempts bounded, byte-length-preserving recovery for known
// tree-sitter-typescript v0.23.2 grammar quirks on valid TypeScript/TSX syntax
// (unescaped '&' in JSX text/attributes, `typeof import("...")` in type
// arguments, `abstract?:` optional property signatures, and `< unique`
// comparisons). It succeeds only when the re-parsed tree has zero syntax errors.
// Because every rewrite preserves exact byte offsets and line numbers, callers
// may extract spans and source text directly from the original content bytes.
func recoverTSTree(parser *sitter.Parser, content []byte, root *sitter.Node, isTSX bool, parseTimeout time.Duration) (*sitter.Tree, bool) {
	if parser == nil || root == nil || len(content) == 0 {
		return nil, false
	}

	rewritten := content
	currentRoot := root
	var recoveryTree *sitter.Tree

	for pass := 0; pass < 4; pass++ {
		next, changed := rewriteTSGrammarQuirks(rewritten, currentRoot, isTSX)
		if !changed {
			break
		}
		if len(next) != len(content) {
			break
		}
		rewritten = next
		if recoveryTree != nil {
			recoveryTree.Close()
			recoveryTree = nil
		}
		var timedOut bool
		var err error
		recoveryTree, timedOut, err = parseTreeWithTimeout(parser, rewritten, parseTimeout)
		if err != nil || timedOut || recoveryTree == nil {
			if recoveryTree != nil {
				recoveryTree.Close()
			}
			return nil, false
		}
		currentRoot = recoveryTree.RootNode()
		if !currentRoot.HasError() {
			return recoveryTree, true
		}
	}

	if recoveryTree != nil {
		recoveryTree.Close()
	}
	return nil, false
}

func rewriteTSGrammarQuirks(content []byte, root *sitter.Node, isTSX bool) ([]byte, bool) {
	var jsxAmpOffsets []int
	errorLines := make(map[int]int) // lineStart -> lineEnd

	recordLine := func(offset int) {
		if offset < 0 {
			offset = 0
		}
		if offset > len(content) {
			offset = len(content)
		}
		lineStart := bytes.LastIndexByte(content[:offset], '\n') + 1
		lineEnd := len(content)
		if rel := bytes.IndexByte(content[offset:], '\n'); rel >= 0 {
			lineEnd = offset + rel
		}
		errorLines[lineStart] = lineEnd
	}

	var walk func(*sitter.Node)
	walk = func(n *sitter.Node) {
		if n == nil {
			return
		}
		if n.IsError() || n.IsMissing() {
			sb := int(n.StartByte())
			recordLine(sb)
			// Multi-line expressions (such as `fn<typeof import(...)>(\n  arg,\n)`)
			// often surface the tree-sitter ERROR node on the following line.
			lineStart := bytes.LastIndexByte(content[:min(sb, len(content))], '\n') + 1
			if lineStart > 0 {
				recordLine(lineStart - 1)
			}
			if isTSX && n.IsError() && sb >= 0 && sb < len(content) && content[sb] == '&' {
				if parent := n.Parent(); parent != nil {
					switch parent.Kind() {
					case "jsx_element", "jsx_fragment", "string":
						jsxAmpOffsets = append(jsxAmpOffsets, sb)
					}
				}
			}
		}
		if !n.HasError() {
			return
		}
		for i := uint(0); i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(root)

	if len(jsxAmpOffsets) == 0 && len(errorLines) == 0 {
		return nil, false
	}

	var out []byte
	ensureCopy := func() {
		if out == nil {
			out = make([]byte, len(content))
			copy(out, content)
		}
	}

	changed := false
	for _, off := range jsxAmpOffsets {
		if off >= 0 && off < len(content) && content[off] == '&' {
			ensureCopy()
			if out[off] != ' ' {
				out[off] = ' '
				changed = true
			}
		}
	}
	// Resolve isolated JSX ampersand errors in their own pass first so an
	// unrelated runtime `typeof import(...)` in the same statement is never
	// touched when fixing the JSX error alone produces a clean tree.
	if changed {
		return out, true
	}

	// Pass 2 priority: contextual keyword quirks (`abstract?:` and `< unique`)
	// before generic `typeof import(...)` rewrites.
	for lineStart, lineEnd := range errorLines {
		if lineStart < 0 || lineEnd > len(content) || lineStart >= lineEnd {
			continue
		}
		line := content[lineStart:lineEnd]
		if out != nil {
			line = out[lineStart:lineEnd]
		}

		// 1) Contextual keyword `abstract` as an optional property signature (`abstract?:`).
		if bytes.Contains(line, []byte("abstract")) {
			matches := tsAbstractPropRe.FindAllIndex(line, -1)
			for _, m := range matches {
				start := lineStart + m[0]
				if start+len("abstract") <= lineEnd {
					ensureCopy()
					copy(out[start:start+8], "x_prop__")
					changed = true
				}
			}
		}

		// 2) Contextual keyword `unique` after `<` in binary comparison (`a < unique.length`).
		if bytes.Contains(line, []byte("unique")) && bytes.Contains(line, []byte("<")) {
			matches := tsLtUniqueRe.FindAllIndex(line, -1)
			for _, m := range matches {
				end := lineStart + m[1]
				tail := content[end:lineEnd]
				if tsSymbolWordRe.Match(tail) {
					continue
				}
				uStart := end - len("unique")
				if uStart >= lineStart {
					ensureCopy()
					copy(out[uStart:end], "uniq_x")
					changed = true
				}
			}
		}
	}
	if changed {
		return out, true
	}

	// Pass 3 priority: `typeof import("...")` in generic type arguments (`<typeof import("...")>`).
	for lineStart, lineEnd := range errorLines {
		if lineStart < 0 || lineEnd > len(content) || lineStart >= lineEnd {
			continue
		}
		line := content[lineStart:lineEnd]
		if out != nil {
			line = out[lineStart:lineEnd]
		}
		if bytes.Contains(line, []byte("typeof")) && bytes.Contains(line, []byte("import")) {
			matches := tsTypeofImportRe.FindAllIndex(line, -1)
			for _, m := range matches {
				start, end := lineStart+m[0], lineStart+m[1]
				if end-start < 3 || isInsideCleanRuntimeTypeofImport(root, start, end) || !isTypeArgTypeofImport(content, start, end) {
					continue
				}
				ensureCopy()
				out[start] = 'a'
				out[start+1] = 'n'
				out[start+2] = 'y'
				for i := start + 3; i < end; i++ {
					out[i] = ' '
				}
				changed = true
			}
		}
	}

	if !changed {
		return nil, false
	}
	return out, true
}

// isInsideCleanRuntimeTypeofImport reports whether content[start:end] is already
// parsed as an error-free runtime `typeof import(...)` expression in the
// original AST, so recovery never rewrites real runtime dynamic imports.
func isInsideCleanRuntimeTypeofImport(root *sitter.Node, start, end int) bool {
	if root == nil || start < 0 || end <= start {
		return false
	}
	uStart := uint(start)
	uEnd := uint(end)
	var unary *sitter.Node
	curr := root
	for curr != nil {
		if curr.Kind() == "unary_expression" && curr.StartByte() <= uStart && curr.EndByte() >= uEnd {
			unary = curr
		}
		var next *sitter.Node
		for i := uint(0); i < curr.ChildCount(); i++ {
			ch := curr.Child(i)
			if ch != nil && ch.StartByte() <= uStart && ch.EndByte() >= uEnd {
				next = ch
				break
			}
		}
		curr = next
	}
	if unary == nil || unary.HasError() {
		return false
	}
	parent := unary.Parent()
	if parent == nil {
		return true
	}
	switch parent.Kind() {
	case "ERROR", "type_arguments":
		return false
	case "binary_expression":
		// tree-sitter-tsx misparses `fn<typeof import("...")>()` as
		// `binary_expression(fn, '<', unary_expression(typeof import("...")))`,
		// making the enclosing statement error out. Treat it as a clean runtime
		// expression only when its enclosing statement has zero syntax errors.
		for anc := parent; anc != nil; anc = anc.Parent() {
			switch anc.Kind() {
			case "lexical_declaration", "variable_declaration", "expression_statement", "return_statement", "statement_block":
				return !anc.HasError()
			}
		}
		return false
	default:
		// A clean unary_expression directly inside array, arguments,
		// variable_declarator, assignment_expression, return_statement, etc.
		// is a genuine runtime expression, not a generic type argument.
		return true
	}
}

// isTypeArgTypeofImport reports whether content[start:end] (`typeof import(...)`)
// sits directly inside a balanced generic type-argument list (such as
// `<typeof import("./api")>` or `<T, typeof import("./api")>`), so runtime
// `typeof import("./dep")` expressions (including next to `<` comparisons in
// arrays/calls like `[a < b, typeof import("./dep"), 0]`) are never rewritten.
func isTypeArgTypeofImport(content []byte, start, end int) bool {
	if start <= 0 || end >= len(content) {
		return false
	}
	// Check immediate non-whitespace successor: must continue or close a type argument.
	j := end
	for j < len(content) && isTSWhitespace(content[j]) {
		j++
	}
	if j >= len(content) {
		return false
	}
	switch content[j] {
	case '>', ',', '[':
	case '&', '|':
		// Reject runtime logical operators `&&` and `||`; only single `&` / `|`
		// can be type-level intersection / union combinators.
		if j+1 < len(content) && content[j+1] == content[j] {
			return false
		}
	default:
		return false
	}

	// Verify there is an enclosing unmatched `<` before `start`.
	i := start - 1
	for i >= 0 && isTSWhitespace(content[i]) {
		i--
	}
	if i < 0 {
		return false
	}
	ltPos := -1
	switch content[i] {
	case '<':
		ltPos = i
	case ',':
		angleDepth := 0
		parenDepth := 0
		bracketDepth := 0
		for k := i - 1; k >= 0; k-- {
			switch content[k] {
			case '>':
				angleDepth++
			case '<':
				if angleDepth == 0 && parenDepth == 0 && bracketDepth == 0 {
					ltPos = k
					break
				}
				if angleDepth > 0 {
					angleDepth--
				}
			case ')':
				parenDepth++
			case '(':
				if parenDepth == 0 {
					return false
				}
				parenDepth--
			case ']':
				bracketDepth++
			case '[':
				if bracketDepth == 0 {
					return false
				}
				bracketDepth--
			case ';', '{', '}', '=':
				if angleDepth == 0 && parenDepth == 0 && bracketDepth == 0 {
					return false
				}
			}
			if ltPos >= 0 {
				break
			}
		}
	default:
		return false
	}
	if ltPos <= 0 {
		return false
	}
	if isTSWhitespace(content[ltPos-1]) && ltPos+1 < len(content) && isTSWhitespace(content[ltPos+1]) {
		return false
	}

	// Verify a matching closing `>` exists after `end` before any statement or
	// outer delimiter terminator (`;`, unmatched `)`, `]`, `}`). This rejects
	// `[a < b, typeof import("./dep"), 0]` because `a < b` has no closing `>`.
	angleDepth := 0
	parenDepth := 0
	bracketDepth := 0
	braceDepth := 0
	foundClose := false
	for k := end; k < len(content); k++ {
		switch content[k] {
		case '<':
			angleDepth++
		case '>':
			if angleDepth == 0 && parenDepth == 0 && bracketDepth == 0 && braceDepth == 0 {
				foundClose = true
				break
			}
			if angleDepth > 0 {
				angleDepth--
			}
		case '(':
			parenDepth++
		case ')':
			if parenDepth == 0 {
				return false
			}
			parenDepth--
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth == 0 {
				return false
			}
			bracketDepth--
		case '{':
			braceDepth++
		case '}':
			if braceDepth == 0 {
				return false
			}
			braceDepth--
		case ';':
			if angleDepth == 0 && parenDepth == 0 && bracketDepth == 0 && braceDepth == 0 {
				return false
			}
		}
		if foundClose {
			break
		}
	}
	return foundClose
}

func isTSWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}
