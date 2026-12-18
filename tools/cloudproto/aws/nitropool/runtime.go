// Package nitropool binds hosted controllers to a fixed inventory of Nitro Sandboxes.
package nitropool

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/hostagent"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool/internal/stream"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/warmpool"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

type Config struct {
	Run, Account, Bucket, StateDir string
	Network                        map[string]string
	CPUOvercommit                  bool
	PCR0, SignerFile               string
	Hosts                          map[string]string
	CAFile, CertFile, KeyFile      string
	IssuerRoleARN                  string
	VaultKeys                      map[string]string
}

type Runtime struct {
	Pool     hosted.Pool
	keys     map[string]*attestation.PooledVaultKey
	registry *attestation.RecipientRegistry
}

// RouterConfig connects an untrusted Router to prepared Nitro hosts without
// holding the Issuer private key, IssuerRoleARN, or KMS VaultKeys.
type RouterConfig struct {
	Run, Account, Bucket, StateDir string
	Network                        map[string]string
	CPUOvercommit                  bool
	PCR0                           string
	IssuerPublicKeyHex             string
	PolicySignerHex                string
	DeliveryGatePubKeyHex          string
	BundleDigest                   string
	Hosts                          map[string]string
	CAFile, CertFile, KeyFile      string
	RemoteSigner                   readerclient.TranscriptSigner
}

// Prepare uploads the pooled EIF during separately authorized provisioning.
func Prepare(ctx context.Context, d *direct.Direct, signer ed25519.PublicKey) (direct.PreparedPoolRecord, error) {
	if _, err := d.PreparePool(ctx, hex.EncodeToString(signer)); err != nil {
		return direct.PreparedPoolRecord{}, err
	}
	return d.PreparedPoolInfo()
}

// PrepareE2E uploads a pooled EIF with E2E policy signer, delivery gate key,
// and bundle digest pinned into PCR0.
func PrepareE2E(ctx context.Context, d *direct.Direct, issuerPub, policyPub ed25519.PublicKey, deliveryGatePub *ecdh.PublicKey, bundleDigest string) (direct.PreparedPoolRecord, error) {
	if len(issuerPub) != ed25519.PublicKeySize || len(policyPub) != ed25519.PublicKeySize || deliveryGatePub == nil {
		return direct.PreparedPoolRecord{}, errors.New("invalid E2E pool preparation keys")
	}
	opts := direct.PoolE2EOptions{
		PolicySignerHex:       hex.EncodeToString(policyPub),
		DeliveryGatePubKeyHex: hex.EncodeToString(deliveryGatePub.Bytes()),
		BundleDigest:          bundleDigest,
	}
	if _, err := d.PreparePoolE2E(ctx, hex.EncodeToString(issuerPub), opts); err != nil {
		return direct.PreparedPoolRecord{}, err
	}
	return d.PreparedPoolInfo()
}

// NewRouterPool attaches an untrusted Router to prepared Nitro hosts using a
// remote Key Issuer transcript signer and zero local KMS/Issuer keys.
func NewRouterPool(ctx context.Context, cfg aws.Config, c RouterConfig) (hosted.Pool, error) {
	if !filepath.IsAbs(c.StateDir) || len(c.Hosts) == 0 || len(c.Hosts) > direct.MaxHosts || c.RemoteSigner == nil {
		return nil, errors.New("require absolute Direct state directory, prepared hosts, and remote signer")
	}
	d, err := direct.New(cfg, c.Run, c.Account, c.Bucket, c.Network, "", direct.WithStateDir(c.StateDir), direct.WithCPUOvercommit(c.CPUOvercommit))
	if err != nil {
		return nil, err
	}
	stsClient := sts.NewFromConfig(cfg)
	return openRouterPool(ctx, d, stsClient, c)
}

func openRouterPool(ctx context.Context, d *direct.Direct, stsClient direct.STSClient, c RouterConfig) (hosted.Pool, error) {
	prep, err := d.PreparedPoolInfo()
	if err != nil {
		return nil, err
	}
	if err := attestation.ValidatePCR0(c.PCR0); err != nil {
		return nil, err
	}
	if prep.IssuerHex != c.IssuerPublicKeyHex || prep.PCR0 != c.PCR0 ||
		prep.PolicySignerHex != c.PolicySignerHex || prep.DeliveryGatePubKeyHex != c.DeliveryGatePubKeyHex ||
		prep.BundleDigest != c.BundleDigest ||
		hostagent.ValidateSHA256(prep.EIFSHA256) != nil || prep.EIFS3Key != "direct/"+c.Run+"/images/pool-"+c.PCR0[:16]+".eif" {
		return nil, errors.New("prepared E2E image does not match pinned router pool")
	}
	tlsConfig, err := stream.TLS(c.CAFile, c.CertFile, c.KeyFile)
	if err != nil {
		return nil, err
	}
	addrs := make(map[string]netip.AddrPort)
	var ids []string
	for id, raw := range c.Hosts {
		addr, err := stream.Address(raw)
		if err != nil {
			return nil, err
		}
		for _, used := range addrs {
			if addr == used {
				return nil, errors.New("duplicate stream address")
			}
		}
		addrs[id] = addr
		ids = append(ids, id)
	}
	slices.Sort(ids)
	hosts, err := d.AttachPreparedHosts(ids)
	if err != nil {
		return nil, err
	}
	p := warmpool.DefaultConfig()
	p.GuestSpec.MemMiB = prep.MemSizeMiB
	p.GuestSpec.VCPUs = prep.VCPUCount
	p.Floor, p.MaxHosts = len(ids), len(ids)
	p.FixedHosts = true
	var inventory []warmpool.HostInfo
	slots := 0
	for _, id := range ids {
		h := hosts[id]
		capacity := &warmpool.HostCapacity{Slots: h.PCIESlots, MempoolMiB: h.MempoolMiB, VCPUs: h.CPUPoolTotal}
		n := capacity.EffectiveSlots(p.GuestSpec)
		if n < 1 {
			return nil, fmt.Errorf("host %q cannot admit a reader", id)
		}
		slots += n
		inventory = append(inventory, warmpool.HostInfo{HostID: id, State: "ready", Capacity: capacity})
	}
	if slots < 2 {
		return nil, errors.New("need spare capacity for reader replacement")
	}
	p.Provider = &fixedHosts{d: d, hosts: inventory}
	p.Boot = bootRemote(d, addrs, tlsConfig, c.RemoteSigner)
	pool, err := warmpool.New(p)
	if err != nil {
		return nil, err
	}
	identity, err := stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	if identity == nil || aws.ToString(identity.Account) != c.Account {
		return nil, errors.Join(hosted.ErrDenied, pool.Close())
	}
	_, err = pool.Maintain(ctx)
	if bootErr := pool.LastError(); err != nil || bootErr != nil || pool.Stats().ReadySpares == 0 {
		return nil, errors.Join(hosted.ErrCapacity, err, bootErr, pool.Close())
	}
	return pool, nil
}

// New warms readers on hosts from an existing Direct ledger.
func New(ctx context.Context, cfg aws.Config, c Config) (*Runtime, error) {
	if !filepath.IsAbs(c.StateDir) || len(c.Hosts) == 0 || len(c.Hosts) > direct.MaxHosts {
		return nil, errors.New("require absolute Direct state directory and prepared hosts")
	}
	d, err := direct.New(cfg, c.Run, c.Account, c.Bucket, c.Network, "", direct.WithStateDir(c.StateDir), direct.WithCPUOvercommit(c.CPUOvercommit))
	if err != nil {
		return nil, err
	}
	clients, err := attestation.NewAWSClients(cfg, nil)
	if err != nil {
		return nil, err
	}
	return openPool(ctx, d, clients, c)
}

func openPool(ctx context.Context, d *direct.Direct, clients attestation.AWSClients, c Config) (*Runtime, error) {
	prep, err := d.PreparedPoolInfo()
	if err != nil {
		return nil, err
	}
	seed, err := os.ReadFile(c.SignerFile)
	if err != nil {
		return nil, err
	}
	defer clear(seed)
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("expected raw Ed25519 seed")
	}
	signer := ed25519.NewKeyFromSeed(seed)
	if err := attestation.ValidatePCR0(c.PCR0); err != nil {
		return nil, err
	}
	if prep.IssuerHex != hex.EncodeToString(signer.Public().(ed25519.PublicKey)) || prep.PCR0 != c.PCR0 ||
		hostagent.ValidateSHA256(prep.EIFSHA256) != nil || prep.EIFS3Key != "direct/"+c.Run+"/images/pool-"+c.PCR0[:16]+".eif" {
		return nil, errors.New("prepared image does not match pinned pool")
	}
	rt, err := newRuntimeKeys(clients, c)
	if err != nil {
		return nil, err
	}
	tlsConfig, err := stream.TLS(c.CAFile, c.CertFile, c.KeyFile)
	if err != nil {
		return nil, err
	}
	addrs := make(map[string]netip.AddrPort)
	var ids []string
	for id, raw := range c.Hosts {
		addr, err := stream.Address(raw)
		if err != nil {
			return nil, err
		}
		for _, used := range addrs {
			if addr == used {
				return nil, errors.New("duplicate stream address")
			}
		}
		addrs[id] = addr
		ids = append(ids, id)
	}
	slices.Sort(ids)
	hosts, err := d.AttachPreparedHosts(ids)
	if err != nil {
		return nil, err
	}
	p := warmpool.DefaultConfig()
	p.GuestSpec.MemMiB = prep.MemSizeMiB
	p.GuestSpec.VCPUs = prep.VCPUCount
	p.Floor, p.MaxHosts = len(ids), len(ids)
	p.FixedHosts = true
	var inventory []warmpool.HostInfo
	slots := 0
	for _, id := range ids {
		h := hosts[id]
		capacity := &warmpool.HostCapacity{Slots: h.PCIESlots, MempoolMiB: h.MempoolMiB, VCPUs: h.CPUPoolTotal}
		n := capacity.EffectiveSlots(p.GuestSpec)
		if n < 1 {
			return nil, fmt.Errorf("host %q cannot admit a reader", id)
		}
		slots += n
		inventory = append(inventory, warmpool.HostInfo{HostID: id, State: "ready", Capacity: capacity})
	}
	if slots < 2 {
		return nil, errors.New("need spare capacity for reader replacement")
	}
	p.Provider = &fixedHosts{d: d, hosts: inventory}
	p.Boot = boot(d, addrs, tlsConfig, signer)
	pool, err := warmpool.New(p)
	if err != nil {
		return nil, err
	}
	identity, err := clients.STS.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return nil, err
	}
	if identity == nil || aws.ToString(identity.Account) != c.Account {
		return nil, hosted.ErrDenied
	}
	_, err = pool.Maintain(ctx)
	if bootErr := pool.LastError(); err != nil || bootErr != nil || pool.Stats().ReadySpares == 0 {
		return nil, errors.Join(hosted.ErrCapacity, err, bootErr, pool.Close())
	}
	rt.Pool = pool
	return rt, nil
}

func newRuntimeKeys(clients attestation.AWSClients, c Config) (*Runtime, error) {
	role, err := attestation.ValidateRoleARN(c.IssuerRoleARN)
	if err != nil || role.AccountID != c.Account || len(c.VaultKeys) == 0 {
		return nil, hosted.ErrDenied
	}
	rt := &Runtime{keys: make(map[string]*attestation.PooledVaultKey), registry: attestation.NewRecipientRegistry()}
	seen := make(map[string]bool)
	for vault, arn := range c.VaultKeys {
		if readerwire.ValidateLabel(vault) != nil || arn == "" || seen[arn] {
			return nil, hosted.ErrDenied
		}
		key, err := attestation.NewPooledVaultKey(attestation.PooledVaultKeyConfig{
			Clients: clients, Run: c.Run, Vault: vault, PCR0: c.PCR0, RoleARN: c.IssuerRoleARN, KeyARN: arn,
		})
		if err != nil {
			return nil, err
		}
		rt.keys[vault] = key
		seen[arn] = true
	}
	return rt, nil
}

func (r *Runtime) Envelopes(ctx context.Context, a *hosted.Assignment, dek [32]byte) error {
	defer clear(dek[:])
	if a == nil {
		return hosted.ErrDenied
	}
	a.Attest, a.Wrap = nil, nil
	key := r.keys[a.Vault]
	if key == nil || a.Run != key.Run() || a.Generation < 1 || readerwire.ValidateLabel(a.Revision) != nil || readerwire.ValidateLabel(a.Lease) != nil {
		return hosted.ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	wrapped, err := key.EncryptRevisionDEK(ctx, a.Revision, dek[:])
	if err != nil {
		return err
	}
	issuer, err := attestation.NewPooledRevisionIssuer(key, a.Revision, wrapped, &attestation.IssuerOptions{Registry: r.registry})
	if err != nil {
		return err
	}
	a.Attest, a.Wrap = issuer.Attest, issuer.Wrap
	return nil
}
