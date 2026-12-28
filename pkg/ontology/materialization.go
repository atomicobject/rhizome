package ontology

import (
	"errors"
	"fmt"
)

// OntologyMaterializationVersion identifies the assessment and read-model
// algorithm that produced the persisted ontology projection. Increment this
// whenever unchanged source and schema inputs can produce different ontology
// evidence or rows.
//
// v4: materialized has_issues/type_ambiguous flags on assessment rows.
// v5: unanchored list-item structural fingerprints derive from owned content.
// v6: assessments record canonical catalog count and identity digest, including zero.
// v7: assessments bind catalog witnesses to the projected source content hash.
// v8: explicit non-Markdown file paths resolve in authored ontology links.
// v9: broken-link findings moved to the broken-links check; assessments no
// longer carry broken_note_link.
// v10: note titles derived from an H1 are plain text, so title-pattern
// findings and catalog labels no longer see inline Markdown.
// v11: uppercase AND/OR/NOT split selector expressions with fewer than two
// colons, so "Log AND tag:x" matches instead of reading as one property.
// v12: findings carry issue variants, and type_ambiguous records its
// candidate types.
// v13: dependency-affected sources reproject even when metadata includes them
// among direct candidates, repairing older stale link targets and findings.
// Version 14 materializes section-backed display summaries for compact reads.
// v15: full and incremental paths share embedded validation and provider-current
// type resolution; scalar and metadata-link normalization use one contract.
// Alias retirement invalidates unresolved dependencies before old aliases vanish.
// v16: note titles derived from an H1 drop a trailing Obsidian block ID.
// v17: embedded display labels retain the full headline without changing indexed titles or fields.
// v18: provider-neutral owners, record fields/presence, and relation occurrence evidence.
// v19: persisted RECORD binding context keeps scoped positional reads in the indexed logical namespace.
// v20: list-item neighbor edges include links on the item headline, and a declared type that
// differs only in case from its selector-matched type resolves to it.
// v21: structured providers, empty reference presence, cross-format references, and complete native chunk coverage.
// v22: scalar path fields reject structured leaves instead of formatting Go collections, and typed body-link
// candidates exclude incompatible basename claimants before uniqueness.
// v23: descendants of an invalid RECORD container are invalid too, so no catalog row or chunk
// names a parent without identity, and RECORD chunks take positional logical IDs from the composed
// record context.
// v24: RECORD references resolve projected file keys; property presence and wildcard membership
// and @admit preserve selected-product admission without authored identifier aliases.
// v25: quoted property matcher values compare frontmatter strings exactly, so notes admitted
// under the looser inline or case-folded comparison are retyped.
// v26: embedded records publish lexical search rows with their catalog nodes, so existing
// indexes republish records for search without embeddings.
// v27: relation occurrences name their authoring node and field, and a relation declared from
// both ends merges into one edge row instead of keeping whichever host wrote last.
// v28: an ATX heading needs a space, tab, or line end after its hashes, so a line-start
// tag such as #todo no longer becomes a heading node.
// v29: path selectors, admission and source matchers, and selector specificity compare
// spellings under the vault root filesystem's probed case policy, so notes whose folder
// casing differs from the schema on a case-insensitive root take their declared type.
// v30: a wildcard path in a matches expression selects files by glob, including
// exclusions such as notes AND NOT notes/private/**/*.md.
// v31: section_neighbor edges record authored occurrence ordinals so indexed
// outbound SUBTREE neighbors preserve authored source order.
// v32: a note whose metadata does not read (frontmatter that is not valid YAML)
// carries a note_metadata_invalid issue naming its field and line, instead of
// silently losing its type.
// v33: only a type that lists Section among its interfaces takes the Section fields.
// Directive text naming Section, such as a label, no longer adds them.
// v34: typed Markdown notes publish their authored title and introduction
// before the first heading as one lexical search row.
// v35: assessments no longer store field descriptions, which are read from the
// current schema, and Section fields are added by declaration, so text in a
// comment or description no longer hides one.
// v36: Markdown links with an angle-wrapped destination or a title resolve, so
// they contribute link targets, edges, and section neighbors.
// v37: a `#` line inside a list item's code fence no longer ends the item, so
// the item keeps the text and nested items after it.
// v38: a code fence may open on a list marker line, and a line of inline code
// that starts with three backticks opens none, so neither hides what follows.
// An unclosed fence no longer makes a list item own the rest of the note.
// v39: a value written in brackets, `(priority:: low)`, ends at the closing
// bracket, and the title before it no longer keeps the opening one.
// v40: an item a note holds directly under its title derives its ID, and an item
// that can derive none reports the missing ID.
// v41: a declared title field stores the title shown for its note, with the
// written title in rows of its own, and a link field written as a Markdown link
// resolves from the note that holds it.
// v42: a list item or section whose block ID an earlier one in the note has
// keeps its own node, instead of replacing that one.
// v43: a number without quotes in a text or ID field that loses its spelling
// carries an unquoted_number issue.
// v44: embedded link fields report missing and wrong-type targets.
// v45: RECORD strings and reference occurrences retain authored whitespace.
// v46: indented section inline properties after a bracketed property keep their
// list or paragraph context instead of being masked as indented code.
const OntologyMaterializationVersion = 46

// ErrFutureOntologyMaterialization means the persisted ontology projection was
// produced by a newer materializer than this binary understands.
var ErrFutureOntologyMaterialization = errors.New("future ontology materialization version")

func validateOntologyMaterializationVersion(version int) error {
	if version <= OntologyMaterializationVersion {
		return nil
	}
	return fmt.Errorf(
		"%w: stored version %d exceeds supported version %d; upgrade Rhizome before using this index",
		ErrFutureOntologyMaterialization,
		version,
		OntologyMaterializationVersion,
	)
}
