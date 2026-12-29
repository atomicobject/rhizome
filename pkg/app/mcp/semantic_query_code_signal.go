package mcp

import (
	"path/filepath"
	"strings"
	"unicode"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
)

func isSyntheticModuleAnchorSpan(a codeanchor.IntelAnchor) bool {
	return strings.EqualFold(strings.TrimSpace(a.Kind), "module") &&
		a.EndByte <= a.StartByte &&
		a.StartLine <= 1 &&
		a.EndLine <= 1
}

func anchorSignatureText(group semanticQueryGroup, anchors map[string]codeanchor.IntelAnchor) string {
	for _, h := range group.hits {
		if h.AnchorID == "" {
			continue
		}
		a, ok := anchors[h.AnchorID]
		if !ok {
			continue
		}
		var parts []string
		if sig := strings.TrimSpace(a.Signature); sig != "" {
			if !isLowSignalSignature(sig) {
				parts = append(parts, sig)
			}
		}
		hasDoc := false
		if doc := strings.TrimSpace(a.DocComment); doc != "" && codeOutlineDocLine(doc) != "" {
			parts = append(parts, doc)
			hasDoc = true
		}
		if len(parts) == 0 {
			continue
		}
		text := strings.TrimSpace(strings.Join(parts, "\n"))
		if !hasDoc && isLowSignalSpan(text) {
			continue
		}
		return text
	}
	return ""
}

func codeExcerptFallback(text string, maxChars int) (string, bool) {
	trimmed, truncated := trimSemanticBody(text, maxChars)
	if !isLowSignalSpan(trimmed) {
		return trimmed, truncated
	}
	start, ok := firstSubstantiveCodeOffset(text)
	if !ok || start <= 0 || start >= len(text) {
		return trimmed, truncated
	}
	slice, _ := trimSemanticBody(text[start:], maxChars)
	if isLowSignalSpan(slice) {
		return trimmed, truncated
	}
	return slice, true
}

func firstSubstantiveCodeOffset(text string) (int, bool) {
	inBlockComment := false
	inImport := false
	offset := 0
	for offset < len(text) {
		lineEnd := strings.IndexByte(text[offset:], '\n')
		var rawLine string
		var nextOffset int
		if lineEnd < 0 {
			rawLine = text[offset:]
			nextOffset = len(text)
		} else {
			rawLine = text[offset : offset+lineEnd]
			nextOffset = offset + lineEnd + 1
		}
		trim := strings.TrimSpace(rawLine)
		if trim == "" {
			offset = nextOffset
			continue
		}
		for {
			trim = strings.TrimSpace(trim)
			if trim == "" {
				break
			}
			if inBlockComment {
				end := strings.Index(trim, "*/")
				if end < 0 {
					trim = ""
					break
				}
				inBlockComment = false
				trim = trim[end+2:]
				continue
			}
			if strings.HasPrefix(trim, "/*") {
				end := strings.Index(trim[2:], "*/")
				if end < 0 {
					inBlockComment = true
					trim = ""
					break
				}
				trim = trim[2+end+2:]
				continue
			}
			break
		}
		if trim == "" {
			offset = nextOffset
			continue
		}
		if strings.HasPrefix(trim, "//") || strings.HasPrefix(trim, "#") || strings.HasPrefix(trim, "--") {
			offset = nextOffset
			continue
		}
		if inImport {
			if isImportBlockClose(trim) {
				inImport = false
			}
			offset = nextOffset
			continue
		}
		if strings.HasPrefix(trim, "import ") || strings.HasPrefix(trim, "from ") {
			inImport = strings.HasSuffix(trim, "(") || strings.HasSuffix(trim, "import(")
			offset = nextOffset
			continue
		}
		if isBoilerplateLine(trim) || isPunctuationOnlyLine(trim) {
			offset = nextOffset
			continue
		}
		return offset, true
	}
	return 0, false
}

func isImportBlockClose(trim string) bool {
	if !strings.HasPrefix(trim, ")") {
		return false
	}
	rest := strings.TrimSpace(trim[1:])
	return rest == "" || rest == ";" || strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "/*") || strings.HasPrefix(rest, "#")
}

func isBoilerplateLine(trim string) bool {
	lower := strings.ToLower(strings.TrimSpace(trim))
	if idx := strings.Index(lower, " //"); idx >= 0 {
		lower = strings.TrimSpace(lower[:idx])
	}
	if lower == "" {
		return false
	}
	switch lower {
	case "<?php", "<?", "?>":
		return true
	}
	directive := strings.TrimSpace(strings.TrimSuffix(lower, ";"))
	switch directive {
	case `"use strict"`, `'use strict'`, `"use client"`, `'use client'`, `"use server"`, `'use server'`:
		return true
	}
	switch {
	case strings.HasPrefix(lower, "#!"):
		return true
	case strings.HasPrefix(lower, "package "):
		return len(strings.Fields(lower)) == 2
	case strings.HasPrefix(lower, "import "):
		return true
	case strings.HasPrefix(lower, "from "):
		return true
	case strings.HasPrefix(lower, "using "):
		return strings.HasSuffix(lower, ";") || len(strings.Fields(lower)) <= 2
	case strings.HasPrefix(lower, "use "):
		return strings.HasSuffix(lower, ";") || strings.HasSuffix(lower, "{") || len(strings.Fields(lower)) <= 2
	case strings.HasPrefix(lower, "mod "):
		return strings.HasSuffix(lower, ";") || strings.HasSuffix(lower, "{") || len(strings.Fields(lower)) == 2
	case strings.HasPrefix(lower, "extern crate "):
		return true
	case strings.HasPrefix(lower, "namespace "):
		return strings.HasSuffix(lower, ";") || strings.HasSuffix(lower, "{") || len(strings.Fields(lower)) <= 2
	case strings.HasPrefix(lower, "module "):
		fields := strings.Fields(lower)
		if len(fields) == 2 {
			return true
		}
		return len(fields) == 3 && (fields[2] == "where" || (fields[2] == "{" && !strings.ContainsAny(fields[1], `"'`)))
	case strings.HasPrefix(lower, "declare(strict_types"):
		return true
	case strings.HasPrefix(lower, "require "), strings.HasPrefix(lower, "require_relative "):
		return strings.ContainsAny(lower, "'\"(")
	}
	return false
}

func hasMatchedCodeSymbol(match SemanticMatchPayload) bool {
	if strings.TrimSpace(match.FQN) != "" {
		return true
	}
	sym := strings.TrimSpace(match.Symbol)
	return sym != "" && sym != filepath.Base(match.Path)
}

func isPunctuationOnlyLine(trim string) bool {
	trim = strings.TrimSpace(trim)
	if trim == "" {
		return false
	}
	for _, r := range trim {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return false
		}
	}
	return true
}

func isLowSignalSpan(span string) bool {
	span = strings.TrimSpace(span)
	if span == "" {
		return true
	}
	_, ok := firstSubstantiveCodeOffset(span)
	return !ok
}

func isLowSignalNoteSpan(span string) bool {
	span = strings.TrimSpace(span)
	if span == "" {
		return true
	}
	for _, line := range strings.Split(span, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "//") || strings.HasPrefix(trim, "#") || strings.HasPrefix(trim, "--") {
			continue
		}
		if isPunctuationOnlyLine(trim) {
			continue
		}
		return false
	}
	return true
}

func isLowSignalBody(matchType string, plan contentPlan, body string) bool {
	body = strings.TrimSpace(body)
	if body == "" {
		return true
	}
	if matchType == "note" {
		return isLowSignalNoteSpan(body)
	}
	if plan == planSignature {
		return codeOutlineDocLine(body) == ""
	}
	return isLowSignalSpan(body)
}

func isLowSignalSignature(sig string) bool {
	sig = strings.TrimSpace(sig)
	return sig == "" || isBoilerplateLine(sig)
}

func codeSignatureLine(trim string) string {
	candidate := stripOutlineLinePrefix(trim)
	lower := strings.ToLower(candidate)
	switch {
	case strings.HasPrefix(lower, "func "),
		strings.HasPrefix(lower, "fn "),
		strings.HasPrefix(lower, "pub "),
		strings.HasPrefix(lower, "def "),
		strings.HasPrefix(lower, "async "),
		strings.HasPrefix(lower, "function "),
		strings.HasPrefix(lower, "export "),
		strings.HasPrefix(lower, "class "),
		strings.HasPrefix(lower, "interface "),
		strings.HasPrefix(lower, "trait "),
		strings.HasPrefix(lower, "impl "),
		strings.HasPrefix(lower, "struct "),
		strings.HasPrefix(lower, "enum "),
		strings.HasPrefix(lower, "type "),
		strings.HasPrefix(lower, "record "),
		strings.HasPrefix(lower, "abstract "),
		strings.HasPrefix(lower, "final "),
		strings.HasPrefix(lower, "sealed "),
		strings.HasPrefix(lower, "internal "),
		strings.HasPrefix(lower, "public "),
		strings.HasPrefix(lower, "private "),
		strings.HasPrefix(lower, "protected "):
		return trim
	}
	if strings.Contains(candidate, "(") && (strings.Contains(candidate, "{") || strings.HasSuffix(candidate, ")") || strings.Contains(candidate, "=>")) {
		if !strings.HasPrefix(lower, "return ") && !strings.Contains(lower, "require(") {
			return trim
		}
	}
	return ""
}

func stripOutlineLinePrefix(trim string) string {
	if len(trim) < 3 || trim[0] != 'L' {
		return trim
	}
	i := 1
	for i < len(trim) && trim[i] >= '0' && trim[i] <= '9' {
		i++
	}
	if i > 1 && i < len(trim) && trim[i] == ' ' {
		return strings.TrimSpace(trim[i+1:])
	}
	return trim
}

func prioritizeMatchedModuleAnchor(outline []codeanchor.IntelAnchor, match SemanticMatchPayload) []codeanchor.IntelAnchor {
	targetFQN := strings.TrimSpace(match.FQN)
	targetSym := strings.TrimSpace(match.Symbol)
	if targetSym == filepath.Base(match.Path) {
		targetSym = ""
	}
	if targetFQN == "" && targetSym == "" {
		return outline
	}
	bestIdx := -1
	for i, a := range outline {
		if strings.EqualFold(strings.TrimSpace(a.Kind), "module") || strings.TrimSpace(a.Symbol) == "" {
			continue
		}
		if targetFQN != "" && strings.EqualFold(strings.TrimSpace(a.FQN), targetFQN) {
			bestIdx = i
			break
		}
		if bestIdx < 0 && targetSym != "" && strings.EqualFold(strings.TrimSpace(a.Symbol), targetSym) {
			bestIdx = i
		}
	}
	if bestIdx <= 0 {
		return outline
	}
	reordered := make([]codeanchor.IntelAnchor, 0, len(outline))
	reordered = append(reordered, outline[bestIdx])
	reordered = append(reordered, outline[:bestIdx]...)
	reordered = append(reordered, outline[bestIdx+1:]...)
	return reordered
}
