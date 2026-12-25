package readmodel

import (
	"path"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// LinkDependencyKey identifies the authored target before link resolution.
// Metadata and ownership invalidation use the same key as catalog publication.
func LinkDependencyKey(value string) string {
	value = strings.TrimSpace(value)
	if target, ok := markdownsyntax.MarkdownLinkValue(value); ok {
		return markdownLinkDependencyKey(target)
	}
	if strings.HasPrefix(value, "[[") && strings.HasSuffix(value, "]]") {
		value = strings.TrimPrefix(strings.TrimSuffix(value, "]]"), "[[")
		if alias := strings.IndexByte(value, '|'); alias >= 0 {
			value = value[:alias]
		}
	}
	if fragment := strings.IndexByte(value, '#'); fragment >= 0 {
		value = value[:fragment]
	}
	return strings.TrimSuffix(paths.LinkKey(strings.TrimSpace(value)), ".md")
}

// markdownLinkDependencyKey is the file name alone. A Markdown target can match
// beside its note, at the vault root or by path suffix, and every note it can
// match has that name.
func markdownLinkDependencyKey(target string) string {
	name, _ := markdownsyntax.SplitMarkdownTarget(target)
	if name = strings.TrimSpace(name); name == "" {
		return ""
	}
	name = path.Base(paths.LinkKey(strings.ReplaceAll(name, "\\", "/")))
	if ext := path.Ext(name); obsidian.IsDefaultNoteExtension(ext) {
		name = strings.TrimSuffix(name, ext)
	}
	// A note's own key ends at the first "#", also when its file name has one.
	name, _, _ = strings.Cut(name, "#")
	return strings.TrimSpace(name)
}
