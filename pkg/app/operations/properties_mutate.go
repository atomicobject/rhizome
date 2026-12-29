package operations

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/sourceownership"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

type PropertyMutationSummary struct {
	NotesTouched    int            `json:"notesTouched"`
	PropertyChanges map[string]int `json:"propertyChanges"`
	FilesChanged    []string       `json:"filesChanged,omitempty"`
}

func propertyMutationTargets(vaultPaths paths.VaultPaths, vaultDef obsidian.VaultDefinition, note obsidian.NoteReader, files []string) ([]string, error) {
	if len(files) == 0 {
		discovered, err := note.GetNotesList(vaultDef)
		if err != nil {
			return nil, fmt.Errorf("failed to get notes list: %w", err)
		}
		return discovered, nil
	}

	targets := make([]string, len(files))
	for i, file := range files {
		rel, _, err := resolvePropertyNote(vaultPaths, file)
		if err != nil {
			return nil, err
		}
		targets[i] = rel.String()
	}
	if err := sourceownership.Check(vaultPaths.Root(), targets); err != nil {
		return nil, err
	}
	return targets, nil
}

func resolvePropertyNote(vaultPaths paths.VaultPaths, file string) (paths.NotePath, paths.AbsPath, error) {
	name := strings.TrimPrefix(filepath.ToSlash(file), "./")
	rel, err := paths.CleanNotePath(name)
	if err != nil {
		return "", "", fmt.Errorf("invalid property target %q: %w", file, err)
	}
	if rel.String() != name {
		return "", "", fmt.Errorf("cannot edit properties of %q: path normalizes to %q", file, rel)
	}
	if paths.EnsureNoteExtension(name, ".md") != rel {
		return "", "", fmt.Errorf("cannot edit properties of %q: expected a Markdown note", file)
	}
	abs, err := vaultPaths.AbsNotePath(rel)
	if err != nil {
		return "", "", fmt.Errorf("cannot resolve property target %q: %w", file, err)
	}
	if abs.String() != filepath.Join(vaultPaths.Root(), name) {
		physical, err := vaultPaths.RelNotePathStrict(abs.String())
		if err != nil {
			return "", "", fmt.Errorf("cannot resolve property target %q: %w", file, err)
		}
		if filepath.Join(vaultPaths.Root(), physical.String()) != abs.String() {
			return "", "", fmt.Errorf("cannot edit properties of %q: link target normalizes to %q", file, physical)
		}
		if obsidian.IsDefaultNoteExtension(path.Ext(physical.String())) && paths.EnsureNoteExtension(physical.String(), ".md") != physical {
			return "", "", fmt.Errorf("cannot edit properties of %q: link target %q is not a Markdown note", file, physical)
		}
	}
	return rel, abs, nil
}

func readPropertyMutationSource(ctx context.Context, vaultPaths paths.VaultPaths, notePath string) (mutationSource, error) {
	select {
	case <-ctx.Done():
		return mutationSource{}, ctx.Err()
	default:
	}

	rel, abs, err := resolvePropertyNote(vaultPaths, notePath)
	if err != nil {
		return mutationSource{}, err
	}
	data, err := os.ReadFile(abs.String())
	if err != nil {
		return mutationSource{readErr: err}, nil
	}
	return mutationSource{rel: rel, abs: abs, content: string(data)}, nil
}

func runPropertyMutations(ctx context.Context, notes []string, processor fileMutationProcessor, workers int) (PropertyMutationSummary, error) {
	summary, err := runFileMutations(ctx, notes, processor, workers)
	return PropertyMutationSummary{
		NotesTouched:    summary.notesTouched,
		PropertyChanges: summary.changes,
		FilesChanged:    summary.filesChanged,
	}, err
}

func processSetProperty(vaultPaths paths.VaultPaths, property string, value interface{}, overwrite, dryRun bool) fileMutationProcessor {
	return func(ctx context.Context, notePath string) fileMutation {
		source, err := readPropertyMutationSource(ctx, vaultPaths, notePath)
		if err != nil {
			return fileMutation{err: err}
		}
		if source.readErr != nil {
			return fileMutation{err: fmt.Errorf("failed to read file %s: %w", notePath, source.readErr)}
		}

		newContent, changed, err := obsidian.SetFrontmatterProperty(source.content, property, value, overwrite)
		if err != nil || !changed {
			return fileMutation{err: err}
		}

		if !dryRun {
			if err := publishFileMutation(ctx, vaultPaths, source.rel, source.abs, notePath, source.content, newContent); err != nil {
				return fileMutation{err: err}
			}
		}

		return fileMutation{
			notesTouched: true,
			changes:      map[string]int{property: 1},
			fileChanged:  source.rel.String(),
		}
	}
}

func processDeleteProperties(vaultPaths paths.VaultPaths, properties []string, dryRun bool) fileMutationProcessor {
	return func(ctx context.Context, notePath string) fileMutation {
		source, err := readPropertyMutationSource(ctx, vaultPaths, notePath)
		if err != nil {
			return fileMutation{err: err}
		}
		if source.readErr != nil {
			return fileMutation{err: fmt.Errorf("failed to read file %s: %w", notePath, source.readErr)}
		}

		fm, _ := markdownsyntax.ExtractFrontmatter(source.content)
		var presentProps []string
		if fm != nil {
			for _, p := range properties {
				if key := obsidian.FindFrontmatterKey(fm, p); key != "" {
					presentProps = append(presentProps, p)
				}
			}
		}

		newContent, changed, err := obsidian.DeleteFrontmatterProperties(source.content, properties)
		if err != nil || !changed {
			return fileMutation{err: err}
		}

		if !dryRun {
			if err := publishFileMutation(ctx, vaultPaths, source.rel, source.abs, notePath, source.content, newContent); err != nil {
				return fileMutation{err: err}
			}
		}

		changes := make(map[string]int, len(presentProps))
		for _, p := range presentProps {
			changes[p] = 1
		}

		return fileMutation{
			notesTouched: true,
			changes:      changes,
			fileChanged:  source.rel.String(),
		}
	}
}

func processRenameProperties(vaultPaths paths.VaultPaths, from []string, to string, merge, dryRun bool) fileMutationProcessor {
	return func(ctx context.Context, notePath string) fileMutation {
		source, err := readPropertyMutationSource(ctx, vaultPaths, notePath)
		if err != nil {
			return fileMutation{err: err}
		}
		if source.readErr != nil {
			return fileMutation{err: fmt.Errorf("failed to read file %s: %w", notePath, source.readErr)}
		}

		fm, _ := markdownsyntax.ExtractFrontmatter(source.content)
		var presentSources []string
		destExists := false
		if fm != nil {
			destExists = obsidian.FindFrontmatterKey(fm, to) != ""
			for _, p := range from {
				if key := obsidian.FindFrontmatterKey(fm, p); key != "" {
					presentSources = append(presentSources, p)
				}
			}
		}

		newContent, changed, err := obsidian.RenameFrontmatterProperties(source.content, from, to, merge)
		if err != nil || !changed {
			return fileMutation{err: err}
		}

		if !dryRun {
			if err := publishFileMutation(ctx, vaultPaths, source.rel, source.abs, notePath, source.content, newContent); err != nil {
				return fileMutation{err: err}
			}
		}

		changes := make(map[string]int, len(from)+1)
		for _, p := range presentSources {
			changes[p] = 1
		}
		destChanged := !destExists || merge
		if destChanged {
			changes[to]++
		}

		return fileMutation{
			notesTouched: true,
			changes:      changes,
			fileChanged:  source.rel.String(),
		}
	}
}

// SetPropertyOnFilesWithWorkers sets a property on the provided files using workerCount workers.
func SetPropertyOnFilesWithWorkers(ctx context.Context, vault repoconfig.VaultManager, note obsidian.NoteReader, property string, value interface{}, files []string, overwrite, dryRun bool, workerCount int) (PropertyMutationSummary, error) {
	if len(files) == 0 {
		return PropertyMutationSummary{}, fmt.Errorf("no files specified")
	}

	vaultDef, err := resolveVaultDefinition(vault)
	if err != nil {
		return PropertyMutationSummary{}, err
	}

	release, err := acquireMutationLock(ctx, vaultDef.BasePath(), dryRun)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	defer release()

	vaultPaths, err := resolveVaultPaths(vaultDef)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	targetFiles, err := propertyMutationTargets(vaultPaths, vaultDef, note, files)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	if err := admitFileMutations(ctx, vaultPaths.Root(), targetFiles, processSetProperty(vaultPaths, property, value, overwrite, true), workerCount); err != nil {
		return PropertyMutationSummary{}, err
	}
	return runPropertyMutations(ctx, targetFiles, processSetProperty(vaultPaths, property, value, overwrite, dryRun), workerCount)
}

func DeletePropertiesWithWorkers(ctx context.Context, vault repoconfig.VaultManager, note obsidian.NoteReader, properties []string, files []string, dryRun bool, workerCount int) (PropertyMutationSummary, error) {
	if len(properties) == 0 {
		return PropertyMutationSummary{}, fmt.Errorf("no properties specified for deletion")
	}

	vaultDef, err := resolveVaultDefinition(vault)
	if err != nil {
		return PropertyMutationSummary{}, err
	}

	release, err := acquireMutationLock(ctx, vaultDef.BasePath(), dryRun)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	defer release()

	vaultPaths, err := resolveVaultPaths(vaultDef)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	targetFiles, err := propertyMutationTargets(vaultPaths, vaultDef, note, files)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	if err := admitFileMutations(ctx, vaultPaths.Root(), targetFiles, processDeleteProperties(vaultPaths, properties, true), workerCount); err != nil {
		return PropertyMutationSummary{}, err
	}
	return runPropertyMutations(ctx, targetFiles, processDeleteProperties(vaultPaths, properties, dryRun), workerCount)
}

func RenamePropertiesWithWorkers(ctx context.Context, vault repoconfig.VaultManager, note obsidian.NoteReader, from []string, to string, merge bool, files []string, dryRun bool, workerCount int) (PropertyMutationSummary, error) {
	if len(from) == 0 {
		return PropertyMutationSummary{}, fmt.Errorf("no source properties specified")
	}
	if to == "" {
		return PropertyMutationSummary{}, fmt.Errorf("destination property cannot be empty")
	}

	vaultDef, err := resolveVaultDefinition(vault)
	if err != nil {
		return PropertyMutationSummary{}, err
	}

	release, err := acquireMutationLock(ctx, vaultDef.BasePath(), dryRun)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	defer release()

	vaultPaths, err := resolveVaultPaths(vaultDef)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	targetFiles, err := propertyMutationTargets(vaultPaths, vaultDef, note, files)
	if err != nil {
		return PropertyMutationSummary{}, err
	}
	if err := admitFileMutations(ctx, vaultPaths.Root(), targetFiles, processRenameProperties(vaultPaths, from, to, merge, true), workerCount); err != nil {
		return PropertyMutationSummary{}, err
	}
	return runPropertyMutations(ctx, targetFiles, processRenameProperties(vaultPaths, from, to, merge, dryRun), workerCount)
}
