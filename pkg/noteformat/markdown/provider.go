// Package markdown provides the projector for Rhizome's built-in Markdown
// note format.
package markdown

import (
	"fmt"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	mdstructure "github.com/atomicobject/rhizome/pkg/markdownsyntax/structure"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// Provider projects Markdown syntax using the shared Obsidian parsing
// primitives. It never reads files, resolves targets, or persists facts.
type Provider struct{}

var _ noteformat.LinkProjector = Provider{}

// New returns the built-in Markdown provider descriptor.
func New() Provider {
	return Provider{}
}

// Descriptor returns the stable Markdown provider declaration.
func (Provider) Descriptor() noteformat.Descriptor {
	return noteformat.Descriptor{
		ID:                "markdown",
		Extensions:        []string{".md"},
		ProviderVersion:   "markdown-provider-v1",
		ProjectionVersion: "markdown-projection-v9",
		OwnershipPolicy:   noteformat.OwnershipDefault,
		Capabilities: noteformat.MustCapabilities(
			noteformat.CapabilitySourceReading,
			noteformat.CapabilitySearchableContentProjection,
			noteformat.CapabilityRootMetadataReading,
			noteformat.CapabilityAuthoredLinkExtraction,
			noteformat.CapabilityFragmentTargetExtraction,
			noteformat.CapabilityRootMetadataMutation,
			noteformat.CapabilityLinkRetargeting,
			noteformat.CapabilityFileRenameMove,
			noteformat.CapabilityStructuralContentMutation,
			noteformat.CapabilityStructuralReading,
		),
	}
}

// Project produces unresolved authored facts from the sealed source snapshot.
func (p Provider) Project(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	facts, diagnostics := projectFacts(source.Path().String(), string(source.Bytes()))
	return p.projection(facts, diagnostics)
}

// ProjectLinks skips the structural parse and every fact link readers ignore.
func (p Provider) ProjectLinks(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	content := string(source.Bytes())
	frontmatter, diagnostics := projectFrontmatter(content)
	for key := range frontmatter {
		if strings.TrimSpace(key) == "" {
			// Such a key makes the root metadata invalid unless its value is dropped.
			if projection, err := p.Project(source); err != nil {
				return projection, err
			}
			break
		}
	}
	return p.projection(linkReaderFacts(source.Path().String(), content, frontmatter), diagnostics)
}

func (p Provider) projection(facts noteformat.ProjectionFacts, diagnostics []noteformat.Diagnostic) (noteformat.Projection, error) {
	descriptor := p.Descriptor()
	projection, err := noteformat.NewProjectionWithFacts(
		descriptor.ProviderVersion,
		descriptor.ProjectionVersion,
		noteformat.ProjectionStatusCurrent,
		diagnostics,
		descriptor.Capabilities,
		facts,
	)
	if err != nil {
		return noteformat.Projection{}, fmt.Errorf("project Markdown syntax: %w", err)
	}
	return projection, nil
}

func projectFrontmatter(content string) (map[string]any, []noteformat.Diagnostic) {
	frontmatter, frontmatterErr := markdownsyntax.ExtractFrontmatter(content)
	diagnostics := make([]noteformat.Diagnostic, 0, 1)
	if frontmatterErr != nil {
		diagnostics = append(diagnostics, noteformat.Diagnostic{
			Code: "markdown_frontmatter_invalid",
			// The note is projected without its root metadata, so its type and fields are lost.
			Category:          noteformat.DiagnosticCategoryMetadata,
			AffectedOperation: noteformat.DiagnosticOperationMetadataRead,
			Message:           frontmatterErr.Error(),
		})
		frontmatter = nil
	}
	return frontmatter, diagnostics
}

// linkReaderFacts are the facts Project and ProjectLinks share.
func linkReaderFacts(notePath, content string, frontmatter map[string]any) noteformat.ProjectionFacts {
	return noteformat.ProjectionFacts{
		Title:           &noteformat.TitleFact{Value: markdownsyntax.TitleValue(notePath, content, frontmatter)},
		Aliases:         aliasFacts(frontmatter),
		Links:           linkFacts(content),
		FragmentTargets: fragmentTargetFacts(content),
	}
}

func projectFacts(notePath, content string) (noteformat.ProjectionFacts, []noteformat.Diagnostic) {
	frontmatter, diagnostics := projectFrontmatter(content)
	facts := linkReaderFacts(notePath, content, frontmatter)
	facts.RootMetadata, diagnostics = appendRootMetadata(frontmatterWithTemporalProvenance(content, frontmatter), diagnostics)
	facts.Tags = tagFacts(content, frontmatter)
	facts.InlineProperties = inlinePropertyFacts(content)
	if strings.Contains(content, "]:") {
		facts.RelativeLinkDefinitions = markdownsyntax.ExtractMarkdownReferenceDefinitions(content)
	}
	facts.SearchRegions = searchRegions(content)
	facts.Structure = mdstructure.Parse(notePath, content)
	facts.Structure.Owners[0].Title = facts.Title
	for _, p := range facts.RootMetadata {
		facts.Structure.Owners[0].Properties = append(facts.Structure.Owners[0].Properties, noteformat.PropertyOccurrenceFact{Key: p.Key, Source: "frontmatter", Value: facts.Structure.AddMetadataValue(p.Value), Range: p.Range, KeyRange: p.KeyRange, ValueRange: p.ValueRange})
	}
	attributeLinks(&facts)
	return facts, diagnostics
}

func appendRootMetadata(frontmatter map[string]any, diagnostics []noteformat.Diagnostic) ([]noteformat.RootMetadataFact, []noteformat.Diagnostic) {
	keys := make([]string, 0, len(frontmatter))
	for key := range frontmatter {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	facts := make([]noteformat.RootMetadataFact, 0, len(keys))
	for _, key := range keys {
		value, err := noteformat.NewMetadataValue(frontmatter[key])
		if err != nil {
			diagnostics = append(diagnostics, noteformat.Diagnostic{
				Code:    "markdown_metadata_unsupported",
				Message: fmt.Sprintf("frontmatter %q: %v", key, err),
			})
			continue
		}
		facts = append(facts, noteformat.RootMetadataFact{Key: key, Value: value})
	}
	return facts, diagnostics
}

func aliasFacts(frontmatter map[string]any) []noteformat.AliasFact {
	aliases := obsidian.AliasListFromFrontmatter(frontmatter)
	facts := make([]noteformat.AliasFact, 0, len(aliases))
	for _, alias := range aliases {
		facts = append(facts, noteformat.AliasFact{Value: alias})
	}
	return facts
}

func tagFacts(content string, frontmatter map[string]any) []noteformat.TagFact {
	values := markdownsyntax.TagValues(content, frontmatter)
	facts := make([]noteformat.TagFact, 0, len(values))
	for _, value := range values {
		facts = append(facts, noteformat.TagFact{Value: value})
	}
	return facts
}

func inlinePropertyFacts(content string) []noteformat.InlinePropertyFact {
	properties := markdownsyntax.ExtractInlinePropertyOccurrences(content)
	facts := make([]noteformat.InlinePropertyFact, 0, len(properties))
	for _, property := range properties {
		facts = append(facts, noteformat.InlinePropertyFact{Key: property.Key, Value: property.Value})
	}
	return facts
}

func linkFacts(content string) []noteformat.UnresolvedAuthoredLinkFact {
	snapshot := markdownsyntax.ScanStructuredLinkSnapshot(content)
	if snapshot.Validate() != nil {
		return nil
	}
	facts := make([]noteformat.UnresolvedAuthoredLinkFact, 0, len(snapshot.Links))
	for _, link := range snapshot.Links {
		resolution := noteformat.LinkResolutionRelativePath
		if link.Kind == markdownsyntax.StructuredLinkWikilink {
			resolution = noteformat.LinkResolutionNoteReference
		}
		facts = append(facts, noteformat.UnresolvedAuthoredLinkFact{
			Resolution:    resolution,
			Syntax:        noteformat.AuthoredLinkSyntax(link.Kind),
			Subtype:       noteformat.AuthoredLinkSubtype(linkSubtype(link)),
			ResolverInput: link.ResolverInput(),
			Embed:         link.Embed,
			Target:        link.Target,
			Path:          link.Path,
			Fragment:      link.Fragment,
			Display:       link.Display,
			RawRange:      sourceRange(link.RawSpan),
			TargetRange:   sourceRange(link.TargetSpan),
			PathRange:     optionalRange(link.PathSpan),
			FragmentRange: optionalRange(link.FragmentSpan),
			DisplayRange:  optionalRange(link.DisplaySpan),
		})
	}
	return facts
}

func searchRegions(content string) []noteformat.SearchRegionFact {
	if content == "" {
		return nil
	}
	return []noteformat.SearchRegionFact{{
		Origin:    noteformat.SearchRegionAuthored,
		Kind:      noteformat.SearchRegionVisible,
		Text:      content,
		MediaType: "text/markdown",
		Range:     exactRange(0, len(content)),
	}}
}

func linkSubtype(link markdownsyntax.StructuredLink) string {
	if link.Embed {
		return "embed"
	}
	if link.Kind == markdownsyntax.StructuredLinkWikilink {
		switch {
		case link.Display != "":
			return "alias"
		case strings.HasPrefix(link.Fragment, "^"):
			return "block"
		case link.Fragment != "":
			return "heading"
		default:
			return "basic"
		}
	}
	if link.Fragment != "" {
		return "heading"
	}
	return "basic"
}

func fragmentTargetFacts(content string) []noteformat.FragmentTargetFact {
	targets := markdownsyntax.EnumerateMarkdownTargets(content)
	facts := make([]noteformat.FragmentTargetFact, 0, len(targets))
	for _, target := range targets {
		facts = append(facts, noteformat.FragmentTargetFact{
			Kind:           noteformat.FragmentTargetKind(target.Kind),
			Text:           target.Text,
			NormalizedText: target.NormalizedText,
			Ordinal:        target.Ordinal,
			Level:          target.Level,
			Line:           target.Line,
			Range:          exactRange(target.StartByte, target.EndByte),
		})
	}
	return facts
}

func exactRange(start, end int) noteformat.OptionalSourceRange {
	return noteformat.OptionalSourceRange{Present: true, Range: noteformat.SourceRange{StartByte: start, EndByte: end}}
}

func optionalRange(span markdownsyntax.Span) noteformat.OptionalSourceRange {
	if !span.Valid() {
		return noteformat.OptionalSourceRange{}
	}
	return exactRange(span.Start, span.End)
}

func sourceRange(span markdownsyntax.Span) noteformat.SourceRange {
	return noteformat.SourceRange{StartByte: span.Start, EndByte: span.End}
}

// Links follow the deepest syntax owner, in one source-order sweep.
func attributeLinks(facts *noteformat.ProjectionFacts) {
	owners := facts.Structure.Owners
	cursor := 0
	var stack []noteformat.OwnerFact
	for i := range facts.Links {
		link := &facts.Links[i]
		for cursor < len(owners) && owners[cursor].Range.Range.StartByte <= link.RawRange.StartByte {
			o := owners[cursor]
			cursor++
			for len(stack) > 0 && stack[len(stack)-1].Range.Range.EndByte <= o.Range.Range.StartByte {
				stack = stack[:len(stack)-1]
			}
			stack = append(stack, o)
		}
		for len(stack) > 0 && stack[len(stack)-1].Range.Range.EndByte < link.RawRange.EndByte {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			link.Owner = stack[len(stack)-1].Key
		}
	}
}
