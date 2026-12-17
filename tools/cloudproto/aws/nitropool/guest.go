package nitropool

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"net/netip"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool/internal/stream"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/warmpool"
)

type fixedHosts []warmpool.HostInfo

func (hosts fixedHosts) ListHosts(context.Context) ([]warmpool.HostInfo, error) { return hosts, nil }
func (fixedHosts) LaunchHost(context.Context, string) (warmpool.HostInfo, error) {
	return warmpool.HostInfo{}, warmpool.ErrHostLaunchRefused
}
func (fixedHosts) TerminateHost(context.Context, string) error { return warmpool.ErrHostLaunchRefused }

type guest struct {
	*readerclient.Client
	d      *direct.Direct
	handle string
}

func (g *guest) Close() error {
	err := g.Client.Close()
	return errors.Join(err, stop(g.d, g.handle))
}

func stop(d *direct.Direct, handle string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return d.Stop(ctx, handle)
}

func boot(d *direct.Direct, hosts map[string]netip.AddrPort, cfg *tls.Config, signer ed25519.PrivateKey) func(context.Context, string, int) (hosted.Guest, error) {
	return func(ctx context.Context, id string, _ int) (hosted.Guest, error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		handle, err := d.StartPooled(ctx, id)
		if err != nil {
			return nil, err
		}
		conn, err := stream.Dial(ctx, cfg, hosts[id], handle)
		if err != nil {
			return nil, errors.Join(err, stop(d, handle))
		}
		client, err := readerclient.New(ctx, conn, signer)
		if err != nil {
			conn.Close()
			return nil, errors.Join(err, stop(d, handle))
		}
		reader, ok := client.(*readerclient.Client)
		if !ok {
			return nil, errors.Join(hosted.ErrDenied, client.Close(), stop(d, handle))
		}
		return &guest{Client: reader, d: d, handle: handle}, nil
	}
}
