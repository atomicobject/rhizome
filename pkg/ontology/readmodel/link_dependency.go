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

// NoteDependencyKeys returns the keys of every link that could name notePath.
func NoteDependencyKeys(notePath string) []string {
	extension := path.Ext(notePath)
	return []string{
		LinkDependencyKey(notePath),
		LinkDependencyKey(strings.TrimSuffix(notePath, extension)),
		LinkDependencyKey(strings.TrimSuffix(path.Base(notePath), extension)),
		fileNameDependencyKey(notePath),
	}
}

// AliasDependencyKeys returns the keys of every link that could name a note's
// alias.
func AliasDependencyKeys(alias string) []string {
	return []string{LinkDependencyKey(alias), fileNameDependencyKey(alias), fileNameDependencyKey(alias + ".md")}
}

// markdownLinkDependencyKey is the file name alone. A Markdown target can match
// beside its note, at the vault root or by path suffix, and every note it can
// match has that name.
func markdownLinkDependencyKey(target string) string {
	name, _ := markdownsyntax.SplitMarkdownTarget(target)
	return fileNameDependencyKey(name)
}

// fileNameDependencyKey keeps a "#", which a file name can hold.
func fileNameDependencyKey(notePath string) string {
	if notePath = strings.TrimSpace(notePath); notePath == "" {
		return ""
	}
	name := path.Base(paths.LinkKey(strings.ReplaceAll(notePath, "\\", "/")))
	if ext := path.Ext(name); obsidian.IsDefaultNoteExtension(ext) {
		name = strings.TrimSuffix(name, ext)
	}
	return strings.TrimSpace(name)
}
