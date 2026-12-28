package init

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/fileio"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"gopkg.in/yaml.v3"
)

func writeConfigNew(root string, cfg repoconfig.LocalConfig) error {
	rhizomeDir := filepath.Join(root, ".rhizome")
	if err := ensureDirExists(rhizomeDir); err != nil {
		return err
	}
	pruneConfigForWrite(&cfg)
	workflow := workflowStateFromConfig(cfg)
	// The in-memory config accepts legacy workflow keys solely so init can
	// migrate them. Canonical writes always keep workflow state in its own file.
	cfg.WorkflowTemplates = nil
	cfg.WorkflowTemplateAddons = repoconfig.WorkflowTemplateAddons{}
	cfg.WorkflowTemplateManagement = repoconfig.WorkflowTemplateManagement{}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(repoconfig.LocalConfigYAMLIndent)
	if err := enc.Encode(&cfg); err != nil {
		_ = enc.Close()
		return err
	}
	_ = enc.Close()
	if err := repoconfig.SaveLocalWorkflowConfig(root, workflow); err != nil {
		return err
	}
	if err := fileio.WriteFileAtomicPreservingMode(filepath.Join(rhizomeDir, "config.yml"), buf.Bytes(), 0o644); err != nil {
		return err
	}
	return nil
}

func writeConfigPatched(root string, cfg repoconfig.LocalConfig, changes changeSet) error {
	rhizomeDir := filepath.Join(root, ".rhizome")
	if err := ensureDirExists(rhizomeDir); err != nil {
		return err
	}
	path := filepath.Join(rhizomeDir, "config.yml")

	var doc *yaml.Node
	if node, err := loadConfigNode(path); err == nil {
		doc = node
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else {
		doc = ensureConfigNode()
	}

	rootNode := rootMapping(doc)
	legacyWorkflowKeysPresent := getMappingValue(rootNode, sectionWorkflowTmpls) != nil ||
		getMappingValue(rootNode, sectionWorkflowAddons) != nil ||
		getMappingValue(rootNode, sectionWorkflowMgmt) != nil

	deleteMappingKey(rootNode, sectionWorkflowTmpls)
	deleteMappingKey(rootNode, sectionWorkflowAddons)
	deleteMappingKey(rootNode, sectionWorkflowMgmt)

	emptyRhizome := strings.TrimSpace(cfg.Rhizome.BinaryManager) == "" &&
		strings.TrimSpace(cfg.Rhizome.Version) == "" &&
		strings.TrimSpace(cfg.Rhizome.DevBinaryDir) == "" &&
		strings.TrimSpace(cfg.Rhizome.BinaryDir) == "" &&
		strings.TrimSpace(cfg.Rhizome.BinaryPath) == ""
	for _, section := range []struct {
		key        string
		typedValue any
		empty      bool
	}{
		{sectionRhizome, cfg.Rhizome, emptyRhizome},
		{sectionNotes, cfg.Notes, isEmptyLocalNotesConfig(cfg.Notes)},
		{sectionCode, cfg.Code, false},
		{sectionNoteEmbeddings, cfg.NoteEmbeddings, cfg.NoteEmbeddings == nil},
		{sectionCodeEmbeddings, cfg.CodeEmbeddings, cfg.CodeEmbeddings == nil},
		{sectionAgents, cfg.Agents, cfg.Agents == nil || cfg.Agents.Empty()},
	} {
		if !changes[section.key] {
			continue
		}
		if section.empty {
			deleteKnownMappingKey(rootNode, section.key, section.typedValue)
			continue
		}
		node, err := encodeSectionNode(section.typedValue)
		if err != nil {
			return err
		}
		setKnownMappingKey(rootNode, section.key, node, section.typedValue)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(repoconfig.LocalConfigYAMLIndent)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return err
	}
	_ = enc.Close()
	workflowChanged := changes[sectionWorkflowTmpls] || changes[sectionWorkflowAddons] || changes[sectionWorkflowMgmt]
	if legacyWorkflowKeysPresent || workflowChanged {
		// Workflow state must be durable before legacy keys disappear from
		// config.yml. Unrelated config patches leave workflows.yml untouched.
		if err := repoconfig.SaveLocalWorkflowConfig(root, workflowStateFromConfig(cfg)); err != nil {
			return err
		}
	}
	if err := fileio.WriteFileAtomicPreservingMode(path, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return nil
}

func workflowStateFromConfig(cfg repoconfig.LocalConfig) repoconfig.LocalWorkflowConfig {
	return repoconfig.LocalWorkflowConfig{
		Templates:  cfg.WorkflowTemplates,
		Addons:     cfg.WorkflowTemplateAddons,
		Management: cfg.WorkflowTemplateManagement,
	}
}

func migrateLegacyWorkflowConfig(startDir string) (string, bool, error) {
	return migrateLegacyWorkflowConfigWithSave(startDir, repoconfig.SaveLocalWorkflowConfig)
}

func migrateLegacyWorkflowConfigWithSave(startDir string, saveWorkflow func(string, repoconfig.LocalWorkflowConfig) error) (string, bool, error) {
	root, _, err := repoconfig.FindLocalConfigForDelegation(startDir)
	if err != nil {
		if errors.Is(err, repoconfig.ErrNoLocalConfig) {
			return "", false, nil
		}
		return "", false, err
	}
	release, err := repoconfig.LockLocalConfig(context.Background(), root)
	if err != nil {
		return root, false, err
	}
	defer release()
	cfg, legacyPresent, err := repoconfig.LoadLocalConfigForWorkflowMigration(root)
	if err != nil || !legacyPresent {
		return root, false, err
	}
	normalizeLegacyAgenticEngineeringState(cfg)

	// Write the new state first. If a later write fails, a retry can safely
	// recognize the identical state and finish removing the legacy keys.
	if err := saveWorkflow(root, workflowStateFromConfig(*cfg)); err != nil {
		return root, false, err
	}
	if err := ensureRhizomeGitIgnore(root); err != nil {
		return root, false, err
	}

	path := filepath.Join(root, repoconfig.RhizomeDirName, repoconfig.RhizomeConfigFilename)
	doc, err := loadConfigNode(path)
	if err != nil {
		return root, false, err
	}
	rootNode := rootMapping(doc)
	if rootNode == nil {
		return root, false, errors.New("repo-local config must contain a YAML mapping")
	}
	deleteMappingKey(rootNode, sectionWorkflowTmpls)
	deleteMappingKey(rootNode, sectionWorkflowAddons)
	deleteMappingKey(rootNode, sectionWorkflowMgmt)

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(repoconfig.LocalConfigYAMLIndent)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return root, false, err
	}
	_ = enc.Close()
	if err := fileio.WriteFileAtomicPreservingMode(path, buf.Bytes(), 0o644); err != nil {
		return root, false, err
	}
	return root, true, nil
}

func ensureRhizomeGitIgnore(root string) error {
	rhizomeDir := filepath.Join(root, repoconfig.RhizomeDirName)
	if err := ensureDirExists(rhizomeDir); err != nil {
		return err
	}

	path := filepath.Join(rhizomeDir, ".gitignore")
	body := rhizomeGitIgnoreBody()

	data, err := os.ReadFile(path)
	if err == nil && string(data) == body {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return os.WriteFile(path, []byte(body), 0o644)
}

func rhizomeGitIgnoreBody() string {
	lines := []string{
		"# Generated by rzm init. Re-run init to refresh.",
		"*",
		"!.gitignore",
		"!" + repoconfig.RhizomeConfigFilename,
		"!workflows.yml",
		"!source-ownership.yml",
		"!" + repoconfig.RhizomeIgnoreFilename,
		"!" + generatedFilesName,
		"!migrations/",
		"!migrations/**",
		"!modules/",
		"!modules/**",
		// A module's binding compiler keeps its selection, manifest, and
		// generated schema in Git; its lock, scratch, and receipts are local.
		"modules/*/bindings/refresh.lock",
		"modules/*/bindings/*.tmp",
		"modules/*/bindings/*.previous",
		"modules/*/bindings/index-receipt.json",
		"!ontology/",
		"!ontology/**",
		"!query-recipes/",
		"!query-recipes/**",
		"!tasks/",
		"!tasks/**",
		"!views/",
		"!views/**",
		"/agent/",
	}
	return strings.Join(lines, "\n") + "\n"
}
