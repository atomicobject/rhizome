package operations

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"

	// TagMutationSummary represents the result of a tag mutation operation
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

type TagMutationSummary struct {
	NotesTouched int            `json:"notesTouched"`
	TagChanges   map[string]int `json:"tagChanges"` // tag -> number of notes where this tag was changed
	FilesChanged []string       `json:"filesChanged,omitempty"`
}

func runTagMutations(ctx context.Context, notes []string, processor fileMutationProcessor, workers int) (TagMutationSummary, error) {
	summary, err := runFileMutations(ctx, notes, processor, workers)
	return TagMutationSummary{
		NotesTouched: summary.notesTouched,
		TagChanges:   summary.changes,
		FilesChanged: summary.filesChanged,
	}, err
}

// processDeleteFile handles deletion of tags from a single file
func processDeleteFile(vaultPaths paths.VaultPaths, tagsToDelete []string, dryRun bool) fileMutationProcessor {
	return func(ctx context.Context, notePath string) fileMutation {
		source, err := readMutationSource(ctx, vaultPaths, notePath)
		if err != nil {
			return fileMutation{err: err}
		}
		if source.readErr != nil {
			return fileMutation{}
		}

		newContent, changed := obsidian.RemoveTags(source.content, tagsToDelete)
		if !changed {
			return fileMutation{}
		}

		return finishTagMutation(ctx, vaultPaths, notePath, source, newContent, tagsToDelete, dryRun)
	}
}

// processRenameFile handles renaming of tags in a single file
func processRenameFile(vaultPaths paths.VaultPaths, fromTags []string, toTag string, dryRun bool) fileMutationProcessor {
	return func(ctx context.Context, notePath string) fileMutation {
		source, err := readMutationSource(ctx, vaultPaths, notePath)
		if err != nil {
			return fileMutation{err: err}
		}
		if source.readErr != nil {
			return fileMutation{}
		}

		newContent, changed := obsidian.ReplaceTags(source.content, fromTags, toTag)
		if !changed {
			return fileMutation{}
		}

		return finishTagMutation(ctx, vaultPaths, notePath, source, newContent, fromTags, dryRun)
	}
}

func finishTagMutation(ctx context.Context, vaultPaths paths.VaultPaths, notePath string, source mutationSource, newContent string, tags []string, dryRun bool) fileMutation {
	result := fileMutation{
		notesTouched: true,
		changes:      make(map[string]int),
		fileChanged:  source.rel.String(),
	}
	for _, tag := range tags {
		if hasTag(source.content, tag) {
			result.changes[tag] = 1
		}
	}
	if !dryRun {
		if err := publishFileMutation(ctx, vaultPaths, source.rel, source.abs, notePath, source.content, newContent); err != nil {
			return fileMutation{err: err}
		}
	}
	return result
}

func tagMutationInputs(ctx context.Context, vault repoconfig.VaultManager, note obsidian.NoteReader, dryRun bool) (paths.VaultPaths, []string, func(), error) {
	vaultDef, err := resolveVaultDefinition(vault)
	if err != nil {
		return paths.VaultPaths{}, nil, nil, err
	}
	release, err := acquireMutationLock(ctx, vaultDef.BasePath(), dryRun)
	if err != nil {
		return paths.VaultPaths{}, nil, nil, err
	}
	vaultPaths, err := resolveVaultPaths(vaultDef)
	if err != nil {
		release()
		return paths.VaultPaths{}, nil, nil, err
	}

	allNotes, err := note.GetNotesList(vaultDef)
	if err != nil {
		release()
		return paths.VaultPaths{}, nil, nil, fmt.Errorf("failed to get notes list: %w", err)
	}

	return vaultPaths, allNotes, release, nil
}

// isValidTagForOperation checks if a tag is valid for mutation operations
func isValidTagForOperation(tag string) bool {
	if tag == "" {
		return false
	}

	cleanTag := normalizeTagForComparison(tag)
	return markdownsyntax.IsValidTag(cleanTag)
}

// normalizeTagForComparison normalizes a tag for comparison (removes # prefix, trims, lowercases)
func normalizeTagForComparison(tag string) string {
	tag = strings.TrimPrefix(tag, "#")
	return markdownsyntax.NormalizeTag(tag)
}

// hasTag checks if content contains a specific tag (case insensitive)
func hasTag(content, tag string) bool {
	normalizedTag := normalizeTagForComparison(tag)

	// Check frontmatter
	frontmatter, err := markdownsyntax.ExtractFrontmatter(content)
	if err == nil && frontmatter != nil {
		if tags, ok := frontmatter["tags"]; ok {
			tagList := markdownsyntax.NormalizeTags(tags)
			for _, fmTag := range tagList {
				if markdownsyntax.NormalizeTag(fmTag) == normalizedTag {
					return true
				}
			}
		}
	}

	// Check hashtags
	hashtags := markdownsyntax.ExtractHashtags(content)
	for _, hashtag := range hashtags {
		cleanHashtag := hashtag
		if cleanHashtag != "" && cleanHashtag[0] == '#' {
			cleanHashtag = cleanHashtag[1:]
		}
		if markdownsyntax.NormalizeTag(cleanHashtag) == normalizedTag {
			return true
		}
	}

	return false
}

// processAddFile handles addition of tags to a single file
func processAddFile(vaultPaths paths.VaultPaths, tagsToAdd []string, dryRun bool) fileMutationProcessor {
	return func(ctx context.Context, notePath string) fileMutation {
		source, err := readMutationSource(ctx, vaultPaths, notePath)
		if err != nil {
			return fileMutation{err: err}
		}
		if source.readErr != nil {
			return fileMutation{}
		}

		newContent, changed := obsidian.AddTags(source.content, tagsToAdd)
		if !changed {
			return fileMutation{}
		}

		result := fileMutation{
			notesTouched: true,
			changes:      make(map[string]int),
			fileChanged:  source.rel.String(),
		}

		// Track which tags were actually added to this file
		for _, tag := range tagsToAdd {
			normalizedTag := normalizeTagForComparison(tag)
			if !hasTag(source.content, tag) { // Tag wasn't present before
				result.changes[normalizedTag] = 1
			}
		}

		if !dryRun {
			if err := publishFileMutation(ctx, vaultPaths, source.rel, source.abs, notePath, source.content, newContent); err != nil {
				return fileMutation{err: err}
			}
		}

		return result
	}
}
