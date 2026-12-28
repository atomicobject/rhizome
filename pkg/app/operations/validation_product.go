package operations

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/shellquote"
	"os"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/validate"
)

type ValidationProductRequest struct {
	Selectors []string
	// Paths limits every check to issues about these notes, files or folders.
	Paths                                          []string
	Surface                                        validate.ExecutionSurface
	VaultName, ApplyCommand                        string
	MaxIssues                                      int
	SkipAnchors, SkipEmbeds, IncludeImages         bool
	ScopeNote, ScopeTarget, ScopeRef               string
	Repair, Apply, AllowHistorical, NonInteractive bool
	Confirm                                        func(string) (bool, error)
	// ApplySelection lists reviewed action IDs or stable issue keys; when
	// non-empty, apply runs exactly those actions (validate.ApplyOptions.ApplySelection).
	ApplySelection []string
}

// SplitValidationArgs reads "[selector] [path...]". The first argument is the
// selector when it names a suite or check; every other argument is a path, so
// "./tasks" reaches a folder that shares its name with a check.
func SplitValidationArgs(args []string) (selectors, scope []string) {
	if len(args) > 0 && validate.IsSelector(args[0]) {
		return args[:1], append([]string(nil), args[1:]...)
	}
	return nil, slices.Clone(args)
}

// ScopeInputs returns every path that limits the run, --scope-note included.
func (request ValidationProductRequest) ScopeInputs() []string {
	scope := slices.Clone(request.Paths)
	if request.ScopeNote != "" {
		scope = append(scope, request.ScopeNote)
	}
	return scope
}

// CheckScopeOption refuses a scope option that was given without a value. The
// run would otherwise cover, and repair, the whole vault.
func CheckScopeOption(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is empty, such as one from an unset variable; leave it out to cover the whole vault", name)
	}
	return nil
}

type ValidationProductRunner interface {
	Run(context.Context, ValidationProductRequest) (ValidationResult, error)
}

func RunValidationProduct(ctx context.Context, runner ValidationProductRunner, request ValidationProductRequest) (ValidationResult, error) {
	if runner == nil {
		return ValidationResult{}, fmt.Errorf("validation product runner is not configured")
	}
	return runner.Run(ctx, request)
}

// ResolveValidationApplySelection merges --action entries with the entries of
// a --from-plan file. Either one turns apply into an exact reviewed selection,
// so both require apply.
func ResolveValidationApplySelection(apply bool, actionIDs []string, planPath string) ([]string, error) {
	if len(actionIDs) == 0 && planPath == "" {
		return nil, nil
	}
	if !apply {
		return nil, fmt.Errorf("--action and --from-plan require --apply")
	}
	selection := append([]string(nil), actionIDs...)
	if planPath != "" {
		// The plan is a user file, so a relative path is relative to the
		// working directory, not the vault.
		cwd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("resolve --from-plan: %w", err)
		}
		data, err := os.ReadFile(paths.AbsFromInput(cwd, planPath).String())
		if err != nil {
			return nil, fmt.Errorf("read --from-plan: %w", err)
		}
		entries, err := ParseValidationApplySelection(data)
		if err != nil {
			return nil, fmt.Errorf("--from-plan %s: %w", planPath, err)
		}
		selection = append(selection, entries...)
	}
	return selection, nil
}

// ParseValidationApplySelection reads a reviewed selection file: either a JSON
// array of action IDs/issue keys, or plain text with one entry per line where
// blank lines and lines starting with # are ignored.
func ParseValidationApplySelection(data []byte) ([]string, error) {
	text := strings.TrimSpace(string(data))
	var entries []string
	if strings.HasPrefix(text, "[") {
		var raw []string
		if err := json.Unmarshal([]byte(text), &raw); err != nil {
			return nil, fmt.Errorf("parse selection JSON array: %w", err)
		}
		for _, entry := range raw {
			if entry = strings.TrimSpace(entry); entry != "" {
				entries = append(entries, entry)
			}
		}
	} else {
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				entries = append(entries, line)
			}
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("selection lists no action IDs or issue keys")
	}
	return entries, nil
}

func BuildValidationProductApplyCommand(request ValidationProductRequest) string {
	return buildValidationProductCommand(request, true)
}

func BuildValidationProductReplanCommand(request ValidationProductRequest) string {
	return buildValidationProductCommand(request, false)
}

func buildValidationProductCommand(request ValidationProductRequest, apply bool) string {
	parts := []string{"rzm"}
	if request.Surface == validate.SurfaceAgent {
		parts = append(parts, "agent")
	}
	parts = append(parts, "validate", "fix")
	if len(request.Selectors) == 1 && strings.TrimSpace(request.Selectors[0]) != "" {
		parts = append(parts, shellquote.Quote(request.Selectors[0]))
	}
	for i, path := range request.Paths {
		// A folder named like a check would otherwise be read back as the check.
		if i == 0 && len(request.Selectors) == 0 && validate.IsSelector(path) {
			path = "./" + path
		}
		parts = append(parts, validate.QuoteScopePath(path))
	}
	if apply {
		parts = append(parts, "--apply")
	}
	appendValue := func(flag, value string) {
		if strings.TrimSpace(value) != "" {
			parts = append(parts, flag, shellquote.Quote(value))
		}
	}
	appendValue("--vault", request.VaultName)
	if request.SkipAnchors {
		parts = append(parts, "--skip-anchors")
	}
	if request.SkipEmbeds {
		parts = append(parts, "--skip-embeds")
	}
	if request.IncludeImages {
		parts = append(parts, "--include-images")
	}
	appendValue("--scope-note", request.ScopeNote)
	appendValue("--scope-target", request.ScopeTarget)
	appendValue("--scope-ref", request.ScopeRef)
	if request.AllowHistorical {
		parts = append(parts, "--allow-historical")
	}
	return strings.Join(parts, " ")
}
