package fixture_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource/fixture"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestFixtureContractLifecycle(t *testing.T) {
	t.Parallel()
	binding := hosted.Binding{InstallationID: 11, OwnerID: 22, RepoID: 33, Branch: "main"}
	f, err := fixture.New(binding, "")
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	f.AddUser("alice", 1001)
	client := f.Client()
	var _ hosted.Source = client

	ctx := context.Background()
	tip, err := client.Tip(ctx)
	if err != nil {
		t.Fatalf("Tip: %v", err)
	}
	link, err := client.Link("alice")
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	if err := client.Authorize(ctx, "alice", tip, link); err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	f.SetAccess("alice", false)
	if err := client.Authorize(ctx, "alice", tip, link); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied after SetAccess(false), got %v", err)
	}
	f.SetAccess("alice", true)
	if err := client.Authorize(ctx, "alice", tip, link); err != nil {
		t.Fatalf("expected recovery after SetAccess(true): %v", err)
	}

	f.Outage(true)
	if _, err := client.Tip(ctx); !errors.Is(err, ghsource.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable during Outage(true), got %v", err)
	}
	f.Outage(false)
	if got, err := client.Tip(ctx); err != nil || got != tip {
		t.Fatalf("expected recovery after Outage(false), got %q, %v", got, err)
	}

	if _, err := fixture.New(binding, filepath.Join(t.TempDir(), "not-a-repo")); err == nil {
		t.Fatal("expected error for invalid bareOrigin path")
	}
	if _, err := fixture.New(hosted.Binding{}, ""); err == nil {
		t.Fatal("expected error for invalid binding")
	}

	f.Close()
}
