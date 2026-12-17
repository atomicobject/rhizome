package nitropool

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool/internal/stream"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/warmpool"
)

type fixedHosts struct {
	d     *direct.Direct
	hosts []warmpool.HostInfo
}

func (f *fixedHosts) ListHosts(ctx context.Context) ([]warmpool.HostInfo, error) {
	states, err := f.d.PreparedHostStates(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]warmpool.HostInfo, 0, len(f.hosts))
	for _, h := range f.hosts {
		info := h
		if h.Capacity != nil {
			cp := *h.Capacity
			info.Capacity = &cp
		}
		state := states[h.HostID]
		if state == "" {
			state = string(warmpool.HostStateUnhealthy)
		}
		info.State = state
		out = append(out, info)
	}
	return out, nil
}

func (*fixedHosts) LaunchHost(context.Context, string) (warmpool.HostInfo, error) {
	return warmpool.HostInfo{}, warmpool.ErrHostLaunchRefused
}

func (*fixedHosts) TerminateHost(context.Context, string) error {
	return warmpool.ErrHostLaunchRefused
}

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

func stopAfterFailure(d *direct.Direct, handle string, cause error) error {
	if err := stop(d, handle); err != nil {
		return errors.Join(warmpool.ErrSlotReserved, err, cause)
	}
	return cause
}

func boot(d *direct.Direct, hosts map[string]netip.AddrPort, cfg *tls.Config, signer ed25519.PrivateKey) func(context.Context, string, int) (hosted.Guest, error) {
	return func(ctx context.Context, id string, _ int) (hosted.Guest, error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		handle, err := d.StartPooled(ctx, id)
		if err != nil {
			if errors.Is(err, direct.ErrUnconfirmedBoot) {
				return nil, errors.Join(warmpool.ErrSlotReserved, err)
			}
			if errors.Is(err, direct.ErrHostUnavailable) {
				return nil, fmt.Errorf("%w: %w", warmpool.ErrHostUnavailable, err)
			}
			return nil, err
		}
		conn, err := stream.Dial(ctx, cfg, hosts[id], handle)
		if err != nil {
			return nil, stopAfterFailure(d, handle, err)
		}
		client, err := readerclient.New(ctx, conn, signer)
		if err != nil {
			conn.Close()
			return nil, stopAfterFailure(d, handle, err)
		}
		reader, ok := client.(*readerclient.Client)
		if !ok {
			return nil, stopAfterFailure(d, handle, errors.Join(hosted.ErrDenied, client.Close()))
		}
		return &guest{Client: reader, d: d, handle: handle}, nil
	}
}
