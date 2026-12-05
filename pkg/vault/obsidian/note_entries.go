package obsidian

import (
	"time"
)

// NoteEntry holds in-memory note content and metadata passed between graph,
// relation, and operation helpers.
type NoteEntry struct {
	Path        string
	Content     string
	Frontmatter map[string]interface{}
	Tags        []string
	ContentTime time.Time
}
