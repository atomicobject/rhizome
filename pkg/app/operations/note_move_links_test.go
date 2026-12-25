package operations_test

import (
	"fmt"
	"io/fs"
	"math/rand"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func moveInLinkVault(t *testing.T, files map[string]string, overwrite bool, moves ...actions.MoveRequest) (map[string]string, actions.MoveSummary, error) {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		seedMoveEndpoint(t, root, name, content)
	}
	summary, err := actions.MoveNotes(namespaceVault{path: root}, nil, actions.MoveParams{
		NoteMetadata: namespaceTestMetadata(t), PostApplyRefresher: namespaceTestRefresher(t, root), Moves: moves, Overwrite: overwrite, UpdateBacklinks: true,
	})
	after := make(map[string]string)
	require.NoError(t, fs.WalkDir(os.DirFS(root), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if _, seeded := files[name]; seeded || strings.HasSuffix(name, ".md") || slices.ContainsFunc(moves, func(m actions.MoveRequest) bool { return m.Target == name }) {
			after[name] = readMoveEndpoint(t, filepath.Join(root, name))
		}
		return nil
	}))
	return after, summary, err
}

func TestMoveNotesKeepsLinksOnTheirNotes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, target string
		files, want          map[string]string
		updates              int
	}{
		{"space in the new name", "Old.md", "New Name.md",
			map[string]string{"Old.md": "o", "B.md": `[x](Old.md) [y](Old.md#h "T") [z](<Old.md>)`},
			map[string]string{"B.md": `[x](New%20Name.md) [y](New%20Name.md#h "T") [z](<New Name.md>)`}, 3},
		{"path from another folder", "a/Old.md", "a/New.md",
			map[string]string{"a/Old.md": "o", "b/B.md": "[x](../a/Old.md#h) [y](<../a/Old.md>) [z](a/Old.md) [r](/a/Old.md) [e](../a/Old)"},
			map[string]string{"b/B.md": "[x](../a/New.md#h) [y](<../a/New.md>) [z](a/New.md) [r](/a/New.md) [e](../a/New)"}, 5},
		{"path from a deep folder", "Zed.md", "New.md",
			map[string]string{"Zed.md": "z", "a/deep/New.md": "n", "a/deep/B.md": "[x](<../../Zed.md>)"},
			map[string]string{"a/deep/B.md": "[x](<../../New.md>)"}, 1},
		{"the moved note's own links", "Old.md", "c/Old.md",
			map[string]string{"Old.md": "[x](B.md) [y](a/D.md) ![i](img/p%201.png) [d](img/) [[B]] [gone](Gone.md) [web](https://example.com/B.md) [s](Old.md)", "B.md": "b", "c/B.md": "cb", "a/D.md": "d", "d/D.md": "dd", "img/p 1.png": "p"},
			// [[B]] named two notes before the move, so it had no target to keep.
			map[string]string{"c/Old.md": "[x](../B.md) [y](../a/D.md) ![i](../img/p%201.png) [d](../img/) [[B]] [gone](Gone.md) [web](https://example.com/B.md) [s](Old.md)"}, 4},
		{"another note with the same file name", "Old.md", "New.md",
			map[string]string{"Old.md": "o", "a/Old.md": "ao", "a/B.md": "[x](Old.md) [y](../Old.md)"},
			map[string]string{"a/B.md": "[x](Old.md) [y](../New.md)"}, 1},
		{"new name already taken elsewhere", "a/Old.md", "a/New.md",
			map[string]string{"a/Old.md": "o", "b/New.md": "n", "B.md": "[[Old]] [[Old#h|label]]"},
			map[string]string{"B.md": "[[a/New]] [[a/New#h|label]]"}, 2},
		{"stale folder in a wikilink", "a/Old.md", "a/New.md",
			map[string]string{"a/Old.md": "o", "B.md": "[[gone/Old]]"},
			map[string]string{"B.md": "[[a/New]]"}, 1},
		{"folder with the note's name", "a/Old.md", "a/New.md",
			map[string]string{"a/Old.md": "o", "Old/keep.txt": "k", "x/Old/keep.txt": "k", "B.md": "[[Old]] [[x/Old]] [x](Old) [d](Old/)"},
			map[string]string{"B.md": "[[New]] [[a/New]] [x](New) [d](Old/)"}, 3},
		{"root note among others with its name", "Old.md", "New.md",
			// The graph calls [[Old]] ambiguous; Obsidian opens the root note.
			map[string]string{"Old.md": "o", "a/Old.md": "ao", "B.md": "[[Old]] [[a/Old]]"},
			map[string]string{"B.md": "[[New]] [[a/Old]]"}, 1},
		{"attachment beside a note named after it", "a/Old.png", "a/New.png",
			map[string]string{"a/Old.png": "p", "a/Old.png.md": "q", "B.md": "![x](a/Old.png) ![[a/Old.png]] [[a/Old.png.md]]"},
			map[string]string{"B.md": "![x](a/New.png) ![[a/New.png]] [[a/Old.png.md]]"}, 2},
		{"attachment with an encoded dot", "assets/Old.png", "assets/New.png",
			map[string]string{"assets/Old.png": "p", "docs/Old.png.md": "q", "B.md": "[x](Old%2Epng)"},
			map[string]string{"B.md": "[x](New.png)"}, 1},
		{"attachment named without its folder", "a/Old.png", "a/New.png",
			map[string]string{"a/Old.png": "p", "Old.png.md": "q", "b/Old.png.md": "r", "B.md": "![[Old.png]] ![x](Old.png)"},
			map[string]string{"B.md": "![[New.png]] ![x](New.png)"}, 2},
		{"ignored note beside the link", "Old.md", "New.md",
			map[string]string{"Old.md": "o", "a/Old.md": "ao", "a/B.md": "[x](Old) [y](Old.md)", ".rhizome/ignore": "/a/Old.md\n"},
			map[string]string{"a/B.md": "[x](New) [y](Old.md)"}, 1},
		{"attachment with a copy in the trash", "img/Old.png", "img/New.png",
			map[string]string{"img/Old.png": "p", ".trash/Old.png": "t", "B.md": "![[Old.png]]"},
			map[string]string{"B.md": "![[New.png]]"}, 1},
		{"attachment in an ignored folder", "B.md", "work/B.md",
			map[string]string{"work/img/c.png": "p", "work/Images/c.png": "q", "Resources/c.png": "r", "B.md": "![[c.png]]", ".rhizome/ignore": "/work/img/\n"},
			map[string]string{"work/B.md": "![[c.png]]"}, 0},
		{"relative wikilink", "a/Old.png", "a/New.png",
			map[string]string{"a/Old.png": "p", "Old.png": "q", "a/B.md": "![[./Old.png]]"},
			map[string]string{"a/B.md": "![[./New.png]]"}, 1},
		{"relative wikilink to a note that changes folder", "a/Old.md", "b/Old.md",
			map[string]string{"a/Old.md": "o", "a/B.md": "[[./Old]] [[./Old.md#h|x]]"},
			map[string]string{"a/B.md": "[[../b/Old]] [[../b/Old.md#h|x]]"}, 2},
		{"folder with the note's name, spelled as a folder", "docs/Old.md", "docs/New.md",
			map[string]string{"docs/Old.md": "o", "docs/Old/README.md": "r", "b/B.md": "[x](../docs/Old/) [y](../docs/Old.md)"},
			map[string]string{"b/B.md": "[x](../docs/Old/) [y](../docs/New.md)"}, 1},
		{"encoded slash", "a/Old.md", "a/New.md",
			map[string]string{"a/Old.md": "o", "x/a/Old.md": "xo", "B.md": "[x](a%2FOld)", ".rhizome/ignore": "/a/Old.md\n"},
			map[string]string{"B.md": "[x](a/New)"}, 1},
		{"ignored notes with one name", "a/Old.md", "New.md",
			map[string]string{"a/Old.md": "o", "a/x/Old.md": "d", "B.md": "[[Old]]", ".rhizome/ignore": "/a/Old.md\n/a/x/Old.md\n"},
			map[string]string{"B.md": "[[New]]"}, 1},
		{"backtick in the new name", "Old.md", "New`Note.md",
			map[string]string{"Old.md": "o", "Other.md": "t", "B.md": "[x](Old.md) [[Other]] [x](Old.md)"},
			map[string]string{"B.md": "[x](New%60Note.md) [[Other]] [x](New%60Note.md)"}, 2},
		{"links that are not vault paths", "docs/Old Note.md", "docs/New.md",
			map[string]string{"docs/Old Note.md": "o", "B.md": "[x](//docs/Old Note.md) [y](\u00a0docs/Old Note.md)"},
			map[string]string{"B.md": "[x](//docs/Old Note.md) [y](\u00a0docs/New.md)"}, 1},
		{"upper-case extension", "Old.md", "New.md",
			map[string]string{"Old.md": "o", "B.MD": "[[Old]]"},
			map[string]string{"B.MD": "[[New]]"}, 1},
		{"alias", "a/Old.md", "b/New.md",
			map[string]string{"a/Old.md": "---\naliases: [Nick]\n---\n", "B.md": "[[Nick]]"},
			map[string]string{"B.md": "[[Nick]]"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			after, summary, err := moveInLinkVault(t, tc.files, false, actions.MoveRequest{Source: tc.source, Target: tc.target})
			require.NoError(t, err)
			for name, want := range tc.want {
				require.Equal(t, want, after[name], name)
			}
			require.Equal(t, tc.updates, summary.TotalLinkUpdates)
		})
	}
}

func TestMoveNotesRefusesToStrandLinks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, target, want string
		files                      map[string]string
	}{
		{"moved to the root beside a same-named note", "a/Old.md", "Old.md", `B.md:2: "a/Old" reaches a/Old.md`,
			map[string]string{"a/Old.md": "o", "b/Old.md": "bo", "B.md": "\n[[a/Old]]"}},
		{"new name makes another note's link ambiguous", "a/Old.md", "a/New.md", `B.md:1: "New" reaches New.md`,
			map[string]string{"a/Old.md": "o", "New.md": "n", "B.md": "[[New]]"}},
		{"new name takes another note's alias", "Old.md", "Nick.md", `B.md:1: "Nick" reaches a/Real.md`,
			map[string]string{"Old.md": "o", "a/Real.md": "---\naliases: Nick\n---\n", "B.md": "[[Nick]]"}},
		{"new name ends a quoted property", "Old.md", "Ann's.md", "B.md: the new name would break",
			map[string]string{"Old.md": "o", "B.md": "---\naliases: [Nick]\nparent: '[[Old]]'\n---\n"}},
		{"new name opens a code span", "Old.md", "New`Note.md", `B.md:1: "Old" reaches Old.md`,
			map[string]string{"Old.md": "o", "A.md": "a", "B.md": "[[Old]] `[[A]]`"}},
		{"attachment name a wikilink cannot hold", "a/Old.png", "a/New#1.png", `B.md:1: "a/Old.png" reaches a/Old.png`,
			map[string]string{"a/Old.png": "p", "B.md": "![[a/Old.png]]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			after, summary, err := moveInLinkVault(t, tc.files, false, actions.MoveRequest{Source: tc.source, Target: tc.target})
			require.ErrorContains(t, err, tc.want)
			require.Equal(t, validate.NamespaceNotStarted, summary.Mutation.Current.Decision)
			require.Equal(t, tc.files, after)
		})
	}
}

func TestMoveNotesFindsLinksWhenTheRequestSpellsAnotherCase(t *testing.T) {
	t.Parallel()
	if !obsidian.IsCaseInsensitiveFS() {
		t.Skip("the request names no file here")
	}
	after, _, err := moveInLinkVault(t, map[string]string{"a/Old.md": "o", "B.md": "[[Old]] [[a/Old]] [x](a/Old.md)"}, false, actions.MoveRequest{Source: "a/old.md", Target: "Old.md"})
	require.NoError(t, err)
	require.Equal(t, "[[Old]] [[Old]] [x](Old.md)", after["B.md"])
}

// macOS opens a file whichever way its accents are spelled. Linux and Windows
// keep the two spellings apart.
func TestMoveNotesReadsAccentsAsTheFilesystemDoes(t *testing.T) {
	t.Parallel()
	const onDisk, typed = "files/Re\u0301sume\u0301.pdf", "files/R\u00e9sum\u00e9.pdf"
	probe := t.TempDir()
	seedMoveEndpoint(t, probe, onDisk, "p")
	if _, err := os.Stat(filepath.Join(probe, typed)); err != nil {
		after, _, err := moveInLinkVault(t, map[string]string{typed: "p", onDisk: "q", "B.md": "[x](" + typed + ") [y](" + onDisk + ")"}, false,
			actions.MoveRequest{Source: typed, Target: "files/New.pdf"})
		require.NoError(t, err)
		require.Equal(t, "[x](files/New.pdf) [y]("+onDisk+")", after["B.md"])
		return
	}
	after, summary, err := moveInLinkVault(t, map[string]string{onDisk: "p", "B.md": "![[" + path.Base(typed) + "]] [x](" + typed + ") [y](" + onDisk + ")"}, false,
		actions.MoveRequest{Source: typed, Target: "files/New.pdf"})
	require.NoError(t, err)
	require.Equal(t, 3, summary.TotalLinkUpdates)
	require.Equal(t, "![[New.pdf]] [x](files/New.pdf) [y](files/New.pdf)", after["B.md"])
}

const ignoredFolder = "ignored/"

type reachedLink struct {
	graph string // the note the graph reaches
	opens string // the file at the path the link spells out, or the graph's note, or the file Obsidian opens
	line  int
}

func reachedLinks(t *testing.T, files map[string]string, note string) []reachedLink {
	t.Helper()
	indexer := namespaceTestMetadata(t)
	var notes []string
	aliases := make(map[string][]string)
	for name, content := range files {
		if strings.HasSuffix(name, ".md") && !strings.HasPrefix(name, ignoredFolder) {
			source, err := indexer.ProjectNoteLinkSource(name, content, 0)
			require.NoError(t, err)
			notes = append(notes, name)
			aliases[name] = source.Aliases
		}
	}
	cache := obsidian.BuildNotePathCacheWithAliases(notes, aliases)
	var visible []string
	for name := range files {
		if !strings.HasPrefix(name, ".") {
			visible = append(visible, name)
		}
	}
	slices.Sort(visible)
	index := obsidian.NewVaultFileIndex(visible)
	source, err := indexer.ProjectNoteLinkSource(note, files[note], 0)
	require.NoError(t, err)
	var reached []reachedLink
	for _, link := range source.AuthoredLinks {
		target, _ := notemeta.ResolveProjectedLink(cache, note, nil, link)
		result := reachedLink{graph: target, opens: target, line: strings.Count(files[note][:link.RawRange.StartByte], "\n")}
		written, markdown := link.Path, link.Resolution == noteformat.LinkResolutionRelativePath
		if markdown {
			written, err = url.PathUnescape(link.Path)
			require.NoError(t, err)
		}
		literal := path.Join(path.Dir(note), written)
		if strings.HasPrefix(written, "/") || !markdown && !strings.HasPrefix(written, ".") {
			literal = strings.TrimPrefix(written, "/")
		}
		switch file, found := index.Resolve(written, note); {
		case written == "":
		case files[literal] != "" && (markdown || strings.Contains(written, "/")):
			result.opens = literal
		case files[literal+".md"] != "" && strings.Contains(written, "/"):
			result.opens = literal + ".md"
		case !markdown && (strings.HasPrefix(written, "./") || strings.HasPrefix(written, "../")):
			result.opens = "" // the graph matches by name, but Obsidian opens nothing
		case found && path.Base(file) == path.Base(written) && path.Ext(file) != ".md":
			result.opens = file
		// The graph calls a name that several notes share ambiguous. Obsidian opens
		// the root note, and a move keeps that much.
		case target == "" && found && (!slices.Contains(notes, file) || !strings.Contains(file, "/")):
			result.opens = file
		}
		reached = append(reached, result)
	}
	return reached
}

// For random small vaults, every link that reached a note before a move reaches
// the same note after it, and no unrelated line changes.
func TestMoveNotesKeepsEveryResolvedLink(t *testing.T) {
	t.Parallel()
	const vaults = 60
	dirs := []string{"", "a", "b", "My Folder", "a/deep"}
	names := []string{"Old", "Two Words", "Näme", "Plan (1)", "Zed", "50% #1"}
	moved := make([]bool, vaults)
	t.Run("vaults", func(t *testing.T) {
		for seed := range vaults {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				random := rand.New(rand.NewSource(int64(seed)))
				pick := func(values []string) string { return values[random.Intn(len(values))] }
				files := map[string]string{"a/pic 1.png": "p", ".trash/Old.png": "t", ".rhizome/ignore": ignoredFolder + "\n"}
				for range 4 {
					files[path.Join(pick(append(dirs, ignoredFolder, ignoredFolder+"a")), pick([]string{"Old.png", "Zed.png", "Plan.md.png"}))] = "p"
				}
				files[ignoredFolder+pick(names)+".md"] = "i"
				for range 9 {
					files[path.Join(pick(dirs), pick(names))+".md"] = "x"
				}
				var notes []string
				for name := range files {
					if !strings.HasPrefix(name, ".") {
						notes = append(notes, name)
					}
				}
				slices.Sort(notes)
				for _, note := range notes {
					if !strings.HasSuffix(note, ".md") || strings.HasPrefix(note, ignoredFolder) {
						continue
					}
					lines := []string{"---", `up: "[[` + strings.TrimSuffix(pick(notes), ".md") + `]]"`}
					if random.Intn(4) == 0 {
						lines = append(lines, "aliases: ["+pick([]string{"Nick", "Zed", "Fresh"})+"]")
					}
					lines = append(lines, "---", "# Top")
					for range 8 {
						to := pick(notes)
						rel, err := filepath.Rel(path.Dir(note), to)
						require.NoError(t, err)
						rel = filepath.ToSlash(rel)
						escaped := strings.ReplaceAll(url.PathEscape(rel), "%2F", "/")
						name := strings.TrimSuffix(path.Base(to), ".md")
						angled := strings.NewReplacer("%", "%25", "#", "%23").Replace(rel)
						at := pick([]string{"", "", "#Top"})
						lines = append(lines, "- "+pick([]string{
							"[[" + name + at + "]]", "[[" + strings.TrimSuffix(to, ".md") + at + "|label]]", "![[" + to + "]]",
							"[x](<" + angled + at + ">)", "[x](" + escaped + at + ")", `[x](` + escaped + ` "T")`, "[x](" + strings.TrimSuffix(escaped, ".md") + ")",
							"[x](/" + strings.ReplaceAll(url.PathEscape(to), "%2F", "/") + ")", "[[Nick]]", "[[stale/" + name + "]]", "![[" + path.Base(to) + "]]", "![[./" + rel + "]]", "[[./" + strings.TrimSuffix(rel, ".md") + "]]", "[[Missing]]", "`[[" + name + "]]`",
							"[![i](" + escaped + ")](" + escaped + ")",
						}))
					}
					files[note] = strings.Join(lines, "\n") + "\n"
				}

				targets := make(map[string]string)
				var moves []actions.MoveRequest
				for range 1 + random.Intn(2) {
					from := pick(notes)
					to := path.Join(pick(append(dirs, "c/new")), pick([]string{path.Base(from), path.Base(from), "Fresh.md", "New (2) Nöte.md", "100% #2.md"}))
					taken := files[to] != "" || targets[from] != "" || path.Ext(from) != path.Ext(to)
					for _, other := range targets {
						taken = taken || other == to
					}
					if !taken {
						targets[from] = to
						moves = append(moves, actions.MoveRequest{Source: from, Target: to})
					}
				}
				if len(moves) == 0 {
					return
				}
				after, _, err := moveInLinkVault(t, files, false, moves...)
				if err != nil {
					require.ErrorContains(t, err, "would stop reaching their note")
					require.Equal(t, files, after)
					return
				}
				moved[seed] = true
				final := func(name string) string {
					if target := targets[name]; target != "" {
						return target
					}
					return name
				}
				require.Len(t, after, len(files))
				for _, note := range notes {
					if !strings.HasSuffix(note, ".md") || strings.HasPrefix(note, ignoredFolder) {
						continue
					}
					old, now := reachedLinks(t, files, note), reachedLinks(t, after, final(note))
					oldLines, newLines := strings.Split(files[note], "\n"), strings.Split(after[final(note)], "\n")
					require.Len(t, newLines, len(oldLines), note)
					require.Len(t, now, len(old), note)
					mayChange := make(map[int]bool)
					for i, link := range old {
						context := fmt.Sprintf("%v: %s: %q became %q", moves, note, oldLines[link.line], newLines[link.line])
						if link.opens != "" && (targets[link.opens] != "" || final(note) != note || link.graph == link.opens) {
							require.Equal(t, final(link.opens), now[i].opens, context)
						}
						if link.graph != "" && link.graph == link.opens {
							require.Equal(t, final(link.graph), now[i].graph, context)
						}
						mayChange[link.line] = mayChange[link.line] || final(note) != note || targets[link.opens] != ""
					}
					for i := range oldLines {
						if !mayChange[i] {
							require.Equal(t, oldLines[i], newLines[i], note)
						}
					}
				}
			})
		}
	})
	count := 0
	for _, ok := range moved {
		if ok {
			count++
		}
	}
	require.Greater(t, count, vaults/3, "too few vaults moved to prove anything")
}
