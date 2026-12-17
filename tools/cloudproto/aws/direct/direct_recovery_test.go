package direct

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

func runRealHostAgentCommand(ctx context.Context, rt *hostagent.Runtime, hostCfgPath, command string) *ssm.GetCommandInvocationOutput {
	fields := strings.Fields(command)
	args := []string{fields[1]}
	if fields[1] == "start" || fields[1] == "start-pooled" {
		args = append(args, "--host-config", hostCfgPath, "--boot-timeout", "0.2")
	}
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

func makeNonFixedDirectWithSSM(t *testing.T, f *offlineFixture, ssmClient SSMClient) *Direct {
	t.Helper()
	return f.makeDirect(
		t,
		WithPollInterval(time.Millisecond),
		WithTimeouts(2*time.Second, 2*time.Second, 2*time.Second, 80*time.Millisecond),
		WithClients(&fakeSTS{s: f.State}, &fakeS3{s: f.State}, &fakeEC2{s: f.State}, ssmClient, &fakeCFN{s: f.State}),
	)
}

func TestLegacyStartAndNonFixedStartPooledReserveDurablyOnSSMTimeout(t *testing.T) {
	ctx := context.Background()

	for _, pooled := range []bool{false, true} {
		mode := "legacy_start"
		if pooled {
			mode = "non_fixed_start_pooled"
		}
		t.Run(mode, func(t *testing.T) {
			f := newOfflineFixture(t)
			f.State.HostReadyPayload["pcie_slots"] = 1
			f.State.HostReadyPayload["cpu_pool_total"] = 1
			f.State.HostReadyPayload["cpu_pool_free"] = 1

			dSetup := f.makeDirect(t)
			if err := dSetup.Create(ctx); err != nil {
				t.Fatal(err)
			}
			issuer := strings.Repeat("ab", 32)
			if pooled {
				if _, err := dSetup.PreparePool(ctx, issuer); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := dSetup.Prepare(ctx, "vault-a", issuer); err != nil {
					t.Fatal(err)
				}
				if _, err := dSetup.Prepare(ctx, "vault-b", issuer); err != nil {
					t.Fatal(err)
				}
			}
			if err := dSetup.Floor(ctx, 1); err != nil {
				t.Fatal(err)
			}
			hosts, err := dSetup.Hosts(ctx)
			if err != nil || len(hosts) != 1 {
				t.Fatalf("expected 1 host, got %v %v", hosts, err)
			}
			host1 := hosts[0]

			var observedHandle string
			var reservedBeforeIO bool
			var baseSSM = &fakeSSM{s: f.State}
			var ssmWrap *scriptedSSM
			ssmWrap = &scriptedSSM{
				base: baseSSM,
				sendFn: func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
					cmd := in.Parameters["commands"][0]
					if strings.Contains(cmd, " start ") || strings.Contains(cmd, " start-pooled ") {
						handle := strings.Trim(reHandle.FindStringSubmatch(cmd)[1], "'\"")
						observedHandle = handle
						raw, err := os.ReadFile(dSetup.LedgerPath())
						if err != nil {
							t.Fatalf("ledger missing before SSM start I/O: %v", err)
						}
						var disk Ledger
						if err := json.Unmarshal(raw, &disk); err != nil {
							t.Fatal(err)
						}
						rec, ok := disk.Sandboxes[handle]
						if ok && rec.State == string(SandboxStateStarting) && rec.HostID == host1 {
							reservedBeforeIO = true
						}
						// Simulate remote start succeeding on the host before SSM polling times out.
						out, err := baseSSM.SendCommand(ctx, in)
						if err != nil {
							return nil, err
						}
						return out, nil
					}
					return baseSSM.SendCommand(ctx, in)
				},
				invFn: func(ctx context.Context, in *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
					// Keep the timed-out start command InProgress until Direct's ssmTimeout expires.
					return &ssm.GetCommandInvocationOutput{Status: ssmtypes.CommandInvocationStatusInProgress}, nil
				},
			}

			d := makeNonFixedDirectWithSSM(t, f, ssmWrap)
			var startErr error
			if pooled {
				_, startErr = d.StartPooled(ctx, "")
			} else {
				_, startErr = d.Start(ctx, "vault-a")
			}
			if !errors.Is(startErr, ErrDirect) || !errors.Is(startErr, ErrUnconfirmedBoot) {
				t.Fatalf("expected ErrDirect+ErrUnconfirmedBoot on SSM timeout, got %v", startErr)
			}
			if !reservedBeforeIO || observedHandle == "" {
				t.Fatalf("expected durable starting reservation persisted before SSM I/O (handle=%q)", observedHandle)
			}

			// Remote host actually started the sandbox; local ledger must retain starting reservation.
			f.State.mu.Lock()
			_, remoteStarted := f.State.HostSandboxes[host1][observedHandle]
			f.State.mu.Unlock()
			if !remoteStarted {
				t.Fatalf("fixture did not record remote start before timeout")
			}
			rec, err := d.SandboxInfo(observedHandle)
			if err != nil || rec.State != string(SandboxStateStarting) || rec.HostID != host1 {
				t.Fatalf("expected starting reservation in memory, got %+v %v", rec, err)
			}

			// The controller cannot tell a lost reply from a delayed start still
			// downloading its image. No directory exists yet on this host.
			rt := &hostagent.Runtime{RunDir: t.TempDir(), StateDir: t.TempDir()}
			var stopOut *ssm.GetCommandInvocationOutput
			stopSSM := &scriptedSSM{
				base: baseSSM,
				sendFn: func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
					stopOut = runRealHostAgentCommand(ctx, rt, "", in.Parameters["commands"][0])
					return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String("delayed-stop")}}, nil
				},
				invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
					return stopOut, nil
				},
			}
			recovery := makeNonFixedDirectWithSSM(t, f, stopSSM)
			if err := recovery.Stop(ctx, observedHandle); !errors.Is(err, ErrDirect) || !strings.Contains(err.Error(), hostagent.StopStageStateMissing) {
				t.Fatalf("missing evidence released a delayed start: %v", err)
			}

			// Floor(0) must NOT terminate host1 while the ambiguous starting sandbox is reserved.
			dClean := makeNonFixedDirectWithSSM(t, f, baseSSM)
			if err := dClean.Floor(ctx, 0); err != nil {
				t.Fatalf("Floor(0) failed: %v", err)
			}
			hostsAfterFloor, err := dClean.Hosts(ctx)
			if err != nil || len(hostsAfterFloor) != 1 || hostsAfterFloor[0] != host1 {
				t.Fatalf("Floor(0) drained host with ambiguous starting sandbox: %v %v", hostsAfterFloor, err)
			}

			// Restart: reopening ledger must still count host1's slot as occupied and spill next start to host2.
			dRestarted := makeNonFixedDirectWithSSM(t, f, baseSSM)
			var h2 string
			if pooled {
				h2, err = dRestarted.StartPooled(ctx, "")
			} else {
				h2, err = dRestarted.Start(ctx, "vault-b")
			}
			if err != nil {
				t.Fatalf("expected spill start to host2 to succeed, got %v", err)
			}
			rec2, err := dRestarted.SandboxInfo(h2)
			if err != nil || rec2.HostID == host1 {
				t.Fatalf("restarted Direct over-committed host1 despite ambiguous starting reservation: %+v %v", rec2, err)
			}
			// Both hosts (MaxHosts=2) now occupied -> 3rd start must fail with ErrCapacity.
			if pooled {
				_, err = dRestarted.StartPooled(ctx, "")
			} else {
				_, err = dRestarted.Start(ctx, "vault-a")
			}
			if !errors.Is(err, ErrCapacity) {
				t.Fatalf("expected ErrCapacity with ambiguous host1 + running host2, got %v", err)
			}

			// Operator recovery: Stop on the ambiguous starting handle confirms stop and drains host1 at Floor(0).
			if err := dRestarted.Stop(ctx, h2); err != nil {
				t.Fatalf("Stop(h2) failed: %v", err)
			}
			// The delayed command finishes. Lose the first successful stop
			// reply, then restart both the controller and the host agent.
			dir := filepath.Join(rt.RunDir, observedHandle)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			state := hostagent.SandboxState{Handle: observedHandle, Pooled: pooled, EIFSHA256: strings.Repeat("a", 64),
				FirecrackerPID: 99999991, VsockUDS: filepath.Join(dir, "v.sock")}
			if !pooled {
				state.RelayPID, state.BridgePID, state.RelaySock = 99999992, 99999993, filepath.Join(dir, "relay.sock")
			}
			raw, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "state.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			lostReply := scriptedSSM{base: baseSSM, sendFn: stopSSM.sendFn}
			lostReply.invFn = func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
				return nil, errors.New("lost stop reply")
			}
			if err := makeNonFixedDirectWithSSM(t, f, &lostReply).Stop(ctx, observedHandle); err == nil || stopOut.Status != "Success" {
				t.Fatalf("expected lost reply after successful stop: %v %+v", err, stopOut)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("sandbox survived confirmed host stop: %v", err)
			}
			rt = &hostagent.Runtime{RunDir: t.TempDir(), StateDir: rt.StateDir}
			// Even if the controller receives the receipt but cannot persist
			// its ledger, another retry must still be able to finish.
			failedSave := scriptedSSM{base: baseSSM, sendFn: stopSSM.sendFn}
			retry := makeNonFixedDirectWithSSM(t, f, &failedSave)
			failedSave.invFn = func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
				retry.ledgerStore.path = filepath.Join(retry.ledgerStore.path, "invalid")
				return stopOut, nil
			}
			if err := retry.Stop(ctx, observedHandle); err == nil || !strings.Contains(err.Error(), "save ledger") {
				t.Fatalf("expected ledger failure after stop confirmation: %v", err)
			}
			if rec, err := retry.SandboxInfo(observedHandle); err != nil || rec.State != string(SandboxStateStarting) {
				t.Fatalf("reservation lost after failed save: %+v %v", rec, err)
			}
			dRestarted = makeNonFixedDirectWithSSM(t, f, stopSSM)
			if err := dRestarted.Stop(ctx, observedHandle); err != nil {
				t.Fatalf("Stop(ambiguous handle) failed: %v", err)
			}
			recStopped, err := dRestarted.SandboxInfo(observedHandle)
			if err != nil || recStopped.State != string(SandboxStateStopped) {
				t.Fatalf("expected ambiguous sandbox marked stopped after confirmed Stop, got %+v %v", recStopped, err)
			}
			if hostsFinal, err := dRestarted.Hosts(ctx); err != nil || len(hostsFinal) != 0 {
				t.Fatalf("expected idle hosts drained to Floor(0) after confirmed stops, got %v %v", hostsFinal, err)
			}
		})
	}
}

func TestLegacyStartAndNonFixedStartPooledPreBootReleaseVsPostSpawnHold(t *testing.T) {
	ctx := context.Background()

	for _, pooled := range []bool{false, true} {
		mode := "legacy_start"
		if pooled {
			mode = "non_fixed_start_pooled"
		}
		t.Run(mode, func(t *testing.T) {
			f := newOfflineFixture(t)
			f.State.HostReadyPayload["pcie_slots"] = 1
			f.State.HostReadyPayload["cpu_pool_total"] = 1
			f.State.HostReadyPayload["cpu_pool_free"] = 1

			dSetup := f.makeDirect(t)
			if err := dSetup.Create(ctx); err != nil {
				t.Fatal(err)
			}
			issuer := strings.Repeat("ab", 32)
			var eifKey string
			if pooled {
				if _, err := dSetup.PreparePool(ctx, issuer); err != nil {
					t.Fatal(err)
				}
				info, _ := dSetup.PreparedPoolInfo()
				eifKey = info.EIFS3Key
			} else {
				if _, err := dSetup.Prepare(ctx, "vault-a", issuer); err != nil {
					t.Fatal(err)
				}
				info, _ := dSetup.PreparedInfo("vault-a")
				eifKey = info.EIFS3Key
			}
			if err := dSetup.Floor(ctx, 1); err != nil {
				t.Fatal(err)
			}
			hosts, _ := dSetup.Hosts(ctx)
			host1 := hosts[0]

			tmp := t.TempDir()
			hostCfg := filepath.Join(tmp, "host-config.json")
			if err := os.WriteFile(hostCfg, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}

			// 1. Confirmed pre-boot failure through real hostagent releases slot and does not wrap ErrUnconfirmedBoot.
			preRT := &hostagent.Runtime{
				RunDir:   filepath.Join(tmp, "run-pre"),
				StateDir: filepath.Join(tmp, "state-pre"),
				PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
					return hostagent.PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
				},
				S3Downloader: &staticS3Downloader{err: errors.New("upstream s3 error")},
			}
			var preOut *ssm.GetCommandInvocationOutput
			ssmPre := &scriptedSSM{
				base: &fakeSSM{s: f.State},
				sendFn: func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
					preOut = runRealHostAgentCommand(ctx, preRT, hostCfg, in.Parameters["commands"][0])
					return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String("pre-1")}}, nil
				},
				invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
					return preOut, nil
				},
			}
			dPre := makeNonFixedDirectWithSSM(t, f, ssmPre)
			var err error
			if pooled {
				_, err = dPre.StartPooled(ctx, "")
			} else {
				_, err = dPre.Start(ctx, "vault-a")
			}
			if !errors.Is(err, ErrDirect) || !strings.Contains(err.Error(), hostagent.StageImageFetch) {
				t.Fatalf("expected ErrDirect containing image_fetch, got %v", err)
			}
			if errors.Is(err, ErrUnconfirmedBoot) {
				t.Fatalf("confirmed pre-boot failure must not return ErrUnconfirmedBoot: %v", err)
			}
			if active := dPre.activeSandboxesOnHost(host1); len(active) != 0 {
				t.Fatalf("expected 0 active sandboxes after confirmed pre-boot release, got %+v", active)
			}

			// Reopening after restart must reuse host1 (no 2nd host launched).
			dReused := makeNonFixedDirectWithSSM(t, f, &fakeSSM{s: f.State})
			var okHandle string
			if pooled {
				okHandle, err = dReused.StartPooled(ctx, "")
			} else {
				okHandle, err = dReused.Start(ctx, "vault-a")
			}
			if err != nil {
				t.Fatalf("expected reuse start on host1 to succeed: %v", err)
			}
			rec, _ := dReused.SandboxInfo(okHandle)
			if rec.HostID != host1 {
				t.Fatalf("expected reused sandbox on %s, got %s", host1, rec.HostID)
			}
			if err := dReused.Stop(ctx, okHandle); err != nil {
				t.Fatalf("Stop failed: %v", err)
			}

			// 2. Post-spawn failure (firecracker exits) through real hostagent must retain reservation across restart.
			exitFC := filepath.Join(tmp, "exit-fc")
			if err := os.WriteFile(exitFC, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			eifBytes := f.State.Buckets[f.State.Bucket][eifKey]
			postRT := &hostagent.Runtime{
				RunDir:         filepath.Join(tmp, "run-post"),
				StateDir:       filepath.Join(tmp, "state-post"),
				FirecrackerBin: exitFC,
				PreflightFn: func(context.Context, hostagent.HostConfig, bool) hostagent.PreflightReport {
					return hostagent.PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
				},
				S3Downloader: &staticS3Downloader{objects: map[string][]byte{f.State.Bucket + "/" + eifKey: eifBytes}},
			}
			var postOut *ssm.GetCommandInvocationOutput
			ssmPost := &scriptedSSM{
				base: &fakeSSM{s: f.State},
				sendFn: func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
					postOut = runRealHostAgentCommand(ctx, postRT, hostCfg, in.Parameters["commands"][0])
					return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String("post-1")}}, nil
				},
				invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
					return postOut, nil
				},
			}
			dPost := makeNonFixedDirectWithSSM(t, f, ssmPost)
			if pooled {
				_, err = dPost.StartPooled(ctx, "")
			} else {
				_, err = dPost.Start(ctx, "vault-a")
			}
			if !errors.Is(err, ErrDirect) || !errors.Is(err, ErrUnconfirmedBoot) {
				t.Fatalf("expected ErrDirect+ErrUnconfirmedBoot on post-spawn exit, got %v", err)
			}
			dCheck := makeNonFixedDirectWithSSM(t, f, &fakeSSM{s: f.State})
			if active := dCheck.activeSandboxesOnHost(host1); len(active) != 1 || active[0].State != string(SandboxStateStarting) {
				t.Fatalf("expected persisted starting reservation after post-spawn failure, got %+v", active)
			}
		})
	}
}

func TestDirectStopRequiresExactConfirmationAndOperatorCleanupRecovery(t *testing.T) {
	ctx := context.Background()

	badResponses := []struct {
		name string
		make func(handle string) (*ssm.GetCommandInvocationOutput, error)
	}{
		{
			name: "ssm_failed_corrupt_state",
			make: func(string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusFailed,
					ResponseCode:          1,
					StandardOutputContent: aws.String(`{"ok":false,"error":"stop_state_corrupt"}`),
				}, nil
			},
		},
		{
			name: "success_with_ok_false",
			make: func(handle string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          0,
					StandardOutputContent: aws.String(fmt.Sprintf(`{"ok":false,"handle":%q}`, handle)),
				}, nil
			},
		},
		{
			name: "success_with_wrong_handle",
			make: func(string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          0,
					StandardOutputContent: aws.String(`{"ok":true,"handle":"rzm-0123456789ab-wrong"}`),
				}, nil
			},
		},
		{
			name: "success_missing_handle",
			make: func(string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          0,
					StandardOutputContent: aws.String(`{"ok":true}`),
				}, nil
			},
		},
		{
			name: "success_extra_field",
			make: func(handle string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          0,
					StandardOutputContent: aws.String(fmt.Sprintf(`{"ok":true,"handle":%q,"extra":1}`, handle)),
				}, nil
			},
		},
		{
			name: "success_duplicate_key_smuggling",
			make: func(handle string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          0,
					StandardOutputContent: aws.String(fmt.Sprintf(`{"ok":false,"ok":true,"handle":%q}`, handle)),
				}, nil
			},
		},
		{
			name: "success_prefix_noise",
			make: func(handle string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          0,
					StandardOutputContent: aws.String(fmt.Sprintf("shell warning\n{\"ok\":true,\"handle\":%q}", handle)),
				}, nil
			},
		},
		{
			name: "success_trailing_garbage",
			make: func(handle string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          0,
					StandardOutputContent: aws.String(fmt.Sprintf(`{"ok":true,"handle":%q} trailing`, handle)),
				}, nil
			},
		},
		{
			name: "success_nonzero_exit_code",
			make: func(handle string) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          1,
					StandardOutputContent: aws.String(fmt.Sprintf(`{"ok":true,"handle":%q}`, handle)),
				}, nil
			},
		},
		{
			name: "ssm_invocation_error",
			make: func(string) (*ssm.GetCommandInvocationOutput, error) {
				return nil, errors.New("lost stop reply")
			},
		},
	}

	for _, fixed := range []bool{false, true} {
		mode := "non_fixed"
		if fixed {
			mode = "fixed"
		}
		t.Run(mode+"_rejects_unconfirmed_stop_replies", func(t *testing.T) {
			for _, tc := range badResponses {
				t.Run(tc.name, func(t *testing.T) {
					f, hostID := setupPreparedFixedHostFixture(t, 1)
					var d *Direct
					var handle string
					var err error
					if fixed {
						d = openFixedDirectWithSSM(t, f, &fakeSSM{s: f.State}, []string{hostID})
						handle, err = d.StartPooled(ctx, hostID)
					} else {
						d = makeNonFixedDirectWithSSM(t, f, &fakeSSM{s: f.State})
						handle, err = d.StartPooled(ctx, "")
					}
					if err != nil {
						t.Fatalf("StartPooled failed: %v", err)
					}

					badSSM := &scriptedSSM{
						base: &fakeSSM{s: f.State},
						invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
							return tc.make(handle)
						},
					}
					// Inject badSSM onto Direct for Stop (or reopen for non-fixed).
					d.ssmClient = badSSM
					if err := d.Stop(ctx, handle); !errors.Is(err, ErrDirect) {
						t.Fatalf("expected ErrDirect for unconfirmed stop (%s), got %v", tc.name, err)
					}
					// State must remain running in memory AND on disk across restart.
					rec, err := d.SandboxInfo(handle)
					if err != nil || rec.State != string(SandboxStateRunning) {
						t.Fatalf("unconfirmed stop mutated sandbox state in memory: %+v %v", rec, err)
					}
					reopened := makeNonFixedDirectWithSSM(t, f, &fakeSSM{s: f.State})
					recDisk, err := reopened.SandboxInfo(handle)
					if err != nil || recDisk.State != string(SandboxStateRunning) {
						t.Fatalf("unconfirmed stop mutated sandbox state on disk: %+v %v", recDisk, err)
					}
				})
			}
		})
	}

	t.Run("non_fixed_refuses_stop_when_host_is_pending", func(t *testing.T) {
		f, hostID := setupPreparedFixedHostFixture(t, 1)
		d := makeNonFixedDirectWithSSM(t, f, &fakeSSM{s: f.State})
		handle, err := d.StartPooled(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		f.State.mu.Lock()
		f.State.Instances[hostID].State = &ec2types.InstanceState{Name: ec2types.InstanceStateNamePending}
		f.State.mu.Unlock()

		if err := d.Stop(ctx, handle); !errors.Is(err, ErrDirect) {
			t.Fatalf("expected ErrDirect when host is pending (not running), got %v", err)
		}
		rec, err := d.SandboxInfo(handle)
		if err != nil || rec.State != string(SandboxStateRunning) {
			t.Fatalf("expected sandbox state preserved while host pending, got %+v %v", rec, err)
		}
	})

	t.Run("real_hostagent_corrupt_state_refusal_then_operator_cleanup_recovery", func(t *testing.T) {
		f, hostID := setupPreparedFixedHostFixture(t, 1)
		runDir := t.TempDir()
		rt := &hostagent.Runtime{RunDir: runDir}

		// Start sandbox normally via fakeSSM.
		d := openFixedDirectWithSSM(t, f, &fakeSSM{s: f.State}, []string{hostID})
		handle, err := d.StartPooled(ctx, hostID)
		if err != nil {
			t.Fatal(err)
		}

		// Simulate corrupt state.json on the host for this handle.
		sbDir := filepath.Join(runDir, handle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(sbDir, "state.json")
		if err := os.WriteFile(statePath, []byte(`{"handle": corrupt`), 0o600); err != nil {
			t.Fatal(err)
		}

		var stopOut *ssm.GetCommandInvocationOutput
		d.ssmClient = &scriptedSSM{
			base: &fakeSSM{s: f.State},
			sendFn: func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
				stopOut = runRealHostAgentCommand(ctx, rt, "", in.Parameters["commands"][0])
				return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String("real-stop")}}, nil
			},
			invFn: func(context.Context, *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
				return stopOut, nil
			},
		}

		// Direct.Stop must fail closed and preserve both remote state.json and local running reservation.
		if err := d.Stop(ctx, handle); !errors.Is(err, ErrDirect) || !strings.Contains(err.Error(), hostagent.StopStageStateCorrupt) {
			t.Fatalf("expected stop_state_corrupt ErrDirect, got %v", err)
		}
		if _, err := os.Stat(statePath); err != nil {
			t.Fatalf("corrupt state.json must remain on host for operator inspection: %v", err)
		}
		if rec, err := d.SandboxInfo(handle); err != nil || rec.State != string(SandboxStateRunning) {
			t.Fatalf("ledger must keep running state after refused stop: %+v %v", rec, err)
		}

		// Simulate out-of-band operator reconciliation on the disposable host.
		if err := os.Rename(sbDir, sbDir+".retained"); err != nil {
			t.Fatal(err)
		}
		if err := d.Stop(ctx, handle); err != nil {
			t.Fatalf("expected Direct.Stop to succeed after operator cleanup, got %v", err)
		}
		if rec, err := d.SandboxInfo(handle); err != nil || rec.State != string(SandboxStateStopped) {
			t.Fatalf("expected stopped state in ledger after recovery, got %+v %v", rec, err)
		}
		// Restarting and re-attaching prepared host now succeeds because slot was cleanly confirmed stopped.
		reopened := openFixedDirectWithSSM(t, f, &fakeSSM{s: f.State}, []string{hostID})
		if _, err := reopened.StartPooled(ctx, hostID); err != nil {
			t.Fatalf("expected capacity reusable after verified stop recovery: %v", err)
		}
	})
}
