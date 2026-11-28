package antigravity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
)

var versionPattern = regexp.MustCompile(`\b(\d+)\.(\d+)\.(\d+)\b`)

// effortOrder is agy's thinking levels, lowest first.
var effortOrder = []string{"low", "medium", "high", "xhigh", "max"}

func (d *Driver) Status(ctx context.Context) (harness.Status, error) {
	status := harness.Status{Kind: harness.KindAntigravity, LoginHint: "agy", Capabilities: harness.Capabilities{
		SupportsAllowForSession: true,
		PermissionModes:         []harness.PermissionMode{harness.PermissionAuto, harness.PermissionApprovalRequired, harness.PermissionAutoAcceptEdits, harness.PermissionFullAccess},
	}}
	path, err := d.runner.LookPath(d.binary)
	if err != nil {
		status.LastError = harness.Phase(harness.ErrNotInstalled, err).Error()
		return status, nil
	}
	status.Installed = true
	version, err := d.run(ctx, path, "--version")
	if err != nil {
		status.LastError = err.Error()
		return status, nil
	}
	if match := versionPattern.FindString(version); match != "" {
		status.Version = match
	}
	// Listing models needs a signed-in account, so it doubles as the login check.
	listing, err := d.run(ctx, path, "models")
	if err != nil {
		status.LastError = err.Error()
		return status, nil
	}
	status.Models = parseModels(listing)
	status.LoggedIn = len(status.Models) > 0
	return status, nil
}

func (d *Driver) run(ctx context.Context, path string, args ...string) (string, error) {
	result, err := d.runner.Run(ctx, command.Spec{Path: path, Args: args})
	if err != nil {
		if ctx.Err() != nil {
			return "", harness.Phase(harness.ErrTimeout, ctx.Err())
		}
		return "", harness.Phase(harness.ErrCommandFailed, err)
	}
	if result.ExitCode != 0 {
		return "", harness.Phase(harness.ErrCommandFailed, fmt.Errorf("agy %s: exit %d: %s", strings.Join(args, " "), result.ExitCode, lastLine(result.Stderr)))
	}
	return result.Stdout, nil
}

// lastLine drops the spinner frames agy writes to stderr before a message.
func lastLine(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.LastIndexAny(text, "\r\n"); i >= 0 {
		text = text[i+1:]
	}
	return text
}

// parseModels groups `agy models` lines ("gemini-4-neon-high\tGemini 4 Neon
// (High)") by family. A family listed at two or more thinking levels becomes
// one model with those efforts, which is how the ACP model option names it; a
// model listed once keeps its full ID.
func parseModels(listing string) []harness.ModelOption {
	type entry struct{ id, name, family, familyName, effort string }
	var entries []entry
	counts := make(map[string]int)
	for line := range strings.SplitSeq(listing, "\n") {
		id, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || id == "" {
			continue
		}
		e := entry{id: id, name: strings.TrimSpace(name)}
		for _, effort := range effortOrder {
			if family, found := strings.CutSuffix(id, "-"+effort); found {
				if familyName, named := strings.CutSuffix(e.name, " ("+effortLabel(effort)+")"); named {
					e.family, e.familyName, e.effort = family, familyName, effort
					counts[family]++
				}
				break
			}
		}
		entries = append(entries, e)
	}
	var models []harness.ModelOption
	index := make(map[string]int)
	for _, e := range entries {
		if e.family == "" || counts[e.family] < 2 {
			models = append(models, harness.ModelOption{ID: e.id, DisplayName: e.name})
			continue
		}
		i, ok := index[e.family]
		if !ok {
			i = len(models)
			index[e.family] = i
			models = append(models, harness.ModelOption{ID: e.family, DisplayName: e.familyName})
		}
		models[i].Efforts = append(models[i].Efforts, e.effort)
	}
	for i := range models {
		slices.SortFunc(models[i].Efforts, func(a, b string) int {
			return slices.Index(effortOrder, a) - slices.Index(effortOrder, b)
		})
		// A new agy session thinks at high, and the level carries across
		// model changes, so chat always sends a concrete level.
		if slices.Contains(models[i].Efforts, "high") {
			models[i].DefaultEffort = "high"
		}
	}
	if len(models) > 0 {
		models[0].Default = true
	}
	return models
}

func effortLabel(effort string) string {
	if effort == "xhigh" {
		return "XHigh"
	}
	return strings.ToUpper(effort[:1]) + effort[1:]
}

// Generate is unsupported: agy offers no tool-free, sessionless mode.
func (d *Driver) Generate(context.Context, harness.GenerateRequest) (harness.GenerateResult, error) {
	return harness.GenerateResult{}, harness.Phase(harness.ErrUnsupported, errors.New("Antigravity has no tool-free generation mode"))
}
