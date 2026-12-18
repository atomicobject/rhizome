package cloudapp_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

func TestBrowseSnapshotPagesAndLinks(t *testing.T) {
	notes := map[string][]byte{
		"a.md":     []byte("# Getting started\n\n[Last](sub/z.md) and [[missing]].\n"),
		"sub/z.md": []byte("---\nid: SPEC-9999\naliases: [LastAlias]\n---\n\n# Last note\n"),
	}
	for i := 1; i < readerwire.BrowsePageSize; i++ {
		notes[fmt.Sprintf("b%03d.md", i)] = []byte(fmt.Sprintf("# Page %d\n", i))
	}
	s := newTestStack(t, stackOptions{initialNotes: notes})
	const sub = "ao-browser-150"
	s.fixture.AddUser(sub, 4250)
	cookie := s.signIn(sub, "reader@atomicobject.com", "reader-gh", 4250)
	var v vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", cookie, map[string]any{"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Browse"}, http.StatusOK, &v)
	st := s.openStatus(cookie, v.ID)
	url := "/api/vaults/" + v.ID + "/browse"
	browse := func(offset int) readerwire.BrowsePage {
		var page readerwire.BrowsePage
		s.doJSON(http.MethodPost, url, cookie, map[string]any{"generation": st.Generation, "offset": offset}, http.StatusOK, &page)
		return page
	}
	first := browse(0)
	if len(first.Results) != readerwire.BrowsePageSize || first.Next != readerwire.BrowsePageSize {
		t.Fatalf("first page length %d next %d", len(first.Results), first.Next)
	}
	last := browse(first.Next)
	if len(last.Results) != 1 || last.Next != 0 || last.Results[0].Path != "sub/z.md" {
		t.Fatalf("last page %+v", last)
	}
	if len(last.Results[0].Aliases) != 2 || last.Results[0].Aliases[0] != "LastAlias" || last.Results[0].Aliases[1] != "SPEC-9999" {
		t.Fatalf("expected sorted aliases [LastAlias SPEC-9999], got %+v", last.Results[0].Aliases)
	}
	pastEnd := browse(readerwire.BrowsePageSize + 50)
	if len(pastEnd.Results) != 0 || pastEnd.Next != 0 {
		t.Fatalf("out-of-range nonnegative offset should return empty terminal page, got %+v", pastEnd)
	}
	a := first.Results[0]
	if a.Title != "Getting started" || len(a.Links) != 1 || a.Links[0] != last.Results[0].Handle {
		t.Fatalf("source %+v, target %+v", a, last.Results[0])
	}
	for _, tc := range []struct {
		generation     int64
		offset, status int
	}{{st.Generation, -1, http.StatusBadRequest}, {st.Generation + 1, 0, http.StatusConflict}} {
		if resp, _ := s.do(http.MethodPost, url, cookie, map[string]any{"generation": tc.generation, "offset": tc.offset}, nil); resp.StatusCode != tc.status {
			t.Fatalf("browse %+v returned %d", tc, resp.StatusCode)
		}
	}
}
