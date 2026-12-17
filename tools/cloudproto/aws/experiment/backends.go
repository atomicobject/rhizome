package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/identity"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/managed"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
	"github.com/aws/aws-sdk-go-v2/aws"
)

type platform interface {
	Create(context.Context) error
	Prepare(context.Context, string, string) (map[string]string, error)
	Start(context.Context, string) (string, error)
	Stop(context.Context, string) error
	Healthy(context.Context, string) (bool, error)
	Floor(context.Context, int) error
	Hosts(context.Context) ([]string, error)
	Close(context.Context) error
}

type backend struct{ platform }

func (b backend) Lose(ctx context.Context, h string) error {
	if d, ok := b.platform.(*direct.Direct); ok {
		return d.Lose(ctx, h)
	}
	return ErrSafety
}
func (b backend) Floor(ctx context.Context, n int) ([]string, error) {
	if err := b.platform.Floor(ctx, n); err != nil {
		return nil, err
	}
	if m, ok := b.platform.(*managed.Managed); ok {
		return m.Reservations(ctx)
	}
	return nil, nil
}

type authorizer struct{ *identity.Identity }

func (a authorizer) Authorize(ctx context.Context, s, v, op string) error {
	err := a.Identity.Authorize(ctx, s, v, op)
	if errors.Is(err, identity.ErrPermission) {
		return hosted.ErrDenied
	}
	return err
}

type isolatedDocker string

func (d isolatedDocker) Run(ctx context.Context, s managed.CommandSpec) (managed.CommandResult, error) {
	if s.Env == nil {
		s.Env = make(map[string]string)
	}
	s.Env["DOCKER_CONFIG"] = string(d)
	return (managed.ExecRunner{}).Run(ctx, s)
}

func dockerConfig(dir, account string) error {
	if !accountID.MatchString(account) {
		return ErrSafety
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	source := os.Getenv("DOCKER_CONFIG")
	if source == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		source = filepath.Join(home, ".docker")
	}
	plugin := filepath.Join(source, "cli-plugins", "docker-buildx")
	if fi, err := os.Stat(plugin); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0111 != 0 {
		target, err := filepath.Abs(plugin)
		if err != nil {
			return err
		}
		if err = os.Mkdir(filepath.Join(dir, "cli-plugins"), 0700); err != nil {
			return err
		}
		if err = os.Symlink(target, filepath.Join(dir, "cli-plugins", "docker-buildx")); err != nil {
			return err
		}
	}
	registry := account + ".dkr.ecr." + Region + ".amazonaws.com"
	config, err := json.Marshal(map[string]map[string]struct{}{"auths": {registry: {}}})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config.json"), config, 0600)
}

func newBackend(cfg aws.Config, o Options, run, bucket string, network map[string]string, temp string) (backend, error) {
	if err := o.Validate(); err != nil {
		return backend{}, err
	}
	if o.Runtime == "direct" {
		d, err := direct.New(cfg, run, o.Account, bucket, network, o.Artifacts, direct.WithCPUOvercommit(true))
		return backend{d}, err
	}
	dir := filepath.Join(temp, "docker")
	if err := dockerConfig(dir, o.Account); err != nil {
		return backend{}, err
	}
	m, err := managed.New(cfg, run, o.Account, bucket, network, o.Artifacts,
		managed.WithAllowECSComputeRole(o.AllowComputeRole), managed.WithGenpolicyBundleDir(os.Getenv("RZM_GENPOLICY_DIR")), managed.WithRunner(isolatedDocker(dir)))
	return backend{m}, err
}

var _ trials.FleetBackend = backend{}
var _ trials.Authorizer = authorizer{}
