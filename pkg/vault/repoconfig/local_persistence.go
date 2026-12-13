package repoconfig

import (
	"context"
	"errors"
	"fmt"

	"os"
	"path/filepath"
	"reflect"

	"strings"

	"github.com/atomicobject/rhizome/pkg/fileio"

	"github.com/atomicobject/rhizome/pkg/paths"
	"gopkg.in/yaml.v3"
)

// LoadLocalConfig loads a .rhizome/config.yml file from the given directory.
// Returns ErrNoLocalConfig if no config file exists.
func LoadLocalConfig(dir string) (*LocalConfig, error) {
	dir = paths.ResolveSymlinks(dir).String()
	configPath := rhizomeConfigPath(dir)
	data, err := fileio.ReadFile(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoLocalConfig
		}
		return nil, err
	}

	cfg, err := decodeLocalConfig(configPath, data)
	if err != nil {
		return nil, err
	}
	workflow, hasWorkflowFile, err := LoadLocalWorkflowConfig(dir)
	if err != nil {
		return nil, err
	}
	if hasWorkflowFile {
		applyWorkflowConfig(cfg, workflow)
		cfg.Warnings = append(cfg.Warnings, workflow.Warnings...)
	}
	return cfg, nil
}

// SaveLocalTasksDefaultLand edits only the default, retaining explicit false
// values and comments on other settings, including allowPush.
func SaveLocalTasksDefaultLand(ctx context.Context, dir, land string) error {
	if land != "" && land != "pr" && land != "in-place" {
		return fmt.Errorf("invalid default landing %q", land)
	}
	if dir == "" {
		return errors.New("missing main checkout")
	}
	release, err := LockLocalConfig(ctx, dir)
	if err != nil {
		return err
	}
	defer release()
	path := rhizomeConfigPath(dir)
	data, err := fileio.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cfg, err := decodeLocalConfig(path, data)
	if err != nil {
		return err
	}
	root := yamlDocumentRoot(cfg.sourceYAML)
	tasks := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if i := yamlMappingKeyIndex(root, "tasks"); i >= 0 {
		existing := root.Content[i+1]
		if existing.Kind == yaml.MappingNode {
			tasks = existing
		} else if existing.Tag != "!!null" {
			return errors.New("tasks must be a mapping")
		}
	}
	if land == "" {
		if yamlMappingKeyIndex(tasks, "defaultLand") < 0 {
			return nil
		}
		yamlDeleteMappingKey(tasks, "defaultLand")
	} else if i := yamlMappingKeyIndex(tasks, "defaultLand"); i >= 0 {
		value := tasks.Content[i+1]
		if value.Kind != yaml.ScalarNode {
			return errors.New("defaultLand must be a scalar")
		}
		value.Tag, value.Value = "!!str", land
	} else {
		yamlSetMappingValue(tasks, "defaultLand", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: land})
		yamlSetMappingValue(root, "tasks", tasks)
	}
	return writeYAMLDocument(path, cfg.sourceYAML, reflect.TypeOf(LocalConfig{}))
}

// SaveLocalConfig replaces modeled values in .rhizome/config.yml under dir.
// Use UpdateLocalConfig for read-modify-write changes to existing settings.
func SaveLocalConfig(dir string, cfg LocalConfig) error {
	if _, err := cfg.Rhizome.UsesExternalBinaryManager(); err != nil {
		return err
	}
	release, err := LockLocalConfig(context.Background(), dir)
	if err != nil {
		return err
	}
	defer release()
	return saveLocalConfig(dir, cfg)
}

func saveLocalConfig(dir string, cfg LocalConfig) error {
	cfg.Rhizome.BinaryManager = strings.TrimSpace(cfg.Rhizome.BinaryManager)
	if _, err := cfg.Rhizome.UsesExternalBinaryManager(); err != nil {
		return err
	}
	if err := os.MkdirAll(rhizomeDir(dir), 0o755); err != nil {
		return err
	}
	// Merge into the file as it is now, not as it was at load, so fields
	// authored after load survive the save.
	cfg.sourceYAML = nil
	if data, err := fileio.ReadFile(rhizomeConfigPath(dir)); err == nil {
		cfg.sourceYAML, err = parseYAMLDocument(data)
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	workflow := workflowConfigFromLocalConfig(cfg)
	cfg.WorkflowTemplates = nil
	cfg.WorkflowTemplateAddons = WorkflowTemplateAddons{}
	cfg.WorkflowTemplateManagement = WorkflowTemplateManagement{}
	if err := saveYAMLDocumentPreservingUnknown(rhizomeConfigPath(dir), cfg, cfg.sourceYAML, reflect.TypeOf(LocalConfig{})); err != nil {
		return err
	}
	if cfg.workflowSourceYAML != nil {
		var original LocalWorkflowConfig
		if err := cfg.workflowSourceYAML.Decode(&original); err != nil {
			return err
		}
		candidate := workflow
		candidate.sourceYAML = nil
		if reflect.DeepEqual(original, candidate) {
			return nil
		}
	}
	return SaveLocalWorkflowConfig(dir, workflow)
}

// LoadLocalWorkflowConfig loads .rhizome/workflows.yml. The boolean reports
// whether the file exists.
func LoadLocalWorkflowConfig(dir string) (LocalWorkflowConfig, bool, error) {
	workflowPath := localWorkflowPath(dir)
	data, err := fileio.ReadFile(workflowPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LocalWorkflowConfig{}, false, nil
		}
		return LocalWorkflowConfig{}, false, err
	}
	cfg, warnings, err := decodeCanonicalYAML[LocalWorkflowConfig](workflowPath, data)
	if err != nil {
		return LocalWorkflowConfig{}, true, err
	}
	cfg.Warnings = warnings
	cfg.sourceYAML, err = parseYAMLDocument(data)
	if err != nil {
		return LocalWorkflowConfig{}, true, err
	}
	return cfg, true, nil
}

// LoadLocalConfigForWorkflowMigration accepts the three workflow fields that
// v0.49 stored in config.yml. All other unknown keys remain warnings, matching
// ordinary config loading. The boolean reports whether a legacy key is present.
func LoadLocalConfigForWorkflowMigration(dir string) (*LocalConfig, bool, error) {
	dir = paths.ResolveSymlinks(dir).String()
	configPath := rhizomeConfigPath(dir)
	data, err := fileio.ReadFile(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, ErrNoLocalConfig
		}
		return nil, false, err
	}

	legacy, warnings, err := decodeCanonicalYAML[legacyWorkflowLocalConfig](configPath, data)
	if err != nil {
		return nil, false, err
	}
	legacy.Rhizome.BinaryManager = strings.TrimSpace(legacy.Rhizome.BinaryManager)
	if _, err := legacy.Rhizome.UsesExternalBinaryManager(); err != nil {
		return nil, false, fmt.Errorf("%s: %w", configPath, err)
	}
	hasTemplates := hasAnyTopLevelYAMLKey(data, "workflowTemplates")
	hasAddons := hasAnyTopLevelYAMLKey(data, "workflowTemplateAddons")
	hasManagement := hasAnyTopLevelYAMLKey(data, "workflowTemplateManagement")
	present := hasTemplates || hasAddons || hasManagement
	cfg := legacy.LocalConfig
	cfg.Warnings = warnings

	workflow, hasWorkflowFile, err := LoadLocalWorkflowConfig(dir)
	if err != nil {
		return nil, false, err
	}
	if !present {
		if hasWorkflowFile {
			applyWorkflowConfig(&cfg, workflow)
			cfg.Warnings = append(cfg.Warnings, workflow.Warnings...)
		}
		return &cfg, false, nil
	}

	legacyWorkflow := workflow
	if hasTemplates {
		legacyWorkflow.Templates = legacy.WorkflowTemplates
	}
	if hasAddons {
		legacyWorkflow.Addons = legacy.WorkflowTemplateAddons
	}
	if hasManagement {
		legacyWorkflow.Management = legacy.WorkflowTemplateManagement
	}
	// The legacy fields are the migration source of truth. An existing
	// workflows.yml may have been produced by an earlier v0.50 init attempt;
	// the init writer patches these three known sections while preserving any
	// unrelated future fields in that file.
	applyWorkflowConfig(&cfg, legacyWorkflow)
	cfg.Warnings = append(cfg.Warnings, workflow.Warnings...)
	return &cfg, true, nil
}

// SaveLocalWorkflowConfig writes .rhizome/workflows.yml, or removes it when
// the workflow state is empty.
func SaveLocalWorkflowConfig(dir string, cfg LocalWorkflowConfig) error {
	path := localWorkflowPath(dir)
	// Merge into the current file, as SaveLocalConfig does.
	cfg.sourceYAML = nil
	if data, err := fileio.ReadFile(path); err == nil {
		cfg.sourceYAML, err = parseYAMLDocument(data)
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if isEmptyLocalWorkflowConfig(cfg) && cfg.sourceYAML == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(rhizomeDir(dir), 0o755); err != nil {
		return err
	}
	return saveYAMLDocumentPreservingUnknown(path, cfg, cfg.sourceYAML, reflect.TypeOf(LocalWorkflowConfig{}))
}

func localWorkflowPath(dir string) string {
	return filepath.Join(rhizomeDir(dir), localWorkflowStateFile)
}

func workflowConfigFromLocalConfig(cfg LocalConfig) LocalWorkflowConfig {
	return LocalWorkflowConfig{
		Templates:  cfg.WorkflowTemplates,
		Addons:     cfg.WorkflowTemplateAddons,
		Management: cfg.WorkflowTemplateManagement,
		sourceYAML: cfg.workflowSourceYAML,
	}
}

func applyWorkflowConfig(cfg *LocalConfig, workflow LocalWorkflowConfig) {
	if cfg == nil {
		return
	}
	cfg.WorkflowTemplates = workflow.Templates
	cfg.WorkflowTemplateAddons = workflow.Addons
	cfg.WorkflowTemplateManagement = workflow.Management
	cfg.workflowSourceYAML = workflow.sourceYAML
}

func isEmptyLocalWorkflowConfig(cfg LocalWorkflowConfig) bool {
	return len(cfg.Templates) == 0 &&
		len(cfg.Addons.Enabled) == 0 &&
		len(cfg.Addons.Disabled) == 0 &&
		len(cfg.Management.Ejected) == 0 &&
		len(cfg.Management.SourceFingerprints) == 0 &&
		strings.TrimSpace(cfg.Management.UpdatePolicy.Docs) == "" &&
		strings.TrimSpace(cfg.Management.UpdatePolicy.Skills) == "" &&
		strings.TrimSpace(cfg.Management.UpdatePolicy.ManagedDocs) == "" &&
		strings.TrimSpace(cfg.Management.UpdatePolicy.Ontology) == "" &&
		strings.TrimSpace(cfg.Management.UpdatePolicy.QueryRecipes) == "" &&
		strings.TrimSpace(cfg.Management.UpdatePolicy.Views) == ""
}
