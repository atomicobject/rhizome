package ghsource_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource/fixture"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestDiscovery(t *testing.T) {
	t.Parallel()
	b := hosted.Binding{InstallationID: 7, OwnerID: 8, RepoID: 9, Branch: "release/test"}
	f, err := fixture.New(b, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.AddUser("alice", 11)
	d, err := ghsource.NewDiscovery(ghsource.Config{AppCredentials: f.AppCredentials(), UserLinks: f.UserLinkResolver, APIBaseURL: f.APIBaseURL(), AllowLoopbackHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	link, err := d.Link("alice")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	f.ConfigureInstallationsPagination([]map[string]any{{"id": 100}}, 1, "")
	repos, err := d.Repositories(ctx, "alice", link, map[int64]bool{12: true})
	if err != nil || len(repos) != 0 || len(f.MintedInstallationTokens()) != 0 {
		t.Fatalf("non-enrolled result %v, %v", repos, err)
	}
	for _, call := range f.RequestLog() {
		if call.Path == "/repositories/9" || call.Path == "/repositories/12" {
			t.Fatal("probed unapproved or inaccessible repository")
		}
	}
	page := func(path, body string) {
		f.InjectFault(fixture.FaultRule{EndpointPrefix: path, Count: 1, Status: 200, Body: []byte(body), Headers: map[string]string{"Link": fmt.Sprintf("<%s%s?page=2>; rel=\"next\"", f.APIBaseURL(), path)}})
	}
	page("/user/installations/7/repositories", `{"repositories":[{"id":9,"owner":{"id":78}}]}`)
	repos, err = d.Repositories(ctx, "alice", link, map[int64]bool{9: true})
	if err != nil || !slices.Equal(repos, []ghsource.Repository{{Binding: b, Path: f.FullName(), Private: true}}) {
		t.Fatalf("repos %v, %v", repos, err)
	}
	page("/repositories/9/branches", fmt.Sprintf(`[{"name":"alpha","commit":{"sha":%q}}]`, f.Head()))
	branches, binding, err := d.Branches(ctx, "alice", link, 9)
	if err != nil || binding != b || !slices.Equal(branches, []string{"alpha", b.Branch}) {
		t.Fatalf("branches %v, %v", branches, err)
	}
	f.InjectFault(fixture.FaultRule{EndpointPrefix: "/repositories/9/branches", Count: 1, Status: 200, Body: []byte("[]"), Headers: map[string]string{"Link": `<https://example.invalid/repositories/9/branches?page=2>; rel="next"`}})
	if _, _, err = d.Branches(ctx, "alice", link, 9); err == nil {
		t.Fatal("accepted off-host pagination")
	}
	deny := func() {
		t.Helper()
		if rows, _ := d.Repositories(ctx, "alice", link, map[int64]bool{9: true}); len(rows) != 0 {
			t.Fatal("returned denied repository")
		}
		if names, _, err := d.Branches(ctx, "alice", link, 9); len(names) != 0 || err == nil {
			t.Fatal("returned denied branches")
		}
	}
	f.SetAccess("alice", false)
	deny()
	f.SetAccess("alice", true)
	f.SetMintedTokenOverride(map[string]string{"contents": "read", "issues": "write"}, nil)
	deny()
	f.SetMintedTokenOverride(nil, nil)
	f.TransferRepo(88)
	deny()
	f.TransferRepo(8)
	f.TransferUserIdentity("alice", 99)
	deny()
	f.TransferUserIdentity("alice", 11)
	f.SetRequestHook(func(_, path string) {
		if path == "/repositories/9/branches" {
			f.SetLinkedUserID("alice", 22)
		}
	})
	if _, _, err = d.Branches(ctx, "alice", link, 9); err == nil {
		t.Fatal("link changed during branch discovery")
	}
}
