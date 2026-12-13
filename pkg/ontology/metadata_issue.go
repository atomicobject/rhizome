package ontology

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/noteformat"
)

// IssueCodeNoteMetadataInvalid reports a note whose metadata (Markdown
// frontmatter, an HTML metadata block) does not read. The note is indexed
// without those properties, so its declared type and fields are missing.
const IssueCodeNoteMetadataInvalid = "note_metadata_invalid"

var yamlErrorPrefix = regexp.MustCompile(`^yaml: (line \d+: )?`)

// metadataIssues turns a provider's metadata diagnostic into a validation
// issue, naming the field and line when the parser gives them.
func metadataIssues(doc *noteDoc) []ValidationIssue {
	var issues []ValidationIssue
	for _, diagnostic := range doc.Projection.Diagnostics {
		if diagnostic.Category != noteformat.DiagnosticCategoryMetadata {
			continue
		}
		line, field := markdownsyntax.FrontmatterErrorLocation(doc.Content, diagnostic.Message)
		if line == 0 && diagnostic.Range.Present && diagnostic.Range.Range.StartByte <= len(doc.Content) {
			line = strings.Count(doc.Content[:diagnostic.Range.Range.StartByte], "\n") + 1
		}
		where := "metadata"
		if field != "" {
			where = fmt.Sprintf("field %q", field)
		}
		if line > 0 {
			where += fmt.Sprintf(" at line %d", line)
		}
		issues = append(issues, ValidationIssue{
			Code:      IssueCodeNoteMetadataInvalid,
			NotePath:  doc.Path,
			FieldName: field,
			Line:      line,
			FixTarget: doc.Path,
			Message: fmt.Sprintf("note %s does not read (%s); the note is indexed without its properties, so its type and fields are missing",
				where, yamlErrorPrefix.ReplaceAllString(diagnostic.Message, "")),
		})
	}
	return issues
}
