package validate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// NUL-separated fields keep names that git would otherwise quote, and a file
// named like a header is still read as a path.
func TestParseLinkHistoryReadsFieldsByPosition(t *testing.T) {
	t.Parallel()
	out := "commit aaa\x00\nD\x00Notes/Say \"hi\".md\x00D\x00commit b.md\x00R090\x00Old\tName.md\x00New Name.md\x00" +
		"commit bbb\x00\nR100\x00Old\tName.md\x00Older.md\x00"

	require.Equal(t, []renameEvent{
		{from: `Notes/Say "hi".md`, commit: "aaa"},
		{from: "commit b.md", commit: "aaa"},
		{from: "Old\tName.md", to: "New Name.md", commit: "aaa"},
		{from: "Old\tName.md", to: "Older.md", commit: "bbb"},
	}, parseLinkHistory([]byte(out)))
}

// Rename evidence is read only for the names asked about, and still follows a
// name through later renames. The first rename commit also moves another file
// named B, which must not stand in for the newer rename of B.md.
func TestLoadRenamesFollowsOnlyRequestedNames(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "-q", root).Run())
	body := func(topic string) string {
		return "# " + topic + "\n\n" + strings.Repeat(topic+" is long enough to be detected as a rename.\n", 4)
	}
	require.NoError(t, writeFixtureFiles(root, map[string]string{
		"A.md": body("alpha"), "other/B.md": body("bravo"), "Unasked.md": body("charlie"), "Gone.md": body("delta"),
	}))
	gitCommitAll(t, root, "initial")
	move := func(message string, pairs ...string) {
		t.Helper()
		for i := 0; i < len(pairs); i += 2 {
			require.NoError(t, exec.Command("git", "-C", root, "mv", pairs[i], pairs[i+1]).Run())
		}
		gitCommitAll(t, root, message)
	}
	move("first", "A.md", "B.md", "other/B.md", "other/Z.md")
	move("second", "B.md", "C.md")
	move("third", "Unasked.md", "Elsewhere.md")
	require.NoError(t, os.Remove(filepath.Join(root, "Gone.md")))
	gitCommitAll(t, root, "delete")

	history := loadLinkHistory(context.Background(), root)
	history.loadRenames(context.Background(), []string{"a", "Gone", "Never Existed"})

	for _, target := range []string{"A", "B", "Unasked", "Gone", "C"} {
		require.True(t, history.broke(target), target)
	}
	require.False(t, history.broke("Never Existed"))
	destination, _, ok := history.renameDestination("A", func(p string) bool { return p == "C.md" })
	require.True(t, ok)
	require.Equal(t, "C.md", destination)
	require.Len(t, history.renamedTo, 2, "only A and the name it was renamed to are read")

	history = loadLinkHistory(context.Background(), root)
	require.NoError(t, os.Rename(filepath.Join(root, ".git"), filepath.Join(root, "moved")))
	history.loadRenames(context.Background(), []string{"A"})
	require.False(t, history.available, "unread rename evidence must not pass as no renames")
	require.NotEmpty(t, history.unavailable)
}

func TestLoadLinkHistoryExplainsUnavailableHistory(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	plain := t.TempDir()
	require.Equal(t, "the vault is not a git repository", loadLinkHistory(context.Background(), plain).unavailable)

	empty := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "-q", empty).Run())
	require.Equal(t, "the git repository has no commits", loadLinkHistory(context.Background(), empty).unavailable)

	partial := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "-q", partial).Run())
	require.NoError(t, writeFixtureFiles(partial, map[string]string{"a.md": "# A\n"}))
	gitCommitAll(t, partial, "initial")
	require.NoError(t, exec.Command("git", "-C", partial, "config", "extensions.partialClone", "origin").Run())
	history := loadLinkHistory(context.Background(), partial)
	require.False(t, history.available)
	require.Contains(t, history.unavailable, "partial")
}

// One suite run selecting both link checks splits unresolved links by git
// history: the deleted note broke, the never-created one is a placeholder.
func TestRunSuiteOnceSplitsBrokenAndPlaceholderLinks(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "-q", root).Run())
	require.NoError(t, writeFixtureFiles(root, map[string]string{"Doomed.md": "# Doomed\n", "Source.md": "[[Doomed]] [[Never Existed]]\n"}))
	gitCommitAll(t, root, "initial")
	require.NoError(t, os.Remove(filepath.Join(root, "Doomed.md")))
	gitCommitAll(t, root, "delete")
	runCtx := brokenLinkRunContext(t, root)
	runCtx.NoteMetadata = testNoteMetadata(t)

	result, _, err := preparedSuite(t, context.Background(), ScanOptions{
		Checks: []string{CheckBrokenLinks, CheckPlaceholderLinks}, RunContext: &runCtx,
	})
	require.NoError(t, err)

	byName := map[string]CheckResult{}
	for _, check := range result.Checks {
		byName[check.Name] = check
	}
	require.Empty(t, byName[CheckBrokenLinks].Error)
	require.Empty(t, byName[CheckPlaceholderLinks].Error)
	require.Equal(t, []string{"Doomed"}, sortedIssueTargets(byName[CheckBrokenLinks].Issues))
	require.Equal(t, []string{"Never Existed"}, sortedIssueTargets(byName[CheckPlaceholderLinks].Issues))
}

// Scoring placeholders against every note is the audit check's cost: the
// default gate's scan leaves them ungrouped, and the audit still finds matches.
func TestPlaceholderCandidatesAreScoredByThePlaceholderCheck(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "-q", root).Run())
	require.NoError(t, writeFixtureFiles(root, map[string]string{"Hiring Plan.md": "# Plan\n", "Source.md": "[[Hiring Plan Version]]\n"}))
	gitCommitAll(t, root, "initial")
	runCtx := brokenLinkRunContext(t, root)

	scan, err := scanUnresolvedLinks(context.Background(), runCtx, ScanOptions{})
	require.NoError(t, err)
	require.Len(t, scan.placeholders, 1)
	require.Empty(t, scan.brokeGroups)

	issues := RunPlaceholderLinks(context.Background(), runCtx, ScanOptions{}).Issues
	require.Len(t, issues, 1)
	require.Contains(t, string(issues[0].Data), "Hiring Plan.md")
}

// The shared scan memoizes its first result: a link added after it is not
// seen by a later check in the same run, while a fresh run rescans.
func TestSharedUnresolvedLinkScanMemoizesFirstScan(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, writeFixtureFiles(root, map[string]string{"Source.md": "[[First Missing]]\n"}))
	runCtx := brokenLinkRunContext(t, root)
	runCtx.unresolvedLinks = &sharedUnresolvedLinkScan{}

	first := RunBrokenLinksContext(context.Background(), runCtx, ScanOptions{})
	require.NoError(t, os.WriteFile(filepath.Join(root, "Later.md"), []byte("[[Second Missing]]\n"), 0o644))
	second := RunBrokenLinksContext(context.Background(), runCtx, ScanOptions{})

	require.Equal(t, 1, first.IssueCount)
	require.Equal(t, first.IssueCount, second.IssueCount)
	require.False(t, strings.Contains(second.Issues[0].Target, "Second"))
	require.Equal(t, 2, RunBrokenLinksContext(context.Background(), brokenLinkRunContext(t, root), ScanOptions{}).IssueCount, "a fresh run rescans")
}

// A note deleted from the working tree but not yet committed still broke the
// links to it, so a pre-commit validation run must report them.
func TestBrokenLinksCountUncommittedDeletions(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "-q", root).Run())
	require.NoError(t, writeFixtureFiles(root, map[string]string{"Doomed.md": "# Doomed\n", "Source.md": "[[Doomed]] [[Never Existed]]\n"}))
	gitCommitAll(t, root, "initial")
	require.NoError(t, os.Remove(filepath.Join(root, "Doomed.md")))

	result := RunBrokenLinksContext(context.Background(), brokenLinkRunContext(t, root), ScanOptions{})

	require.Equal(t, []string{"Doomed"}, sortedIssueTargets(result.Issues))
}

func TestLinkPredatesRenameRequiresAnActualMatchingLink(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "-q", root).Run())
	cases := []struct {
		name, content string
		want          bool
	}{
		{"exact", "[[Old]]", true},
		{"alias", "[[old|Label]]", true},
		{"embed", "![[Old]]", true},
		{"heading", "[[Old#Heading]]", true},
		{"block", "[[Old#^block-id]]", true},
		{"prefix", "[[Older]]", false},
		{"inline", "`[[Old]]`", false},
		{"fenced", "```md\n[[Old]]\n```", false},
	}
	files := map[string]string{"Old.md": "# Original\n"}
	for _, tc := range cases {
		files[tc.name+".md"] = tc.content
	}
	require.NoError(t, writeFixtureFiles(root, files))
	gitCommitAll(t, root, "initial")
	require.NoError(t, exec.Command("git", "-C", root, "mv", "Old.md", "New.md").Run())
	gitCommitAll(t, root, "rename")
	history := loadLinkHistory(context.Background(), root)
	history.loadRenames(context.Background(), []string{"Old"})
	_, commit, ok := history.renameDestination("Old", func(p string) bool { return p == "New.md" })
	require.True(t, ok)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			linkedBefore, err := history.linkPredatesRename(context.Background(), testNoteMetadata(t), commit, tc.name+".md", "Old")
			require.NoError(t, err)
			require.Equal(t, tc.want, linkedBefore)
		})
	}
}
