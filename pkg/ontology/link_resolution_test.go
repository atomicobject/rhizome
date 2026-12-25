package ontology

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// A note that changes what a link value resolves to must find that link by its
// dependency key, or the stored target goes stale.
func TestLinkDependencyKeyFindsEveryNoteThatChangesTheTarget(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2))
	pick := func(values ...string) string { return values[random.IntN(len(values))] }
	notePath := func() string {
		return pick("", "p/", "q/", "p/q/", "P/") + pick("a", "A", "b", "a b", "v1.2", "a.html", "C#", "C #1", "#1", "a.md#2") + pick(".md", ".md", ".html", ".htm")
	}
	changed := 0
	for range 60000 {
		target := pick("", "./", "../", "/", "p/", "q/", "../p/", "p/q/", `p\`) + pick("a", "A", "b", "a%20b", "v1.2", "a.html", "nick", "C%23", "C%20%231", "%231", "a.md%232", "x/y%23z", "%20") + pick("", ".md", ".html", ".htm", "#Role")
		raw := "[Ada](" + target + pick("", ` "Ada"`) + ")"
		key := readmodel.LinkDependencyKey(raw)
		require.Equal(t, strings.TrimSpace(key), key, raw) // the store drops a blank key
		from := pick("n.md", "p/n.md", "p/q/n.md")
		before := []string{from}
		for range random.IntN(4) {
			if note := notePath(); !slices.Contains(before, note) {
				before = append(before, note)
			}
		}
		added := notePath()
		if slices.Contains(before, added) {
			continue
		}
		aliases := map[string][]string{}
		if random.IntN(3) == 0 {
			aliases[added] = []string{pick("nick", "Nick", "a b", "C#", "#1", "x/y#z", "nick.md")}
		}
		old, oldOK := ResolveLinkValue(obsidian.BuildNotePathCacheWithAliases(before, nil), raw, from)
		now, nowOK := ResolveLinkValue(obsidian.BuildNotePathCacheWithAliases(append(before, added), aliases), raw, from)
		if old == now && oldOK == nowOK {
			continue
		}
		changed++
		require.Contains(t, ontologyDependencyTargetInputNorms([]string{added}, aliases), key, "%s from %s, adding %s to %v", raw, from, added, before)
	}
	require.Greater(t, changed, 500)
}
