// Command cloudbench compares the two encrypted transports against identical
// local fixtures. It never takes production keys or a service endpoint.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"os/signal"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/mailbox"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
)

type ready struct {
	hosted.Guest
	key [32]byte
}

func (g *ready) Open(ctx context.Context, a hosted.Assignment, auth hosted.Authorize) error {
	a.Attest, a.Wrap = readerclient.TestEnvelopes(a.Run, a.Vault, g.key)
	clear(g.key[:])
	return g.Guest.Open(ctx, a, auth)
}

func (g *ready) ExtraMetrics() map[string]any { return map[string]any{"ready_vm_hit": true} }

func compare(ctx context.Context, artifacts, image string) error {
	_, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	baseline := func(ctx context.Context, vault, revision string, key [32]byte, data []byte) (hosted.Guest, error) {
		return mailbox.NewBaseline(ctx, artifacts, image, vault, revision, key, data)
	}
	candidate := func(ctx context.Context, _, _ string, key [32]byte, _ []byte) (hosted.Guest, error) {
		g, err := readerclient.StartDocker(ctx, artifacts, image, signer)
		if err != nil {
			return nil, err
		}
		return &ready{Guest: g, key: key}, nil
	}
	return trials.Compare(ctx, artifacts, baseline, candidate, os.Stdout)
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: cloudbench ARTIFACT_DIR LOCAL_TEST_TAG")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := compare(ctx, os.Args[1], os.Args[2])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "reader comparison failed:", err)
		os.Exit(1)
	}
}
