// Package taskdef parses scheduled task files, `.rhizome/tasks/<id>.yml` and
// `.rhizome/modules/<module>/tasks/<name>.yml` ([[scheduled-tasks|SPEC-0127]],
// [[rhizome-modules|SPEC-0130]]). It has no I/O so the task runner and
// validation share one parser.
package taskdef

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
)

const (
	// TasksDir holds task files, relative to the repository root.
	TasksDir = ".rhizome/tasks"
	// TagKey starts the line that tags a task's commits.
	TagKey = "Rhizome-Task"

	ScopePerson = "person"
	ScopeTeam   = "team"

	defaultTimeout = time.Hour
)

// idPattern is a flat task's file name, or a module task's qualified
// `<module>/<file name>`.
var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}(/[a-z0-9][a-z0-9-]{0,62})?$`)

// datedName matches a branch date segment. A module task named like one
// would put its branches below a flat task's (`rzm/a/2026-11-01/...`).
var datedName = regexp.MustCompile(`/\d{4}-\d{2}-\d{2}(-\d+)?$`)

// ValidID reports whether id is a well-formed task id.
func ValidID(id string) bool { return idPattern.MatchString(id) && !datedName.MatchString(id) }

// PathKey turns a task id into one file-name segment. Ids never contain
// `_`, so a module task `a/b` (`a_b`) never shares a folder with a flat
// task `a-b`.
func PathKey(id string) string { return strings.ReplaceAll(id, "/", "_") }

// IsTaskFile reports whether a repository-relative path is a task file the
// runner reads: a `.yml` or `.yaml` file directly inside the flat tasks
// folder or a module's tasks folder.
func IsTaskFile(rel string) bool {
	_, kind, sub, ok := assetroots.Classify(rel)
	return ok && kind == assetroots.Tasks && !strings.Contains(sub, "/") &&
		(strings.HasSuffix(sub, ".yml") || strings.HasSuffix(sub, ".yaml"))
}

// idFromPath is the file name without its extension, qualified by the
// module when the file is in a module's tasks folder.
func idFromPath(filePath string) string {
	id := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(filePath), ".yml"), ".yaml")
	if root, kind, _, ok := assetroots.Classify(filePath); ok && kind == assetroots.Tasks {
		id = assetroots.Qualify(root.Module, id)
	}
	return id
}

// Check is a task's optional pre-flight check: an argument list, or a
// code-mode script run by `rzm agent code execute`.
type Check struct {
	Command []string `yaml:"command,omitempty"`
	Script  string   `yaml:"script,omitempty"`
}

// Requires names what a task needs before its check or prompt runs:
// commands on the login shell's PATH and MCP servers configured for the
// person's harness.
type Requires struct {
	Commands []string `yaml:"commands,omitempty"`
	MCP      []string `yaml:"mcp,omitempty"`
}

// Definition is one task file.
type Definition struct {
	ID          string `yaml:"-"`
	Path        string `yaml:"-"`
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
	// Every is a duration cadence; Schedule is wall-clock slots. A task has
	// exactly one (SPEC-0127 US9).
	Every    string   `yaml:"every,omitempty"`
	Schedule Schedule `yaml:"schedule,omitempty"`
	Scope    string   `yaml:"scope,omitempty"`
	Check    *Check   `yaml:"check,omitempty"`
	Prompt   string   `yaml:"prompt,omitempty"`
	Timeout  string   `yaml:"timeout,omitempty"`

	// What the task needs and the tools it must not use (SPEC-0127 US11).
	Requires Requires `yaml:"requires,omitempty"`
	Deny     []string `yaml:"deny,omitempty"`

	// Landing (SPEC-0127 US12, US13): where a background run's changes go.
	// ParseDefinition resolves Land's default.
	Land   string   `yaml:"land,omitempty"`
	Writes []string `yaml:"writes,omitempty"`
	// Memory keeps a short handoff note between runs (SPEC-0127 US14).
	Memory bool `yaml:"memory,omitempty"`

	Cadence time.Duration `yaml:"-"`
	Limit   time.Duration `yaml:"-"`
}

// CadenceText describes when the task runs: "every 1d" or its schedule.
func (d Definition) CadenceText() string {
	if len(d.Schedule) > 0 {
		return d.Schedule.String()
	}
	return "every " + d.Every
}

// Tag is the line that marks a commit as this task's work.
func (d Definition) Tag() string { return TagKey + ": " + d.ID }

// Problem is a task file that could not be used.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ParseDefinition parses and validates one task file. The id comes from the
// file name, qualified as `<module>/<file name>` when the repository-relative
// path is in a module's tasks folder. The path may be a Git tree path or an
// OS path (a draft run's on Windows); filepath.Base and assetroots.Classify
// accept either separator there.
func ParseDefinition(filePath string, data []byte) (Definition, error) {
	id := idFromPath(filePath)
	if !idPattern.MatchString(id) {
		return Definition{}, fmt.Errorf("task id %q must be lowercase letters, digits, and hyphens", id)
	}
	if datedName.MatchString(id) {
		return Definition{}, fmt.Errorf("task id %q must not be named like a date (YYYY-MM-DD), which its branches use", id)
	}
	var def Definition
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	// An empty file goes on to the checks below, which say what it lacks.
	if err := dec.Decode(&def); err != nil && !errors.Is(err, io.EOF) {
		if schedErr := (*ScheduleError)(nil); errors.As(err, &schedErr) {
			return Definition{}, schedErr
		}
		return Definition{}, fmt.Errorf("parse: %w", err)
	}
	def.ID, def.Path = id, filePath
	if strings.TrimSpace(def.Name) == "" {
		return Definition{}, errors.New("name is required")
	}
	switch {
	case def.Every != "" && len(def.Schedule) > 0:
		return Definition{}, errors.New("a task has every or schedule, not both")
	case len(def.Schedule) > 0:
	default:
		cadence, err := ParseDuration(def.Every)
		if err != nil {
			return Definition{}, fmt.Errorf("every: %w (or give a schedule)", err)
		}
		def.Cadence = cadence
	}
	switch def.Scope {
	case "":
		def.Scope = ScopePerson
	case ScopePerson, ScopeTeam:
	default:
		return Definition{}, fmt.Errorf("scope must be %q or %q", ScopePerson, ScopeTeam)
	}
	if def.Check != nil && (len(def.Check.Command) > 0) == (def.Check.Script != "") {
		return Definition{}, errors.New("check needs exactly one of command or script")
	}
	if def.Check == nil && strings.TrimSpace(def.Prompt) == "" {
		return Definition{}, errors.New("a task needs a check, a prompt, or both")
	}
	if err := validateRequires(def); err != nil {
		return Definition{}, err
	}
	if err := def.parseLanding(); err != nil {
		return Definition{}, err
	}
	def.Limit = defaultTimeout
	if def.Timeout != "" {
		var err error
		if def.Limit, err = ParseDuration(def.Timeout); err != nil {
			return Definition{}, fmt.Errorf("timeout: %w", err)
		}
	}
	return def, nil
}

func validateRequires(def Definition) error {
	for _, name := range def.Requires.Commands {
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, `/\`) {
			return fmt.Errorf("requires.commands entry %q must be a command name, not empty or a path", name)
		}
	}
	for _, list := range []struct {
		key   string
		names []string
	}{{"requires.mcp", def.Requires.MCP}, {"deny", def.Deny}} {
		for _, name := range list.names {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("%s entries must not be empty", list.key)
			}
			// Deny entries become command arguments, where a dash starts a flag.
			if strings.HasPrefix(strings.TrimSpace(name), "-") {
				return fmt.Errorf("%s entry %q must be a name, not a flag", list.key, name)
			}
		}
		if len(list.names) > 0 && strings.TrimSpace(def.Prompt) == "" {
			return fmt.Errorf("%s applies to the prompt run, and this task has no prompt", list.key)
		}
	}
	return nil
}

// ParseDuration accepts Go durations plus whole days (`7d`) and weeks (`2w`).
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("is required")
	}
	unit := map[byte]time.Duration{'d': 24 * time.Hour, 'w': 7 * 24 * time.Hour}[s[len(s)-1]]
	var d time.Duration
	if unit != 0 {
		n, err := strconv.Atoi(s[:len(s)-1])
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		d = time.Duration(n) * unit
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", s)
	}
	return d, nil
}

// Load parses task files in order. A file that cannot be read or parsed, or
// whose id an earlier file already declared, is reported as a problem and
// does not affect the others.
func Load(files []string, read func(file string) ([]byte, error)) ([]Definition, []Problem) {
	var defs []Definition
	var problems []Problem
	seen := map[string]string{}
	for _, file := range files {
		data, err := read(file)
		if err != nil {
			problems = append(problems, Problem{Path: file, Message: err.Error()})
			continue
		}
		def, err := ParseDefinition(file, data)
		if err != nil {
			problems = append(problems, Problem{Path: file, Message: err.Error()})
			continue
		}
		if other, dup := seen[def.ID]; dup {
			problems = append(problems, Problem{Path: file, Message: fmt.Sprintf("task id %q is also declared by %s", def.ID, other)})
			continue
		}
		seen[def.ID] = file
		defs = append(defs, def)
	}
	return defs, problems
}
