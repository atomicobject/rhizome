package validate

import (
	"context"
	"errors"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/diag"
	"github.com/atomicobject/rhizome/pkg/shellquote"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	vaulthealth "github.com/atomicobject/rhizome/pkg/vault/health"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"gopkg.in/yaml.v3"

	// Broken-link issue codes are public validation contracts. Keep note,
	// heading, and block failures distinct so remediation never confuses an
	// existing note with a missing target.
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

const (
	IssueCodeBrokenNoteLink    = "broken_note_link"
	IssueCodeBrokenHeadingLink = "broken_heading_link"
	IssueCodeBrokenBlockLink   = "broken_block_link"
)

// IssueCodePlaceholderNoteLink marks an unresolved link whose target never
// existed: a deliberate Obsidian placeholder rather than a link that broke.
const IssueCodePlaceholderNoteLink = "placeholder_note_link"

// unresolvedLinkScan is one broken-link scan split by git evidence into links
// that broke (the default gate) and placeholders that never had a target.
type unresolvedLinkScan struct {
	broke        []vaulthealth.BrokenLink
	placeholders []vaulthealth.BrokenLink
	notes        []string
	allNotes     []string
	outsideScope int
	notesErr     error
	scanErr      error
	brokeGroups  []brokenLinkGroup
	matcher      brokenLinkMatcherIndex
	evidence     retargetEvidence
}

// sharedUnresolvedLinkScan runs the scan once per suite run. Checks in one run
// share the run's context, options, and immutable source view.
type sharedUnresolvedLinkScan struct {
	once sync.Once
	scan unresolvedLinkScan
	err  error
	// history is the git read the suite starts while it captures sources.
	history func() linkHistory
}

// startLinkHistory reads git in the background and returns a wait for it.
func startLinkHistory(ctx context.Context, root string) func() linkHistory {
	done := make(chan linkHistory, 1)
	go func() { done <- loadLinkHistory(ctx, root) }()
	return sync.OnceValue(func() linkHistory { return <-done })
}

func unresolvedLinksFor(ctx context.Context, runCtx RunContext, opts ScanOptions) (unresolvedLinkScan, error) {
	shared := runCtx.unresolvedLinks
	if shared == nil {
		return scanUnresolvedLinks(ctx, runCtx, opts)
	}
	shared.once.Do(func() {
		shared.scan, shared.err = scanUnresolvedLinks(ctx, runCtx, opts)
	})
	return shared.scan, shared.err
}

func isStarterDir(dir, name string) bool {
	content, err := os.ReadFile(filepath.Join(dir, "template.yaml"))
	if err != nil {
		return false
	}
	var meta struct {
		ID string `yaml:"id"`
	}
	return yaml.Unmarshal(content, &meta) == nil && strings.TrimSpace(meta.ID) == name
}

func scanUnresolvedLinks(ctx context.Context, runCtx RunContext, opts ScanOptions) (unresolvedLinkScan, error) {
	var scan unresolvedLinkScan
	broken, err := sourceBrokenLinks(ctx, runCtx, opts)

	scan.scanErr = err
	if ctxErr := ctx.Err(); ctxErr != nil {
		return scan, ctxErr
	}
	// A starter's agents/AGENTS.md block is authored relative to the
	// repository that will receive it, so its links cannot be resolved against
	// this vault. Like the init registry, recognize a starter by a
	// template.yaml whose id matches its directory name.
	starterBlocks := map[string]bool{}
	broken = slices.DeleteFunc(broken, func(link vaulthealth.BrokenLink) bool {
		source := path.Clean(filepath.ToSlash(link.Source))
		if path.Base(source) != "AGENTS.md" || path.Base(path.Dir(source)) != "agents" {
			return false
		}
		exempt, seen := starterBlocks[source]
		if !seen {
			starter := path.Dir(path.Dir(source))
			exempt = isStarterDir(filepath.Join(runCtx.VaultDef.BasePath(), filepath.FromSlash(starter)), path.Base(starter))
			starterBlocks[source] = exempt
		}
		return exempt
	})
	policy, err := placeholderPolicy(runCtx)
	if err != nil {
		return scan, err
	}
	var history linkHistory
	var missingNotes []string
	for _, link := range broken {
		if normalizeBrokenLinkReason(link.Reason) == vaulthealth.BrokenLinkReasonNoteMissing {
			missingNotes = append(missingNotes, link.Target)
		}
	}
	needsHistory := len(missingNotes) > 0
	if needsHistory {
		if shared := runCtx.unresolvedLinks; shared != nil && shared.history != nil {
			history = shared.history()
		} else {
			history = loadLinkHistory(ctx, runCtx.VaultDef.BasePath())
		}
		history.loadRenames(ctx, missingNotes)
	}
	for _, link := range broken {
		missingNote := normalizeBrokenLinkReason(link.Reason) == vaulthealth.BrokenLinkReasonNoteMissing
		if missingNote && policy != repoconfig.PlaceholderLinksStrict && history.available && !history.broke(link.Target) {
			scan.placeholders = append(scan.placeholders, link)
			continue
		}
		scan.broke = append(scan.broke, link)
	}
	switch {
	case !needsHistory || policy == repoconfig.PlaceholderLinksStrict:
	case !history.available:
		scan.notes = append(scan.notes, fmt.Sprintf("Git history is unavailable (%s), so every unresolved link counts as broken; placeholders cannot be told apart from links that broke.", history.unavailable))
	default:
		inScope := 0
		for _, link := range scan.placeholders {
			if runCtx.inScope(link.Source) {
				inScope++
			}
		}
		if inScope > 0 {
			command := "rzm validate placeholder-links"
			for _, scopePath := range runCtx.scopePaths {
				command += " " + shellquote.Quote(scopePath)
			}
			scan.notes = append(scan.notes, fmt.Sprintf("%d placeholder link(s) name notes that never existed in git history and are not counted; list them with `%s`.", inScope, command))
		}
	}

	scan.allNotes, scan.notesErr = obsidian.NotesListContext(ctx, runCtx.VaultDef, runCtx.NoteReader)
	matcher := newBrokenLinkMatcherIndex(scan.allNotes)
	if runCtx.brokenLinkCandidates != nil {
		matcher = *runCtx.brokenLinkCandidates
	}
	evidence := retargetEvidence{history: history, noteMetadata: runCtx.NoteMetadata, noteContent: func(notePath string) (string, error) {
		return runCtx.NoteReader.GetContents(runCtx.VaultDef, notePath)
	}}
	scan.matcher, scan.evidence = matcher, evidence
	scan.brokeGroups, err = groupBrokenLinks(ctx, scan.broke, scan.allNotes, matcher, evidence)
	scan.limitTo(runCtx)
	return scan, err
}

// limitTo drops broken links outside the run's paths after the whole vault has
// supplied the retarget evidence, so a repair edits only the selected notes.
func (scan *unresolvedLinkScan) limitTo(runCtx RunContext) {
	outside := func(link vaulthealth.BrokenLink) bool { return !runCtx.inScope(link.Source) }
	found := len(scan.broke)
	scan.broke = slices.DeleteFunc(scan.broke, outside)
	scan.outsideScope = found - len(scan.broke)
	if scan.outsideScope == 0 {
		return
	}
	groups := scan.brokeGroups[:0]
	for _, group := range scan.brokeGroups {
		group.links = slices.DeleteFunc(group.links, outside)
		group.sources = slices.DeleteFunc(group.sources, func(source string) bool { return !runCtx.inScope(source) })
		if len(group.links) > 0 {
			groups = append(groups, group)
		}
	}
	scan.brokeGroups = groups
}

func brokenLinkGroupsByKey(groups []brokenLinkGroup) map[brokenLinkGroupKey]brokenLinkGroup {
	byKey := make(map[brokenLinkGroupKey]brokenLinkGroup, len(groups))
	for _, group := range groups {
		byKey[group.key] = group
	}
	return byKey
}

func placeholderPolicy(runCtx RunContext) (string, error) {
	vaultPath := strings.TrimSpace(runCtx.VaultDef.BasePath())
	if vaultPath == "" {
		vaultPath = runCtx.VaultPath
	}
	local, err := repoconfig.LoadLocalConfig(vaultPath)
	if errors.Is(err, repoconfig.ErrNoLocalConfig) || vaultPath == "" {
		return repoconfig.PlaceholderLinksHistory, nil
	}
	if err != nil {
		return "", fmt.Errorf("load broken-links config: %w", err)
	}
	switch policy := strings.TrimSpace(local.Validation.BrokenLinks.Placeholders); policy {
	case "", repoconfig.PlaceholderLinksHistory:
		return repoconfig.PlaceholderLinksHistory, nil
	case repoconfig.PlaceholderLinksStrict:
		return policy, nil
	default:
		return "", fmt.Errorf("validation.brokenLinks.placeholders must be %q or %q, got %q", repoconfig.PlaceholderLinksHistory, repoconfig.PlaceholderLinksStrict, policy)
	}
}

func groupKeyFor(link vaulthealth.BrokenLink) brokenLinkGroupKey {
	return brokenLinkGroupKey{
		target: link.Target, reason: normalizeBrokenLinkReason(link.Reason),
		fragment: link.Fragment, markdown: link.Markdown,
	}
}

// RunBrokenLinksContext propagates cancellation through the health scan and
// retains partial broken-link findings when individual note reads fail. Only
// links that broke are issues; placeholders are counted in a note.
func RunBrokenLinksContext(ctx context.Context, runCtx RunContext, opts ScanOptions) CheckResult {
	result := CheckResult{Name: CheckBrokenLinks, OK: true}
	scan, err := unresolvedLinksFor(ctx, runCtx, opts)
	if err != nil {
		result.OK = false
		result.Error = err.Error()
		return result
	}
	if scan.scanErr != nil {
		result.OK = false
		result.Error = scan.scanErr.Error()
	}
	result.Notes = slices.Clone(scan.notes)
	result.IssuesOutsideScope = scan.outsideScope
	result.Fixes, err = buildBrokenLinkFixesFromGroups(ctx, scan.brokeGroups, scan.allNotes, scan.notesErr)
	if err != nil {
		result.OK = false
		fixError := fmt.Sprintf("identify broken-link issue: %v", err)
		if result.Error == "" {
			result.Error = fixError
		} else {
			result.Error += "; " + fixError
		}
		result.Fixes = nil
		return result
	}
	result.IssueCount = len(scan.broke)
	if len(scan.broke) == 0 {
		result.Summary = "no broken links"
		return result
	}
	if scan.notesErr != nil {
		result.OK = false
		if result.Error == "" {
			result.Error = scan.notesErr.Error()
		}
	}
	groups := brokenLinkGroupsByKey(scan.brokeGroups)
	result.Issues = make([]Issue, 0, len(scan.broke))
	for _, link := range scan.broke {
		result.Issues = append(result.Issues, brokenLinkValidationIssue(link, groups[groupKeyFor(link)]))
	}
	result.Summary = fmt.Sprintf("%d broken links", len(scan.broke))
	return result
}

// RunPlaceholderLinks lists unresolved links whose target never existed in
// git history: deliberate placeholders that the broken-links gate does not
// count. It is a maintenance pass in the audit suite.
func RunPlaceholderLinks(ctx context.Context, runCtx RunContext, opts ScanOptions) CheckResult {
	result := CheckResult{Name: CheckPlaceholderLinks, OK: true}
	scan, err := unresolvedLinksFor(ctx, runCtx, opts)
	if err != nil {
		result.OK = false
		result.Error = err.Error()
		return result
	}
	if scan.scanErr != nil {
		result.OK = false
		result.Error = scan.scanErr.Error()
	}
	for _, note := range scan.notes {
		if !strings.Contains(note, "placeholder-links") {
			result.Notes = append(result.Notes, note)
		}
	}
	result.IssueCount = len(scan.placeholders)
	if len(scan.placeholders) == 0 {
		result.Summary = "no placeholder links"
		return result
	}
	// Scoring every note against every placeholder is this check's own cost;
	// the broken-links gate shares the scan but never reads these groups.
	placeholderGroups, err := groupBrokenLinks(ctx, scan.placeholders, scan.allNotes, scan.matcher, scan.evidence)
	if err != nil {
		return CheckResult{Name: CheckPlaceholderLinks, Error: err.Error()}
	}
	groups := brokenLinkGroupsByKey(placeholderGroups)
	result.Issues = make([]Issue, 0, len(scan.placeholders))
	for _, link := range scan.placeholders {
		issue := brokenLinkValidationIssue(link, groups[groupKeyFor(link)])
		issue.Code = IssueCodePlaceholderNoteLink
		issue.Message = fmt.Sprintf("Placeholder link [[%s]]: no note by that name has ever existed; create the note, or leave the placeholder deliberately.", authoredBrokenLinkTarget(link.Target, link.Fragment))
		result.Issues = append(result.Issues, issue)
	}
	result.Summary = fmt.Sprintf("%d placeholder links", len(scan.placeholders))
	return result
}

func brokenLinkValidationIssue(link vaulthealth.BrokenLink, group brokenLinkGroup) Issue {
	var candidates []string
	var confidence string
	if normalizeBrokenLinkReason(link.Reason) == vaulthealth.BrokenLinkReasonNoteMissing {
		candidates, confidence = group.candidates()
	}
	linkType := string(link.LinkType)
	if link.Markdown {
		linkType = "mdlink"
	}
	// The variant is the missing target: the note for a missing note (any
	// fragment), the note and fragment for a missing heading or block.
	authoredTarget := authoredBrokenLinkTarget(link.Target, link.Fragment)
	missing := authoredTarget
	if normalizeBrokenLinkReason(link.Reason) == vaulthealth.BrokenLinkReasonNoteMissing {
		missing = link.Target
	}
	return Issue{
		Code:    brokenLinkIssueCode(link.Reason),
		Path:    link.Source,
		Source:  link.Source,
		Target:  authoredTarget,
		Message: brokenLinkIssueMessage(link),
		Line:    link.Line,
		Variant: diag.NewVariant(missing, missing),
		Data: mustMarshal(BrokenLinkData{
			Target: link.Target, LinkType: linkType, Alias: link.Alias,
			Fragment: link.Fragment, Reason: string(link.Reason), Candidates: candidates,
			CandidateConfidence: confidence,
		}),
	}
}

func brokenLinkIssueMessage(link vaulthealth.BrokenLink) string {
	authoredTarget := authoredBrokenLinkTarget(link.Target, link.Fragment)
	switch normalizeBrokenLinkReason(link.Reason) {
	case vaulthealth.BrokenLinkReasonHeadingMissing:
		return fmt.Sprintf("Missing heading fragment %q in [[%s]]; restore that heading or retarget the authored link.", link.Fragment, authoredTarget)
	case vaulthealth.BrokenLinkReasonBlockMissing:
		return fmt.Sprintf("Missing block fragment %q in [[%s]]; restore that block ID or retarget the authored link.", link.Fragment, authoredTarget)
	default:
		return fmt.Sprintf("Missing note target [[%s]]; create the note or retarget the authored link without dropping its fragment.", authoredTarget)
	}
}

func brokenLinkIssueCode(reason vaulthealth.BrokenLinkReason) string {
	switch normalizeBrokenLinkReason(reason) {
	case vaulthealth.BrokenLinkReasonHeadingMissing:
		return IssueCodeBrokenHeadingLink
	case vaulthealth.BrokenLinkReasonBlockMissing:
		return IssueCodeBrokenBlockLink
	default:
		return IssueCodeBrokenNoteLink
	}
}

func normalizeBrokenLinkReason(reason vaulthealth.BrokenLinkReason) vaulthealth.BrokenLinkReason {
	if reason == "" {
		return vaulthealth.BrokenLinkReasonNoteMissing
	}
	return reason
}
