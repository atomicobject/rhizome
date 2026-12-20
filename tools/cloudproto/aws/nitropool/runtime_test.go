package nitropool

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/hostagent"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool/internal/stream"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controller"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

const (
	run    = "rzm-ab0123456789"
	host   = "i-0123456789abcdef0"
	region = "us-east-1"
	arn    = "arn:aws:kms:us-east-1:123456789012:key/01234567-89ab-cdef-0123-456789abcdef"
)

func config() Config {
	return Config{Run: run, Account: "123456789012", Bucket: "offline-bucket", PCR0: strings.Repeat("ab", 48),
		IssuerRoleARN: "arn:aws:iam::123456789012:role/issuer", VaultKeys: map[string]string{"a": arn},
		Network: map[string]string{"VpcId": "vpc-x", "TaskSubnet": "subnet-x", "HostSubnet": "subnet-y", "SecurityGroup": "sg-x"}}
}

type encryptOnly struct {
	attestation.KMSAPI
	calls int
	err   error
}

func (k *encryptOnly) Encrypt(_ context.Context, in *kms.EncryptInput, _ ...func(*kms.Options)) (*kms.EncryptOutput, error) {
	k.calls++
	if aws.ToString(in.KeyId) != arn || !maps.Equal(in.EncryptionContext, map[string]string{"run": run, "vault": "a", "revision": "rev-1"}) || len(in.Plaintext) != 32 || in.Plaintext[0] != 42 {
		return nil, errors.New("wrong key or binding")
	}
	return &kms.EncryptOutput{CiphertextBlob: []byte("wrapped")}, k.err
}

func TestControllerEnvelopes(t *testing.T) {
	t.Parallel()
	k := &encryptOnly{}
	clients := attestation.AWSClients{Region: region, STS: identity{}, KMS: k}
	c := config()
	rt, err := newRuntimeKeys(clients, c)
	if err != nil {
		t.Fatal(err)
	}
	var issue controller.Envelopes = rt.Envelopes
	ctx := t.Context()
	a := hosted.Assignment{Run: run, Vault: "a", Revision: "rev-1", Lease: "lease", Generation: 1}
	dek := [32]byte{42}
	if err := issue(ctx, &a, dek); err != nil {
		t.Fatal(err)
	}
	if err := a.Attest(ctx, make([]byte, 32), []byte("forged"), nil); err == nil {
		t.Fatal("accepted fake attestation")
	}
	for _, challenge := range [][]byte{make([]byte, 32), nil} {
		if env, err := a.Wrap(ctx, []byte("forged"), challenge); err == nil || env != nil {
			t.Fatal("released without attestation")
		}
	}
	for _, mutate := range []func(*hosted.Assignment){
		func(a *hosted.Assignment) { a.Run = "rzm-000000000000" },
		func(a *hosted.Assignment) { a.Vault = "b" },
		func(a *hosted.Assignment) { a.Revision = ".." },
		func(a *hosted.Assignment) { a.Generation = 0 },
	} {
		b := a
		mutate(&b)
		if err := issue(ctx, &b, dek); err == nil || b.Attest != nil || b.Wrap != nil {
			t.Fatal("retained issuer for invalid assignment")
		}
	}
	if k.calls != 1 {
		t.Fatal("unexpected KMS activity")
	}
	k.err = errors.New("denied")
	if err := issue(ctx, &a, dek); !errors.Is(err, k.err) || a.Wrap != nil || a.Attest != nil {
		t.Fatal("failed open on KMS error")
	}
	c.VaultKeys["b"] = arn
	if _, err := newRuntimeKeys(clients, c); err == nil {
		t.Fatal("shared vault key")
	}
}

type identity struct{ attestation.STSAPI }

func (identity) GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{Account: aws.String("123456789012")}, nil
}

type inventory struct{ direct.EC2Client }

func (inventory) DescribeInstances(context.Context, *ec2.DescribeInstancesInput, ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	i := ec2types.Instance{InstanceId: aws.String(host), VpcId: aws.String("vpc-x"), SubnetId: aws.String("subnet-y"), State: &ec2types.InstanceState{Name: "running"},
		Tags: []ec2types.Tag{{Key: aws.String("RunId"), Value: aws.String(run)}, {Key: aws.String("RhizomeComponent"), Value: aws.String("direct-host")}}}
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{i}}}}, nil
}

type commands struct {
	direct.SSMClient
	invocationError error
	starts, stops   int
	handle          string
}

func (s *commands) SendCommand(_ context.Context, in *ssm.SendCommandInput, _ ...func(*ssm.Options)) (*ssm.SendCommandOutput, error) {
	cmd := in.Parameters["commands"][0]
	if len(in.InstanceIds) != 1 || in.InstanceIds[0] != host {
		return nil, errors.New("unexpected host")
	}
	switch {
	case strings.Contains(cmd, " start-pooled "):
		s.starts++
	case strings.Contains(cmd, " stop "):
		s.stops++
	default:
		return nil, errors.New("unexpected command")
	}
	s.handle = strings.Fields(cmd)[3]
	return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String("id")}}, nil
}
func (s *commands) GetCommandInvocation(context.Context, *ssm.GetCommandInvocationInput, ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error) {
	if s.invocationError != nil {
		return nil, s.invocationError
	}
	return &ssm.GetCommandInvocationOutput{Status: "Success", StandardOutputContent: aws.String(fmt.Sprintf(`{"ok":true,"handle":%q}`, s.handle))}, nil
}

func offlineDirect(t *testing.T, c Config, s *commands) *direct.Direct {
	t.Helper()
	d, err := direct.New(aws.Config{Region: region}, run, c.Account, c.Bucket, c.Network, "", direct.WithStateDir(c.StateDir), direct.WithClients(nil, nil, inventory{}, s, nil))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func write(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func fixture(t *testing.T) (Config, *tls.Config) {
	t.Helper()
	c := config()
	c.StateDir = t.TempDir()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c.SignerFile = write(t, c.StateDir, "seed", key.Seed())
	l := direct.Ledger{Run: c.Run, Bucket: c.Bucket, Region: region, StackName: run + "-direct", Created: true, LaunchTemplateID: "lt-abc",
		HostRuntime: map[string]direct.HostRuntimeInfo{host: {InstanceID: host, MempoolMiB: 4096, CPUPoolTotal: 2, PCIESlots: 2}},
		PreparedPool: &direct.PreparedPoolRecord{IssuerHex: hex.EncodeToString(pub), PCR0: c.PCR0, EIFSHA256: strings.Repeat("cd", 32),
			MatchedFlags: eif.SandboxBaseMatchedFlags, EIFS3Key: "direct/" + run + "/images/pool-" + c.PCR0[:16] + ".eif", MemSizeMiB: 1024, VCPUCount: 1}}
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	write(t, c.StateDir, run+"-direct-state.json", raw)
	pub, key, err = ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	c.CertFile = write(t, c.StateDir, "cert.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	c.KeyFile = write(t, c.StateDir, "key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk}))
	c.CAFile = c.CertFile
	cfg, err := stream.TLS(c.CAFile, c.CertFile, c.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	return c, cfg
}

func TestPreparedPool(t *testing.T) {
	t.Parallel()
	for _, valid := range []bool{true, false} {
		t.Run(fmt.Sprintf("validHello=%t", valid), func(t *testing.T) {
			c, cfg := fixture(t)
			ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			c.Hosts = map[string]string{host: ln.Addr().String()}
			fp := strings.Repeat("ef", 32)
			hello := fmt.Sprintf(`{"v":2,"ok":%t,"op":"hello","fingerprint":%q,"challenge":%q}`, valid, fp, strings.Repeat("01", 32))
			frame, err := readerclient.EncodeFrame([]byte(hello), 1024)
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					go func() {
						defer conn.Close()
						conn.SetDeadline(time.Now().Add(5 * time.Second))
						line, err := hostagent.RecvLineBounded(conn, 98)
						if err != nil || !strings.HasPrefix(string(line), run+"-p-") {
							return
						}
						conn.Write(frame)
						io.Copy(io.Discard, conn)
					}()
				}
			}()
			s := &commands{}
			d := offlineDirect(t, c, s)
			clients := attestation.AWSClients{Region: region, STS: identity{}, KMS: &encryptOnly{}}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			rt, err := openPool(ctx, d, clients, c)
			if !valid {
				if !errors.Is(err, hosted.ErrCapacity) || s.starts != 1 || s.stops != 1 {
					t.Fatalf("bad hello cleanup %+v %v", s, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.starts != 2 {
				t.Fatalf("expected two warm guests, got %d", s.starts)
			}
			claim, err := rt.Pool.Acquire(ctx, "a", false)
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := claim.Guest().Recipient(); got != fp || claim.HostID() != host {
				t.Fatal("wrong guest")
			}
			if err := claim.Release(); err != nil {
				t.Fatal(err)
			}
			if err := rt.Pool.Close(); err != nil {
				t.Fatal(err)
			}
			if s.starts != s.stops {
				t.Fatalf("leaked sandbox %+v", s)
			}
		})
	}
}

func TestRejectsUnpinnedImageBeforeAWS(t *testing.T) {
	t.Parallel()
	c, _ := fixture(t)
	c.PCR0 = strings.Repeat("ee", 48)
	c.Hosts = map[string]string{host: "127.0.0.1:9000"}
	if _, err := New(t.Context(), aws.Config{Region: region}, c); err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatalf("wrong pin accepted: %v", err)
	}
}

func TestFixedInventoryRefusesImplicitOrUnknownHost(t *testing.T) {
	t.Parallel()
	c, _ := fixture(t)
	s := &commands{}
	d := offlineDirect(t, c, s)
	if _, err := d.AttachPreparedHosts([]string{host}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "i-00000000000000000"} {
		if _, err := d.StartPooled(t.Context(), id); !errors.Is(err, direct.ErrInvalid) {
			t.Fatalf("unexpected start on %q: %v", id, err)
		}
	}
	if s.starts != 0 {
		t.Fatal("sent command outside inventory")
	}
}

func TestUnconfirmedStartBlocksReuseAfterRestart(t *testing.T) {
	t.Parallel()
	c, _ := fixture(t)
	s := &commands{invocationError: errors.New("lost SSM result")}
	d := offlineDirect(t, c, s)
	if _, err := d.AttachPreparedHosts([]string{host}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.StartPooled(t.Context(), host); !errors.Is(err, s.invocationError) {
		t.Fatalf("expected failed start, got %v", err)
	}
	reopened := offlineDirect(t, c, s)
	if _, err := reopened.AttachPreparedHosts([]string{host}); err == nil {
		t.Fatal("reused uncertain capacity")
	}
}

func TestStreamRequiresControllerCertificate(t *testing.T) {
	t.Parallel()
	_, cfg := fixture(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	rejected := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			rejected <- err
			return
		}
		defer conn.Close()
		rejected <- conn.(*tls.Conn).HandshakeContext(ctx)
	}()
	client := cfg.Clone()
	client.Certificates = nil
	addr, err := stream.Address(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := stream.Dial(ctx, client, addr, run+"-p-0123456789ab")
	if conn != nil {
		defer conn.Close()
	}
	select {
	case err := <-rejected:
		if err == nil {
			t.Fatal("server accepted unauthenticated client")
		}
	case <-ctx.Done():
		t.Fatal("handshake timed out")
	}
}
