package nitropool

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/hostagent"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/warmpool"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

const (
	hostA      = "i-0123456789abcdef1"
	hostB      = "i-0123456789abcdef2"
	unapproved = "i-0123456789abcdef9"
)

type multiInventory struct {
	direct.EC2Client
	mu             sync.Mutex
	instances      map[string]ec2types.Instance
	describeCalls  int
	runCalls       int
	terminateCalls int
	describeHook   func(call int, instances map[string]ec2types.Instance) error
}

func newMultiInventory(ids ...string) *multiInventory {
	insts := make(map[string]ec2types.Instance, len(ids))
	for _, id := range ids {
		insts[id] = makeEC2Host(id, ec2types.InstanceStateNameRunning)
	}
	return &multiInventory{instances: insts}
}

func makeEC2Host(id string, state ec2types.InstanceStateName) ec2types.Instance {
	return ec2types.Instance{
		InstanceId: aws.String(id),
		VpcId:      aws.String("vpc-x"),
		SubnetId:   aws.String("subnet-y"),
		State:      &ec2types.InstanceState{Name: state},
		Tags: []ec2types.Tag{
			{Key: aws.String("RunId"), Value: aws.String(run)},
			{Key: aws.String("RhizomeComponent"), Value: aws.String("direct-host")},
		},
	}
}

func (m *multiInventory) setState(id string, state ec2types.InstanceStateName) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inst, ok := m.instances[id]
	if !ok {
		inst = makeEC2Host(id, state)
	} else {
		inst.State = &ec2types.InstanceState{Name: state}
	}
	m.instances[id] = inst
}

func (m *multiInventory) DescribeInstances(_ context.Context, _ *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	m.mu.Lock()
	m.describeCalls++
	call := m.describeCalls
	hook := m.describeHook
	m.mu.Unlock()

	if hook != nil {
		m.mu.Lock()
		err := hook(call, m.instances)
		m.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ec2types.Instance, 0, len(m.instances))
	for _, inst := range m.instances {
		out = append(out, inst)
	}
	return &ec2.DescribeInstancesOutput{
		Reservations: []ec2types.Reservation{{Instances: out}},
	}, nil
}

func (m *multiInventory) RunInstances(context.Context, *ec2.RunInstancesInput, ...func(*ec2.Options)) (*ec2.RunInstancesOutput, error) {
	m.mu.Lock()
	m.runCalls++
	m.mu.Unlock()
	return nil, errors.New("RunInstances forbidden in fixed inventory")
}

func (m *multiInventory) TerminateInstances(context.Context, *ec2.TerminateInstancesInput, ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error) {
	m.mu.Lock()
	m.terminateCalls++
	m.mu.Unlock()
	return nil, errors.New("TerminateInstances forbidden in fixed inventory")
}

type multiCommands struct {
	direct.SSMClient
	mu            sync.Mutex
	allowed       map[string]bool
	seq           int
	startsByHost  map[string]int
	stopsByHost   map[string]int
	cmdByID       map[string]*ssm.GetCommandInvocationOutput
	customStartFn func(ctx context.Context, hostID, cmd string) (*ssm.GetCommandInvocationOutput, error)
}

func newMultiCommands(allowed ...string) *multiCommands {
	m := &multiCommands{
		allowed:      make(map[string]bool, len(allowed)),
		startsByHost: make(map[string]int),
		stopsByHost:  make(map[string]int),
		cmdByID:      make(map[string]*ssm.GetCommandInvocationOutput),
	}
	for _, id := range allowed {
		m.allowed[id] = true
	}
	return m
}

func (s *multiCommands) SendCommand(ctx context.Context, in *ssm.SendCommandInput, _ ...func(*ssm.Options)) (*ssm.SendCommandOutput, error) {
	cmd := in.Parameters["commands"][0]
	if len(in.InstanceIds) != 1 {
		return nil, errors.New("expected single target host")
	}
	hid := in.InstanceIds[0]
	s.mu.Lock()
	if !s.allowed[hid] {
		s.mu.Unlock()
		return nil, fmt.Errorf("unexpected SSM target host %q", hid)
	}
	s.seq++
	cmdID := fmt.Sprintf("cmd-%d", s.seq)
	custom := s.customStartFn
	handle := strings.Fields(cmd)[3]
	switch {
	case strings.Contains(cmd, " start-pooled "):
		s.startsByHost[hid]++
		if custom != nil {
			s.mu.Unlock()
			out, err := custom(ctx, hid, cmd)
			if err != nil {
				return nil, err
			}
			s.mu.Lock()
			s.cmdByID[cmdID] = out
			s.mu.Unlock()
			return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String(cmdID)}}, nil
		}
	case strings.Contains(cmd, " stop "):
		s.stopsByHost[hid]++
	default:
		s.mu.Unlock()
		return nil, errors.New("unexpected command")
	}
	s.cmdByID[cmdID] = &ssm.GetCommandInvocationOutput{
		Status:                ssmtypes.CommandInvocationStatusSuccess,
		StandardOutputContent: aws.String(fmt.Sprintf(`{"ok":true,"handle":%q}`, handle)),
	}
	s.mu.Unlock()
	return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String(cmdID)}}, nil
}

func (s *multiCommands) GetCommandInvocation(_ context.Context, in *ssm.GetCommandInvocationInput, _ ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.cmdByID[aws.ToString(in.CommandId)]
	if out == nil {
		return nil, errors.New("unknown command id")
	}
	return out, nil
}

func startFakeGuestStream(t *testing.T, cfg *tls.Config, fp string) (string, func()) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	hello := fmt.Sprintf(`{"v":2,"ok":true,"op":"hello","fingerprint":%q,"challenge":%q}`, fp, strings.Repeat("01", 32))
	frame, err := readerclient.EncodeFrame([]byte(hello), 1024)
	if err != nil {
		_ = ln.Close()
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
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				line, err := hostagent.RecvLineBounded(conn, 98)
				if err != nil || !strings.HasPrefix(string(line), run+"-p-") {
					return
				}
				_, _ = conn.Write(frame)
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func multiHostFixture(t *testing.T, slotsByHost map[string]int) (Config, *tls.Config) {
	t.Helper()
	c, cfg := fixture(t)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c.SignerFile = write(t, c.StateDir, "seed", key.Seed())
	runtimeMap := make(map[string]direct.HostRuntimeInfo, len(slotsByHost))
	for id, slots := range slotsByHost {
		runtimeMap[id] = direct.HostRuntimeInfo{
			InstanceID:   id,
			MempoolMiB:   4096 * slots,
			CPUPoolTotal: slots,
			PCIESlots:    slots,
		}
	}
	l := direct.Ledger{
		Run:              c.Run,
		Bucket:           c.Bucket,
		Region:           region,
		StackName:        run + "-direct",
		Created:          true,
		LaunchTemplateID: "lt-abc",
		HostRuntime:      runtimeMap,
		PreparedPool: &direct.PreparedPoolRecord{
			IssuerHex:    hex.EncodeToString(pub),
			PCR0:         c.PCR0,
			EIFSHA256:    strings.Repeat("cd", 32),
			MatchedFlags: eif.SandboxBaseMatchedFlags,
			EIFS3Key:     "direct/" + run + "/images/pool-" + c.PCR0[:16] + ".eif",
			MemSizeMiB:   1024,
			VCPUCount:    1,
		},
	}
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	write(t, c.StateDir, run+"-direct-state.json", raw)
	return c, cfg
}

func offlineDirectWith(t *testing.T, c Config, ec2Client direct.EC2Client, ssmClient direct.SSMClient) *direct.Direct {
	t.Helper()
	d, err := direct.New(
		aws.Config{Region: region}, run, c.Account, c.Bucket, c.Network, "",
		direct.WithStateDir(c.StateDir),
		direct.WithPollInterval(time.Millisecond),
		direct.WithClients(nil, nil, ec2Client, ssmClient, nil),
	)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestWarmSpareHostLossRecoversOnSurvivorAndPreservesHeadroomAndOwnership(t *testing.T) {
	t.Parallel()
	c, cfg := multiHostFixture(t, map[string]int{hostA: 2, hostB: 2})
	addrA, closeA := startFakeGuestStream(t, cfg, strings.Repeat("aa", 32))
	defer closeA()
	addrB, closeB := startFakeGuestStream(t, cfg, strings.Repeat("bb", 32))
	defer closeB()
	c.Hosts = map[string]string{hostA: addrA, hostB: addrB}

	inv := newMultiInventory(hostA, hostB)
	cmds := newMultiCommands(hostA, hostB)
	d := offlineDirectWith(t, c, inv, cmds)
	clients := attestation.AWSClients{Region: region, STS: identity{}, KMS: &encryptOnly{}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	rt, err := openPool(ctx, d, clients, c)
	if err != nil {
		t.Fatalf("openPool failed: %v", err)
	}
	defer func() { _ = rt.Pool.Close() }()

	// Acquire claim c1 on preferred hostA; one warm spare remains on hostA.
	c1, err := rt.Pool.Acquire(ctx, "a", false)
	if err != nil {
		t.Fatalf("Acquire a: %v", err)
	}
	if c1.HostID() != hostA {
		t.Fatalf("expected preferred host %s, got %s", hostA, c1.HostID())
	}

	// Kill hostA (terminated) and add an unapproved running hostC in EC2.
	// Do NOT call Maintain before Acquire — Acquire must reconcile before handing out warm spares.
	inv.setState(hostA, ec2types.InstanceStateNameTerminated)
	inv.setState(unapproved, ec2types.InstanceStateNameRunning)

	c2, err := rt.Pool.Acquire(ctx, "b", false)
	if err != nil {
		t.Fatalf("Acquire on survivor failed: %v", err)
	}
	if c2.HostID() != hostB {
		t.Fatalf("expected survivor %s (not dead %s or unapproved %s), got %s", hostB, hostA, unapproved, c2.HostID())
	}
	// Ownership of claim on dead hostA must be invalidated without committing.
	if c1.Healthy() {
		t.Fatal("claim on terminated hostA stayed healthy")
	}
	committed := false
	if err := c1.Activate(func() error { committed = true; return nil }); !errors.Is(err, warmpool.ErrHostUnavailable) || committed {
		t.Fatalf("Activate on lost host claim must fail closed: err=%v committed=%v", err, committed)
	}
	_ = c1.Release()

	// Replacement headroom on surviving 2-slot hostB must be preserved: normal acquire cannot take last slot.
	shortCtx, shortCancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer shortCancel()
	if _, err := rt.Pool.Acquire(shortCtx, "c", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected normal acquire blocked on headroom slot, got %v", err)
	}
	// Replacement acquire succeeds on hostB's reserved headroom slot.
	c2Repl, err := rt.Pool.Acquire(ctx, "b", true)
	if err != nil || c2Repl.HostID() != hostB {
		t.Fatalf("expected replacement acquire on survivor %s, got claim=%v err=%v", hostB, c2Repl, err)
	}
	_ = c2.Release()
	_ = c2Repl.Release()

	inv.mu.Lock()
	runs, terms := inv.runCalls, inv.terminateCalls
	inv.mu.Unlock()
	if runs != 0 || terms != 0 {
		t.Fatalf("fixed inventory must never launch or terminate EC2 instances: runs=%d terms=%d", runs, terms)
	}
	cmds.mu.Lock()
	unapprovedStarts := cmds.startsByHost[unapproved]
	cmds.mu.Unlock()
	if unapprovedStarts != 0 {
		t.Fatalf("sent SSM start to unapproved host %s", unapproved)
	}
}

func TestColdAcquireRecoversOnSurvivorWhenPreferredHostDies(t *testing.T) {
	t.Parallel()
	clients := attestation.AWSClients{Region: region, STS: identity{}, KMS: &encryptOnly{}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	// 1. Preferred hostA dies before Acquire: dead spares on hostA are detached and cold acquire recovers on hostB.
	cCold, cfgCold := multiHostFixture(t, map[string]int{hostA: 2, hostB: 2})
	addrA2, closeA2 := startFakeGuestStream(t, cfgCold, strings.Repeat("aa", 32))
	defer closeA2()
	addrB2, closeB2 := startFakeGuestStream(t, cfgCold, strings.Repeat("bb", 32))
	defer closeB2()
	cCold.Hosts = map[string]string{hostA: addrA2, hostB: addrB2}

	inv2 := newMultiInventory(hostA, hostB)
	cmds2 := newMultiCommands(hostA, hostB)
	d2 := offlineDirectWith(t, cCold, inv2, cmds2)
	rt2, err := openPool(ctx, d2, clients, cCold)
	if err != nil {
		t.Fatalf("openPool: %v", err)
	}
	defer func() { _ = rt2.Pool.Close() }()

	inv2.setState(hostA, ec2types.InstanceStateNameStopped)
	beforeCold := rt2.Pool.(*warmpool.Pool).Stats().ColdBoots
	coldClaim, err := rt2.Pool.Acquire(ctx, "cold-vault", false)
	if err != nil {
		t.Fatalf("cold Acquire failed to recover on survivor: %v", err)
	}
	defer func() { _ = coldClaim.Release() }()
	if coldClaim.HostID() != hostB {
		t.Fatalf("expected cold acquire on survivor %s, got %s", hostB, coldClaim.HostID())
	}
	if rt2.Pool.(*warmpool.Pool).Stats().ColdBoots != beforeCold+1 {
		t.Fatalf("expected cold boot on survivor, stats=%+v", rt2.Pool.(*warmpool.Pool).Stats())
	}

	// 2. Mid-acquire race: hostA appears running at pre-admission reconcile, then dies before StartPooled(hostA).
	// StartPooled returns ErrHostUnavailable -> boot signals warmpool.ErrHostUnavailable -> same Acquire recovers on hostB.
	cRace, cfgRace := multiHostFixture(t, map[string]int{hostA: 2, hostB: 2})
	addrA3, closeA3 := startFakeGuestStream(t, cfgRace, strings.Repeat("aa", 32))
	defer closeA3()
	addrB3, closeB3 := startFakeGuestStream(t, cfgRace, strings.Repeat("bb", 32))
	defer closeB3()
	cRace.Hosts = map[string]string{hostA: addrA3, hostB: addrB3}
	inv3 := newMultiInventory(hostA, hostB)
	cmds3 := newMultiCommands(hostA, hostB)
	d3 := offlineDirectWith(t, cRace, inv3, cmds3)
	hosts3, err := d3.AttachPreparedHosts([]string{hostA, hostB})
	if err != nil {
		t.Fatal(err)
	}
	prep3, err := d3.PreparedPoolInfo()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := os.ReadFile(cRace.SignerFile)
	if err != nil {
		t.Fatal(err)
	}
	signer := ed25519.NewKeyFromSeed(seed)
	pCfg := warmpool.DefaultConfig()
	pCfg.GuestSpec.MemMiB = prep3.MemSizeMiB
	pCfg.GuestSpec.VCPUs = prep3.VCPUCount
	pCfg.Floor, pCfg.MaxHosts = 2, 2
	pCfg.TargetSpares = 0
	pCfg.Background = false
	pCfg.FixedHosts = true
	pCfg.Provider = &fixedHosts{
		d: d3,
		hosts: []warmpool.HostInfo{
			{HostID: hostA, State: "ready", Capacity: &warmpool.HostCapacity{Slots: hosts3[hostA].PCIESlots, MempoolMiB: hosts3[hostA].MempoolMiB, VCPUs: hosts3[hostA].CPUPoolTotal}},
			{HostID: hostB, State: "ready", Capacity: &warmpool.HostCapacity{Slots: hosts3[hostB].PCIESlots, MempoolMiB: hosts3[hostB].MempoolMiB, VCPUs: hosts3[hostB].CPUPoolTotal}},
		},
	}
	addrs3 := map[string]netip.AddrPort{
		hostA: mustAddrPort(t, addrA3),
		hostB: mustAddrPort(t, addrB3),
	}
	pCfg.Boot = boot(d3, addrs3, cfgRace, signer)
	racePool, err := warmpool.New(pCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = racePool.Close() }()
	if _, err := racePool.Maintain(ctx); err != nil {
		t.Fatal(err)
	}

	var raceCalls atomic.Int32
	inv3.mu.Lock()
	inv3.describeHook = func(_ int, insts map[string]ec2types.Instance) error {
		if raceCalls.Add(1) == 2 {
			inst := insts[hostA]
			inst.State = &ec2types.InstanceState{Name: ec2types.InstanceStateNameStopped}
			insts[hostA] = inst
		}
		return nil
	}
	inv3.mu.Unlock()

	raceClaim, err := racePool.Acquire(ctx, "race-vault", false)
	if err != nil {
		t.Fatalf("mid-acquire cold boot failed to fail over to survivor: %v", err)
	}
	defer func() { _ = raceClaim.Release() }()
	if raceClaim.HostID() != hostB {
		t.Fatalf("expected failover to survivor %s, got %s", hostB, raceClaim.HostID())
	}
	cmds3.mu.Lock()
	startsOnDeadA := cmds3.startsByHost[hostA]
	startsOnB := cmds3.startsByHost[hostB]
	cmds3.mu.Unlock()
	if startsOnDeadA != 0 || startsOnB != 1 {
		t.Fatalf("expected 0 SSM starts on dead hostA and 1 on survivor hostB, got A=%d B=%d", startsOnDeadA, startsOnB)
	}
}

func TestStartupSucceedsWhenPreferredHostAlreadyDeadAndNeverFallsBackToUnapproved(t *testing.T) {
	t.Parallel()
	c, cfg := multiHostFixture(t, map[string]int{hostA: 2, hostB: 2})
	addrA, closeA := startFakeGuestStream(t, cfg, strings.Repeat("aa", 32))
	defer closeA()
	addrB, closeB := startFakeGuestStream(t, cfg, strings.Repeat("bb", 32))
	defer closeB()
	c.Hosts = map[string]string{hostA: addrA, hostB: addrB}

	inv := newMultiInventory(hostA, hostB)
	inv.setState(hostA, ec2types.InstanceStateNameTerminated)
	inv.setState(unapproved, ec2types.InstanceStateNameRunning)
	cmds := newMultiCommands(hostA, hostB)
	d := offlineDirectWith(t, c, inv, cmds)
	clients := attestation.AWSClients{Region: region, STS: identity{}, KMS: &encryptOnly{}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	rt, err := openPool(ctx, d, clients, c)
	if err != nil {
		t.Fatalf("openPool should succeed on surviving peer hostB: %v", err)
	}
	defer rt.Pool.Close()

	claim, err := rt.Pool.Acquire(ctx, "a", false)
	if err != nil || claim.HostID() != hostB {
		t.Fatalf("expected claim on surviving peer %s, got claim=%v err=%v", hostB, claim, err)
	}
	_ = claim.Release()

	// Re-open the actual ledger after failover, without reseeding host capacity.
	if err := rt.Pool.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := offlineDirectWith(t, c, inv, cmds)
	rt, err = openPool(ctx, reopened, clients, c)
	if err != nil {
		t.Fatalf("restart on surviving host: %v", err)
	}
	defer rt.Pool.Close()
	claim, err = rt.Pool.Acquire(ctx, "reopened", false)
	if err != nil || claim.HostID() != hostB {
		t.Fatal("restart failed to retain survivor", err)
	}
	_ = claim.Release()

	// Kill surviving hostB too while unapproved hostC stays running: must fail closed with ErrCapacity.
	inv.setState(hostB, ec2types.InstanceStateNameTerminated)
	if _, err := rt.Pool.Acquire(ctx, "b", false); !errors.Is(err, hosted.ErrCapacity) {
		t.Fatalf("expected hosted.ErrCapacity when all approved hosts dead, got %v", err)
	}

	cmds.mu.Lock()
	aStarts, bStarts, cStarts := cmds.startsByHost[hostA], cmds.startsByHost[hostB], cmds.startsByHost[unapproved]
	cmds.mu.Unlock()
	if aStarts != 0 || bStarts == 0 || cStarts != 0 {
		t.Fatalf("unexpected SSM start distribution: hostA=%d hostB=%d unapproved=%d", aStarts, bStarts, cStarts)
	}
	inv.mu.Lock()
	runs, terms := inv.runCalls, inv.terminateCalls
	inv.mu.Unlock()
	if runs != 0 || terms != 0 {
		t.Fatalf("unexpected EC2 lifecycle calls: runs=%d terms=%d", runs, terms)
	}
}

func TestReconcileAvoidsExcessiveAPICalls(t *testing.T) {
	t.Parallel()
	// Two 1-slot hosts: openPool warms 1 spare on each (0 free slots remain),
	// so concurrent acquires hit warm spares without triggering background spare boots.
	c, cfg := multiHostFixture(t, map[string]int{hostA: 1, hostB: 1})
	addrA, closeA := startFakeGuestStream(t, cfg, strings.Repeat("aa", 32))
	defer closeA()
	addrB, closeB := startFakeGuestStream(t, cfg, strings.Repeat("bb", 32))
	defer closeB()
	c.Hosts = map[string]string{hostA: addrA, hostB: addrB}

	inv := newMultiInventory(hostA, hostB)
	cmds := newMultiCommands(hostA, hostB)
	d := offlineDirectWith(t, c, inv, cmds)
	clients := attestation.AWSClients{Region: region, STS: identity{}, KMS: &encryptOnly{}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	rt, err := openPool(ctx, d, clients, c)
	if err != nil {
		t.Fatalf("openPool failed: %v", err)
	}
	defer func() { _ = rt.Pool.Close() }()

	// Start the second admission after the first request has reached EC2.
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	inv.mu.Lock()
	beforeDesc := inv.describeCalls
	inv.describeHook = func(int, map[string]ec2types.Instance) error {
		once.Do(func() {
			close(entered)
			<-release
		})
		return nil
	}
	inv.mu.Unlock()
	cmds.mu.Lock()
	beforeStarts := cmds.startsByHost[hostA] + cmds.startsByHost[hostB]
	cmds.mu.Unlock()

	var wg sync.WaitGroup
	claims := make([]hosted.Claim, 2)
	errs := make([]error, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		claims[0], errs[0] = rt.Pool.Acquire(ctx, "v1", true)
	}()
	<-entered
	wg.Add(1)
	go func() {
		defer wg.Done()
		claims[1], errs[1] = rt.Pool.Acquire(ctx, "v2", true)
	}()
	time.Sleep(25 * time.Millisecond)
	close(release)
	wg.Wait()

	inv.mu.Lock()
	inv.describeHook = nil
	descDelta := inv.describeCalls - beforeDesc
	inv.mu.Unlock()
	cmds.mu.Lock()
	startDelta := (cmds.startsByHost[hostA] + cmds.startsByHost[hostB]) - beforeStarts
	cmds.mu.Unlock()
	if descDelta != 2 || startDelta != 0 {
		t.Fatalf("expected a fresh DescribeInstances per staggered admission and 0 SSM starts, got desc=%d starts=%d", descDelta, startDelta)
	}
	for i, cl := range claims {
		if errs[i] != nil {
			t.Fatalf("acquire %d failed: %v", i, errs[i])
		}
		// Steady-state inspection of claim/guest makes zero EC2 API calls.
		_, _ = cl.Guest().Recipient()
		_ = cl.Healthy()
	}
	inv.mu.Lock()
	afterReadDesc := inv.describeCalls
	inv.mu.Unlock()
	if afterReadDesc != beforeDesc+descDelta {
		t.Fatalf("steady-state claim/guest reads must not make EC2 calls: before=%d after=%d", beforeDesc+descDelta, afterReadDesc)
	}
	for _, cl := range claims {
		_ = cl.Release()
	}
}

func TestConfirmedPreBootVsAmbiguousStartAcrossRestart(t *testing.T) {
	t.Parallel()
	c, _ := fixture(t)
	tmp := t.TempDir()
	hostCfg := filepath.Join(tmp, "host-config.json")
	if err := os.WriteFile(hostCfg, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Confirmed pre-boot failure through real hostagent.RunCLI -> SSM Failed (rc=1) releases slot across restart.
	msg := "mempool not ready"
	preBootRT := &hostagent.Runtime{
		RunDir:   filepath.Join(tmp, "run-pre"),
		StateDir: filepath.Join(tmp, "state-pre"),
		PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
			return hostagent.PreflightReport{OK: false, Error: &msg}
		},
	}
	cmdsPre := newMultiCommands(host)
	cmdsPre.customStartFn = func(ctx context.Context, _ string, cmd string) (*ssm.GetCommandInvocationOutput, error) {
		fields := strings.Fields(cmd)
		args := []string{fields[1], "--host-config", hostCfg}
		for _, tok := range fields[2:] {
			args = append(args, strings.Trim(tok, "'\""))
		}
		var out bytes.Buffer
		rc := hostagent.RunCLI(ctx, preBootRT, args, &out)
		return &ssm.GetCommandInvocationOutput{
			Status:                ssmtypes.CommandInvocationStatusFailed,
			ResponseCode:          int32(rc),
			StandardOutputContent: aws.String(out.String()),
		}, nil
	}
	dPre := offlineDirectWith(t, c, inventory{}, cmdsPre)
	if _, err := dPre.AttachPreparedHosts([]string{host}); err != nil {
		t.Fatal(err)
	}
	if _, err := dPre.StartPooled(t.Context(), host); !errors.Is(err, direct.ErrDirect) {
		t.Fatalf("expected direct error on confirmed pre-boot failure, got %v", err)
	}
	reopenedAfterConfirmed := offlineDirectWith(t, c, inventory{}, newMultiCommands(host))
	if _, err := reopenedAfterConfirmed.AttachPreparedHosts([]string{host}); err != nil {
		t.Fatalf("expected restart AttachPreparedHosts to succeed after confirmed pre-boot failure, got %v", err)
	}

	// 2. Ambiguous failure (malformed stdout on SSM Failed) keeps slot reserved across restart.
	cmdsAmbig := newMultiCommands(host)
	cmdsAmbig.customStartFn = func(context.Context, string, string) (*ssm.GetCommandInvocationOutput, error) {
		return &ssm.GetCommandInvocationOutput{
			Status:                ssmtypes.CommandInvocationStatusFailed,
			ResponseCode:          1,
			StandardOutputContent: aws.String(`{"ok":false,"error":"preflight"`), // truncated/malformed
		}, nil
	}
	inv := newMultiInventory(host)
	dAmbig := offlineDirectWith(t, c, inv, cmdsAmbig)
	if _, err := dAmbig.AttachPreparedHosts([]string{host}); err != nil {
		t.Fatal(err)
	}
	if _, err := dAmbig.StartPooled(t.Context(), host); !errors.Is(err, direct.ErrDirect) {
		t.Fatalf("expected direct error on malformed SSM output, got %v", err)
	}
	// A tag-filtered inventory can omit a still-running host.
	delete(inv.instances, host)
	if states, err := dAmbig.PreparedHostStates(t.Context()); err != nil || states[host] != "unhealthy" {
		t.Errorf("missing host treated as confirmed loss: %v %v", states, err)
	}
	reopenedAfterAmbig := offlineDirectWith(t, c, inventory{}, newMultiCommands(host))
	if _, err := reopenedAfterAmbig.AttachPreparedHosts([]string{host}); err == nil {
		t.Fatal("reused uncertain capacity after ambiguous failure across restart")
	}
}

func mustAddrPort(t *testing.T, raw string) (ap netip.AddrPort) {
	t.Helper()
	hostStr, portStr, err := net.SplitHostPort(raw)
	if err != nil {
		t.Fatal(err)
	}
	ap, err = netip.ParseAddrPort(net.JoinHostPort(hostStr, portStr))
	if err != nil {
		t.Fatal(err)
	}
	return ap
}

func TestInventoryCancellationDuringSSMStart(t *testing.T) {
	t.Parallel()
	c, _ := fixture(t)
	commands := newMultiCommands(host)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	commands.customStartFn = func(context.Context, string, string) (*ssm.GetCommandInvocationOutput, error) {
		close(entered)
		<-release
		return nil, errors.New("lost reply")
	}
	d := offlineDirectWith(t, c, inventory{}, commands)
	if _, err := d.AttachPreparedHosts([]string{host}); err != nil {
		t.Fatal(err)
	}
	go func() { defer close(done); _, _ = d.StartPooled(t.Context(), host) }()
	select {
	case <-entered:
	case <-done:
		t.Fatal("SSM was not called")
	}
	defer func() { close(release); <-done }()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := d.PreparedHostStates(ctx); result <- err }()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Error("inventory blocked on SSM after cancellation")
	}
}

func TestUncertainBootCannotSpendReplacementSlot(t *testing.T) {
	t.Parallel()
	for _, spares := range []int{0, 1} {
		t.Run(fmt.Sprintf("spares-%d", spares), func(t *testing.T) {
			c, tlsConfig := multiHostFixture(t, map[string]int{hostA: 2})
			addr, stopStream := startFakeGuestStream(t, tlsConfig, strings.Repeat("aa", 32))
			defer stopStream()
			cmds := newMultiCommands(hostA)
			cmds.customStartFn = func(context.Context, string, string) (*ssm.GetCommandInvocationOutput, error) {
				return nil, errors.New("lost reply")
			}
			d := offlineDirectWith(t, c, newMultiInventory(hostA), cmds)
			if _, err := d.AttachPreparedHosts([]string{hostA}); err != nil {
				t.Fatal(err)
			}
			seed, err := os.ReadFile(c.SignerFile)
			if err != nil {
				t.Fatal(err)
			}
			cfg := warmpool.DefaultConfig()
			cfg.Floor, cfg.MaxHosts, cfg.TargetSpares = 1, 1, spares
			cfg.FixedHosts, cfg.Background = true, false
			cfg.Provider = &fixedHosts{d: d, hosts: []warmpool.HostInfo{{HostID: hostA, State: "ready", Capacity: &warmpool.HostCapacity{Slots: 2, MempoolMiB: 8192, VCPUs: 2}}}}
			cfg.Boot = boot(d, map[string]netip.AddrPort{hostA: mustAddrPort(t, addr)}, tlsConfig, ed25519.NewKeyFromSeed(seed))
			pool, err := warmpool.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if spares == 1 {
				_, _ = pool.Maintain(t.Context())
			} else if _, err := pool.Acquire(t.Context(), "attempt", false); err == nil {
				t.Fatal("lost reply accepted")
			}
			cmds.mu.Lock()
			cmds.customStartFn = nil
			cmds.mu.Unlock()
			if _, err := pool.Maintain(t.Context()); err != nil {
				t.Fatal(err)
			}
			if st := pool.Stats(); st.ReservedSlots != 1 || st.UsableForNormal != 0 || st.UsableSlots != 1 {
				t.Fatalf("lost reply overstated capacity: %+v", st)
			}
			timeout := 25 * time.Millisecond
			if _, err := pool.AcquireWithOptions(t.Context(), "unrelated", warmpool.AcquireOptions{Timeout: &timeout}); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected replacement headroom, got %v", err)
			}
			claim, err := pool.Acquire(t.Context(), "replacement", true)
			if err != nil {
				t.Fatal(err)
			}
			_ = claim.Release()
		})
	}
}

type delayedStop struct {
	*multiCommands
	entered, release chan struct{}
}

func (s *delayedStop) SendCommand(ctx context.Context, in *ssm.SendCommandInput, opts ...func(*ssm.Options)) (*ssm.SendCommandOutput, error) {
	if strings.Contains(in.Parameters["commands"][0], " stop ") {
		close(s.entered)
		<-s.release
	}
	return s.multiCommands.SendCommand(ctx, in, opts...)
}

func TestCancelDuringHelloDoesNotWaitForStop(t *testing.T) {
	t.Parallel()
	c, cfg := fixture(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cmds := &delayedStop{newMultiCommands(host), make(chan struct{}), make(chan struct{})}
	d := offlineDirectWith(t, c, inventory{}, cmds)
	if _, err := d.AttachPreparedHosts([]string{host}); err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := warmpool.DefaultConfig()
	p.FixedHosts, p.TargetSpares, p.MaxHosts = true, 0, 1
	p.Provider = &fixedHosts{d: d, hosts: []warmpool.HostInfo{{HostID: host, State: "ready"}}}
	p.Boot = boot(d, map[string]netip.AddrPort{host: mustAddrPort(t, ln.Addr().String())}, cfg, key)
	pool, err := warmpool.New(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(cmds.release)
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := pool.Acquire(ctx, "cold", false); result <- err }()
	context.AfterFunc(ctx, func() { _ = ln.Close() })
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := hostagent.RecvLineBounded(conn, 98); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-cmds.entered:
	case <-time.After(time.Second):
		t.Fatal("stop was never attempted")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) || pool.Stats().DestroyingSlots != 1 {
			t.Fatal("lost cleanup or cancellation", err, pool.Stats())
		}
	case <-time.After(time.Second):
		t.Error("canceled hello waited for remote stop")
	}
}
