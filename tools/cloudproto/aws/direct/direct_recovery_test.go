package direct

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/hostagent"
	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type staticS3Downloader struct {
	objects map[string][]byte
	err     error
}

func (s *staticS3Downloader) GetObject(_ context.Context, bucket, key, _ string) (io.ReadCloser, error) {
	if s.err != nil {
		return nil, s.err
	}
	b, ok := s.objects[bucket+"/"+key]
	if !ok {
		return nil, errors.New("NoSuchKey")
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

type scriptedSSM struct {
	base    SSMClient
	mu      sync.Mutex
	seq     int
	sendFn  func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error)
	invFn   func(ctx context.Context, in *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error)
	lastCmd string
}

func (s *scriptedSSM) GetParameter(ctx context.Context, in *ssm.GetParameterInput, optFns ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	return s.base.GetParameter(ctx, in, optFns...)
}

func (s *scriptedSSM) DescribeInstanceInformation(ctx context.Context, in *ssm.DescribeInstanceInformationInput, optFns ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	return s.base.DescribeInstanceInformation(ctx, in, optFns...)
}

func (s *scriptedSSM) SendCommand(ctx context.Context, in *ssm.SendCommandInput, optFns ...func(*ssm.Options)) (*ssm.SendCommandOutput, error) {
	s.mu.Lock()
	s.seq++
	if cmds := in.Parameters["commands"]; len(cmds) > 0 {
		s.lastCmd = cmds[0]
	}
	fn := s.sendFn
	cmdID := fmt.Sprintf("scripted-%d", s.seq)
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, in)
	}
	return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String(cmdID)}}, nil
}

func (s *scriptedSSM) GetCommandInvocation(ctx context.Context, in *ssm.GetCommandInvocationInput, optFns ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error) {
	s.mu.Lock()
	fn := s.invFn
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, in)
	}
	return s.base.GetCommandInvocation(ctx, in, optFns...)
}

func setupPreparedFixedHostFixture(t *testing.T, pcieSlots int) (*offlineFixture, string) {
	t.Helper()
	f := newOfflineFixture(t)
	ctx := context.Background()
	f.State.HostReadyPayload["pcie_slots"] = pcieSlots
	f.State.HostReadyPayload["cpu_pool_total"] = pcieSlots
	f.State.HostReadyPayload["cpu_pool_free"] = pcieSlots

	d := f.makeDirect(t)
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.PreparePool(ctx, strings.Repeat("ab", 32)); err != nil {
		t.Fatal(err)
	}
	if err := d.Floor(ctx, 1); err != nil {
		t.Fatal(err)
	}
	hosts, err := d.Hosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("expected 1 prepared host, got %v %v", hosts, err)
	}
	return f, hosts[0]
}

func openFixedDirectWithSSM(t *testing.T, f *offlineFixture, ssmClient SSMClient, hostIDs []string, extraOpts ...Option) *Direct {
	t.Helper()
	stateDir := filepath.Join(f.TmpDir, "state")
	cacheDir := filepath.Join(f.TmpDir, "cache")
	opts := []Option{
		WithStateDir(stateDir),
		WithCacheDir(cacheDir),
		WithPollInterval(time.Millisecond),
		WithTimeouts(2*time.Second, 2*time.Second, 2*time.Second, 80*time.Millisecond),
		WithClients(&fakeSTS{s: f.State}, &fakeS3{s: f.State}, &fakeEC2{s: f.State}, ssmClient, &fakeCFN{s: f.State}),
	}
	opts = append(opts, extraOpts...)
	d, err := New(aws.Config{Region: f.State.Region}, f.State.Run, f.State.AccountID, f.State.Bucket, f.State.network(), f.ArtifactsDir, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AttachPreparedHosts(hostIDs); err != nil {
		t.Fatalf("AttachPreparedHosts(%v) failed: %v", hostIDs, err)
	}
	return d
}

// runRealHostAgentStartPooledCommand parses the command built by Direct.buildStartPooledCommand
// and runs the real hostagent.RunCLI against rt, returning the SSM invocation output that
// AWS-RunShellScript produces for the exit code and stdout.
func runRealHostAgentStartPooledCommand(ctx context.Context, rt *hostagent.Runtime, hostCfgPath, command string) *ssm.GetCommandInvocationOutput {
	fields := strings.Fields(command)
	args := []string{fields[1], "--host-config", hostCfgPath, "--boot-timeout", "0.2"}
	for _, tok := range fields[2:] {
		args = append(args, strings.Trim(tok, "'\""))
	}
	var out bytes.Buffer
	rc := hostagent.RunCLI(ctx, rt, args, &out)
	status := ssmtypes.CommandInvocationStatusSuccess
	if rc != 0 {
		status = ssmtypes.CommandInvocationStatusFailed
	}
	return &ssm.GetCommandInvocationOutput{
		Status:                status,
		ResponseCode:          int32(rc),
		StandardOutputContent: aws.String(out.String()),
	}
}

func TestStartPooledConfirmedPreBootFailureReleasesSlotThroughHostAgentSSM(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		setup func(t *testing.T, f *offlineFixture, prep PreparedPoolRecord, tmp string) *hostagent.Runtime
		stage string
	}{
		{
			name:  "preflight_failure",
			stage: hostagent.StagePreflight,
			setup: func(t *testing.T, _ *offlineFixture, _ PreparedPoolRecord, tmp string) *hostagent.Runtime {
				msg := "mempool exhausted"
				return &hostagent.Runtime{
					RunDir:   filepath.Join(tmp, "run"),
					StateDir: filepath.Join(tmp, "state"),
					PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
						return hostagent.PreflightReport{OK: false, Error: &msg}
					},
				}
			},
		},
		{
			name:  "image_fetch_failure",
			stage: hostagent.StageImageFetch,
			setup: func(t *testing.T, _ *offlineFixture, _ PreparedPoolRecord, tmp string) *hostagent.Runtime {
				return &hostagent.Runtime{
					RunDir:   filepath.Join(tmp, "run"),
					StateDir: filepath.Join(tmp, "state"),
					PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
						return hostagent.PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
					},
					S3Downloader: &staticS3Downloader{err: errors.New("upstream s3 503")},
				}
			},
		},
		{
			name:  "image_digest_mismatch",
			stage: hostagent.StageImageDigest,
			setup: func(t *testing.T, f *offlineFixture, prep PreparedPoolRecord, tmp string) *hostagent.Runtime {
				return &hostagent.Runtime{
					RunDir:   filepath.Join(tmp, "run"),
					StateDir: filepath.Join(tmp, "state"),
					PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
						return hostagent.PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
					},
					S3Downloader: &staticS3Downloader{
						objects: map[string][]byte{f.State.Bucket + "/" + prep.EIFS3Key: []byte("corrupted-eif")},
					},
				}
			},
		},
		{
			name:  "firecracker_spawn_failure",
			stage: hostagent.StageFirecrackerSpawn,
			setup: func(t *testing.T, f *offlineFixture, prep PreparedPoolRecord, tmp string) *hostagent.Runtime {
				eifBytes := f.State.Buckets[f.State.Bucket][prep.EIFS3Key]
				sum := sha256.Sum256(eifBytes)
				if hex.EncodeToString(sum[:]) != prep.EIFSHA256 {
					t.Fatalf("fixture EIF digest mismatch")
				}
				return &hostagent.Runtime{
					RunDir:         filepath.Join(tmp, "run"),
					StateDir:       filepath.Join(tmp, "state"),
					FirecrackerBin: filepath.Join(tmp, "nonexistent-firecracker"),
					PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
						return hostagent.PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
					},
					S3Downloader: &staticS3Downloader{
						objects: map[string][]byte{f.State.Bucket + "/" + prep.EIFS3Key: eifBytes},
					},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, hostID := setupPreparedFixedHostFixture(t, 1)
			tmp := t.TempDir()
			hostCfgPath := filepath.Join(tmp, "host-config.json")
			if err := os.WriteFile(hostCfgPath, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}

			probe := f.makeDirect(t)
			prep, err := probe.PreparedPoolInfo()
			if err != nil {
				t.Fatal(err)
			}
			rt := tc.setup(t, f, prep, tmp)

			var failOnce sync.Once
			var invOut *ssm.GetCommandInvocationOutput
			var ssmWrap *scriptedSSM
			ssmWrap = &scriptedSSM{
				base: &fakeSSM{s: f.State},
				sendFn: func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
					cmd := in.Parameters["commands"][0]
					ranFail := false
					failOnce.Do(func() {
						ranFail = true
						invOut = runRealHostAgentStartPooledCommand(ctx, rt, hostCfgPath, cmd)
					})
					if ranFail {
						return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String("real-preboot-fail")}}, nil
					}
					return ssmWrap.base.SendCommand(ctx, in)
				},
				invFn: func(ctx context.Context, in *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
					if aws.ToString(in.CommandId) == "real-preboot-fail" {
						return invOut, nil
					}
					return ssmWrap.base.GetCommandInvocation(ctx, in)
				},
			}

			d := openFixedDirectWithSSM(t, f, ssmWrap, []string{hostID})
			if _, err := d.StartPooled(ctx, hostID); !errors.Is(err, ErrDirect) || !strings.Contains(err.Error(), tc.stage) {
				t.Fatalf("expected ErrDirect containing %q, got %v", tc.stage, err)
			}

			// Confirmed pre-boot failure must release the reserved slot immediately in memory and on disk.
			if active := d.activeSandboxesOnHost(hostID); len(active) != 0 {
				t.Fatalf("expected 0 active sandboxes after confirmed pre-boot failure, got %d", len(active))
			}

			// Restart: reopening ledger and re-attaching must succeed because no uncertain slot remains.
			reopened := openFixedDirectWithSSM(t, f, &fakeSSM{s: f.State}, []string{hostID})
			handle, err := reopened.StartPooled(ctx, hostID)
			if err != nil {
				t.Fatalf("expected StartPooled to succeed after confirmed pre-boot release and restart: %v", err)
			}
			if err := reopened.Stop(ctx, handle); err != nil {
				t.Fatalf("Stop failed: %v", err)
			}
		})
	}
}

func TestStartPooledAmbiguousFailuresFailClosedAcrossRestart(t *testing.T) {
	ctx := context.Background()

	type caseSpec struct {
		name string
		make func(t *testing.T, f *offlineFixture, prep PreparedPoolRecord, tmp string) SSMClient
	}

	prebootJSON := func(handle string) string {
		return fmt.Sprintf(`{"ok":false,"handle":%q,"error":"image_fetch","firecracker_started":false}`, handle)
	}

	cases := []caseSpec{
		{
			name: "real_agent_firecracker_exit",
			make: func(t *testing.T, f *offlineFixture, prep PreparedPoolRecord, tmp string) SSMClient {
				cfgPath := filepath.Join(tmp, "host-config.json")
				_ = os.WriteFile(cfgPath, []byte("{}"), 0o600)
				exitFC := filepath.Join(tmp, "exit-fc")
				_ = os.WriteFile(exitFC, []byte("#!/bin/sh\nexit 1\n"), 0o755)
				eifBytes := f.State.Buckets[f.State.Bucket][prep.EIFS3Key]
				rt := &hostagent.Runtime{
					RunDir:         filepath.Join(tmp, "run"),
					StateDir:       filepath.Join(tmp, "state"),
					FirecrackerBin: exitFC,
					PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
						return hostagent.PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
					},
					S3Downloader: &staticS3Downloader{objects: map[string][]byte{f.State.Bucket + "/" + prep.EIFS3Key: eifBytes}},
				}
				var out *ssm.GetCommandInvocationOutput
				return &scriptedSSM{
					base: &fakeSSM{s: f.State},
					sendFn: func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
						out = runRealHostAgentStartPooledCommand(ctx, rt, cfgPath, in.Parameters["commands"][0])
						return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String("post-exit")}}, nil
					},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						return out, nil
					},
				}
			},
		},
		{
			name: "real_agent_guest_readiness_timeout",
			make: func(t *testing.T, f *offlineFixture, prep PreparedPoolRecord, tmp string) SSMClient {
				cfgPath := filepath.Join(tmp, "host-config.json")
				_ = os.WriteFile(cfgPath, []byte("{}"), 0o600)
				hangFC := filepath.Join(tmp, "hang-fc")
				_ = os.WriteFile(hangFC, []byte("#!/bin/sh\ntrap 'exit 0' TERM INT\nsleep 10\n"), 0o755)
				eifBytes := f.State.Buckets[f.State.Bucket][prep.EIFS3Key]
				rt := &hostagent.Runtime{
					RunDir:         filepath.Join(tmp, "run"),
					StateDir:       filepath.Join(tmp, "state"),
					FirecrackerBin: hangFC,
					PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
						return hostagent.PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
					},
					S3Downloader: &staticS3Downloader{objects: map[string][]byte{f.State.Bucket + "/" + prep.EIFS3Key: eifBytes}},
				}
				var out *ssm.GetCommandInvocationOutput
				return &scriptedSSM{
					base: &fakeSSM{s: f.State},
					sendFn: func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
						out = runRealHostAgentStartPooledCommand(ctx, rt, cfgPath, in.Parameters["commands"][0])
						return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String("post-timeout")}}, nil
					},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						return out, nil
					},
				}
			},
		},
		{
			name: "send_command_error",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				return &scriptedSSM{
					base: &fakeSSM{s: f.State},
					sendFn: func(context.Context, *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
						return nil, errors.New("network reset during SendCommand")
					},
				}
			},
		},
		{
			name: "lost_invocation_reply",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				return &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						return nil, errors.New("lost SSM reply")
					},
				}
			},
		},
		{
			name: "ssm_poll_timeout",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				return &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						return &ssm.GetCommandInvocationOutput{Status: ssmtypes.CommandInvocationStatusInProgress}, nil
					},
				}
			},
		},
		{
			name: "ssm_status_timed_out",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusTimedOut,
							ResponseCode:          1,
							StandardOutputContent: aws.String(prebootJSON(handle)),
						}, nil
					},
				}
				return s
			},
		},
		{
			name: "ssm_status_cancelled",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusCancelled,
							ResponseCode:          1,
							StandardOutputContent: aws.String(prebootJSON(handle)),
						}, nil
					},
				}
				return s
			},
		},
		{
			name: "wrong_exit_code_137",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusFailed,
							ResponseCode:          137,
							StandardOutputContent: aws.String(prebootJSON(handle)),
						}, nil
					},
				}
				return s
			},
		},
		{
			name: "wrong_exit_code_0_on_failed",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusFailed,
							ResponseCode:          0,
							StandardOutputContent: aws.String(prebootJSON(handle)),
						}, nil
					},
				}
				return s
			},
		},
		{
			name: "success_status_with_ok_false",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusSuccess,
							ResponseCode:          0,
							StandardOutputContent: aws.String(prebootJSON(handle)),
						}, nil
					},
				}
				return s
			},
		},
		{
			name: "malformed_prefix_noise",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusFailed,
							ResponseCode:          1,
							StandardOutputContent: aws.String("shell warning\n" + prebootJSON(handle)),
						}, nil
					},
				}
				return s
			},
		},
		{
			name: "malformed_trailing_garbage",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusFailed,
							ResponseCode:          1,
							StandardOutputContent: aws.String(prebootJSON(handle) + " trailing"),
						}, nil
					},
				}
				return s
			},
		},
		{
			name: "duplicate_key_smuggling",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						dup := fmt.Sprintf(`{"ok":false,"handle":%q,"error":"image_fetch","firecracker_started":true,"firecracker_started":false}`, handle)
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusFailed,
							ResponseCode:          1,
							StandardOutputContent: aws.String(dup),
						}, nil
					},
				}
				return s
			},
		},
		{
			name: "mismatched_handle",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				return &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusFailed,
							ResponseCode:          1,
							StandardOutputContent: aws.String(prebootJSON("rzm-0123456789ab-p-other")),
						}, nil
					},
				}
			},
		},
		{
			name: "post_boot_stage_with_false_flag",
			make: func(_ *testing.T, f *offlineFixture, _ PreparedPoolRecord, _ string) SSMClient {
				var s *scriptedSSM
				s = &scriptedSSM{
					base: &fakeSSM{s: f.State},
					invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
						handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
						body := fmt.Sprintf(`{"ok":false,"handle":%q,"error":"firecracker_exit","firecracker_started":false}`, handle)
						return &ssm.GetCommandInvocationOutput{
							Status:                ssmtypes.CommandInvocationStatusFailed,
							ResponseCode:          1,
							StandardOutputContent: aws.String(body),
						}, nil
					},
				}
				return s
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, hostID := setupPreparedFixedHostFixture(t, 1)
			probe := f.makeDirect(t)
			prep, err := probe.PreparedPoolInfo()
			if err != nil {
				t.Fatal(err)
			}
			ssmClient := tc.make(t, f, prep, t.TempDir())
			d := openFixedDirectWithSSM(t, f, ssmClient, []string{hostID})

			if _, err := d.StartPooled(ctx, hostID); err == nil {
				t.Fatalf("expected StartPooled failure for %s", tc.name)
			}
			// Slot must remain reserved in starting in memory.
			active := d.activeSandboxesOnHost(hostID)
			if len(active) != 1 || active[0].State != string(SandboxStateStarting) {
				t.Fatalf("expected 1 starting sandbox in memory, got %+v", active)
			}
			// Host has 1 slot so immediate reuse must fail with ErrCapacity.
			if _, err := d.StartPooled(ctx, hostID); !errors.Is(err, ErrCapacity) {
				t.Fatalf("expected ErrCapacity blocking reuse on 1-slot host, got %v", err)
			}
			// Across restart, AttachPreparedHosts must reject the host with uncertain capacity.
			reopened, err := New(aws.Config{Region: f.State.Region}, f.State.Run, f.State.AccountID, f.State.Bucket, f.State.network(), f.ArtifactsDir,
				WithStateDir(filepath.Join(f.TmpDir, "state")), WithCacheDir(filepath.Join(f.TmpDir, "cache")),
				WithClients(&fakeSTS{s: f.State}, &fakeS3{s: f.State}, &fakeEC2{s: f.State}, &fakeSSM{s: f.State}, &fakeCFN{s: f.State}),
			)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := reopened.AttachPreparedHosts([]string{hostID}); err == nil {
				t.Fatalf("restart must refuse attaching host with ambiguous starting sandbox (%s)", tc.name)
			}
		})
	}
}

func TestStartPooledPreBootReleaseSaveFailureFailsClosed(t *testing.T) {
	ctx := context.Background()
	f, hostID := setupPreparedFixedHostFixture(t, 1)

	stateDir := filepath.Join(f.TmpDir, "state")
	var s *scriptedSSM
	s = &scriptedSSM{
		base: &fakeSSM{s: f.State},
		invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
			handle := strings.Trim(reHandle.FindStringSubmatch(s.lastCmd)[1], "'\"")
			// Make stateDir read-only after initial reservation succeeded so the release save fails.
			if err := os.Chmod(stateDir, 0o500); err != nil {
				t.Fatalf("chmod read-only: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(stateDir, 0o700) })
			body := fmt.Sprintf(`{"ok":false,"handle":%q,"error":"image_fetch","firecracker_started":false}`, handle)
			return &ssm.GetCommandInvocationOutput{
				Status:                ssmtypes.CommandInvocationStatusFailed,
				ResponseCode:          1,
				StandardOutputContent: aws.String(body),
			}, nil
		},
	}

	d := openFixedDirectWithSSM(t, f, s, []string{hostID})
	if _, err := d.StartPooled(ctx, hostID); !errors.Is(err, ErrDirect) {
		t.Fatalf("expected ErrDirect when release save fails, got %v", err)
	}
	// Restore permissions for inspection and restart check.
	if err := os.Chmod(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// In-memory state must remain fail-closed in starting.
	active := d.activeSandboxesOnHost(hostID)
	if len(active) != 1 || active[0].State != string(SandboxStateStarting) {
		t.Fatalf("expected starting sandbox restored in memory after save failure, got %+v", active)
	}
	if _, err := d.StartPooled(ctx, hostID); !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected ErrCapacity in memory after failed release save, got %v", err)
	}
	// Across restart, on-disk ledger must also still block reuse.
	reopened, err := New(aws.Config{Region: f.State.Region}, f.State.Run, f.State.AccountID, f.State.Bucket, f.State.network(), f.ArtifactsDir,
		WithStateDir(stateDir), WithCacheDir(filepath.Join(f.TmpDir, "cache")),
		WithClients(&fakeSTS{s: f.State}, &fakeS3{s: f.State}, &fakeEC2{s: f.State}, &fakeSSM{s: f.State}, &fakeCFN{s: f.State}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.AttachPreparedHosts([]string{hostID}); err == nil {
		t.Fatal("reopened Direct reused capacity after release save failure")
	}
}

func TestPreparedHostStatesReconcilesPresentStateWithoutUnapprovedHosts(t *testing.T) {
	ctx := context.Background()
	f := newOfflineFixture(t)
	dInit := f.makeDirect(t)
	if err := dInit.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := dInit.PreparePool(ctx, strings.Repeat("ab", 32)); err != nil {
		t.Fatal(err)
	}
	if err := dInit.Floor(ctx, 2); err != nil {
		t.Fatal(err)
	}
	hostIDs, err := dInit.Hosts(ctx)
	if err != nil || len(hostIDs) != 2 {
		t.Fatalf("expected 2 hosts, got %v %v", hostIDs, err)
	}
	h1, h2 := hostIDs[0], hostIDs[1]

	d := openFixedDirectWithSSM(t, f, &fakeSSM{s: f.State}, hostIDs)
	states, err := d.PreparedHostStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if states[h1] != "ready" || states[h2] != "ready" || len(states) != 2 {
		t.Fatalf("unexpected initial states: %v", states)
	}

	// Stop h1: must report stopped and StartPooled(h1) must wrap ErrHostUnavailable.
	f.State.mu.Lock()
	f.State.Instances[h1].State = &ec2types.InstanceState{Name: ec2types.InstanceStateNameStopped}
	f.State.mu.Unlock()
	states, err = d.PreparedHostStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if states[h1] != "stopped" || states[h2] != "ready" {
		t.Fatalf("expected h1=stopped h2=ready, got %v", states)
	}
	if _, err := d.StartPooled(ctx, h1); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("expected ErrHostUnavailable for stopped h1, got %v", err)
	}

	// Terminate h1 and introduce an unapproved running instance h3: h3 must never appear.
	f.State.mu.Lock()
	f.State.Instances[h1].State = &ec2types.InstanceState{Name: ec2types.InstanceStateNameTerminated}
	f.State.Instances["i-unapproved0000001"] = &ec2types.Instance{
		InstanceId: aws.String("i-unapproved0000001"),
		VpcId:      aws.String(f.State.VpcID),
		SubnetId:   aws.String(f.State.HostSubnet),
		State:      &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags: []ec2types.Tag{
			{Key: aws.String("RunId"), Value: aws.String(f.State.Run)},
			{Key: aws.String("RhizomeComponent"), Value: aws.String("direct-host")},
		},
	}
	f.State.mu.Unlock()
	states, err = d.PreparedHostStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 || states[h1] != "terminated" || states[h2] != "ready" {
		t.Fatalf("unapproved host leaked or wrong states: %v", states)
	}
	if _, exists := states["i-unapproved0000001"]; exists {
		t.Fatalf("unapproved host must never be returned: %v", states)
	}

	// Move h2 out of configured subnet: must report unhealthy and StartPooled must wrap ErrHostUnavailable.
	f.State.mu.Lock()
	f.State.Instances[h2].SubnetId = aws.String("subnet-wrong")
	f.State.mu.Unlock()
	states, err = d.PreparedHostStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if states[h2] != "unhealthy" {
		t.Fatalf("expected h2=unhealthy on wrong subnet, got %v", states)
	}
	if _, err := d.StartPooled(ctx, h2); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("expected ErrHostUnavailable for misrouted h2, got %v", err)
	}

	// Restore h2's subnet, but simulate lost prepared runtime state: must stay unhealthy.
	f.State.mu.Lock()
	f.State.Instances[h2].SubnetId = aws.String(f.State.HostSubnet)
	f.State.mu.Unlock()
	d.mu.Lock()
	delete(d.ledger.HostRuntime, h2)
	d.mu.Unlock()
	states, err = d.PreparedHostStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if states[h2] != "unhealthy" {
		t.Fatalf("expected h2=unhealthy after losing prepared state, got %v", states)
	}
	if _, err := d.StartPooled(ctx, h2); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("expected ErrHostUnavailable for h2 without prepared runtime, got %v", err)
	}
}
