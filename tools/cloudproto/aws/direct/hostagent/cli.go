package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func writeJSONLine(w io.Writer, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		_, _ = io.WriteString(w, `{"ok":false,"error":"marshal_error"}`+"\n")
		return
	}
	_, _ = w.Write(append(data, '\n'))
}

func writeRedactedError(w io.Writer, err error) int {
	var startErr *StartError
	if errors.As(err, &startErr) {
		writeJSONLine(w, map[string]any{"ok": false, "error": startErr.Stage})
		return 1
	}
	var stopErr *StopError
	if errors.As(err, &stopErr) {
		writeJSONLine(w, map[string]any{"ok": false, "error": stopErr.Stage})
		return 1
	}
	writeJSONLine(w, map[string]any{"ok": false, "error": "hostagent_error"})
	return 1
}

func writeStartError(w io.Writer, handle string, err error) int {
	var startErr *StartError
	if errors.As(err, &startErr) {
		doc := map[string]any{"ok": false, "error": startErr.Stage}
		if startErr.PreBoot && IsPreBootStartStage(startErr.Stage) && ValidateHandle(handle) == nil {
			doc["handle"] = handle
			doc["firecracker_started"] = false
		}
		writeJSONLine(w, doc)
		return 1
	}
	writeJSONLine(w, map[string]any{"ok": false, "error": "hostagent_error"})
	return 1
}

func RunCLI(ctx context.Context, rt *Runtime, args []string, stdout io.Writer) int {
	if rt == nil {
		rt = DefaultRuntime()
	}
	if len(args) == 0 {
		return 2
	}
	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "preflight":
		return runPreflightCLI(ctx, rt, rest, stdout)
	case "start":
		return runStartCLI(ctx, rt, rest, stdout)
	case "start-pooled":
		return runStartPooledCLI(ctx, rt, rest, stdout)
	case "stop":
		return runStopCLI(rt, rest, stdout)
	case "cleanup":
		return runCleanupCLI(rt, rest, stdout)
	case "health":
		return runHealthCLI(ctx, rt, rest, stdout)
	case "bridge":
		return runBridgeCLI(ctx, rest)
	case "fetch":
		return runFetchCLI(ctx, rt, rest, stdout)
	default:
		return 2
	}
}

func runPreflightCLI(ctx context.Context, rt *Runtime, args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("preflight", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("config", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *cfgPath == "" {
		return 2
	}
	raw, err := os.ReadFile(*cfgPath)
	if err != nil {
		return writeRedactedError(stdout, err)
	}
	var cfg HostConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return writeRedactedError(stdout, err)
	}
	report := rt.RunPreflight(ctx, cfg, true)
	writeJSONLine(stdout, report)
	if report.OK {
		return 0
	}
	return 1
}

func runStartCLI(ctx context.Context, rt *Runtime, args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	hostCfg := fs.String("host-config", DefaultHostConfigPath, "")
	handle := fs.String("handle", "", "")
	vault := fs.String("vault", "", "")
	issuer := fs.String("issuer", "", "")
	eifKey := fs.String("eif-s3-key", "", "")
	eifSHA := fs.String("eif-sha256", "", "")
	memMiB := fs.Int("mem-mib", 0, "")
	vcpuCount := fs.Int("vcpu-count", 0, "")
	cpuOC := fs.Int("cpu-overcommit", 0, "")
	bucket := fs.String("bucket", "", "")
	region := fs.String("region", "", "")
	bootTimeoutSec := fs.Float64("boot-timeout", 30.0, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *handle == "" || *vault == "" || *issuer == "" || *eifKey == "" || *eifSHA == "" || *memMiB <= 0 || *vcpuCount <= 0 || *bucket == "" || *region == "" || (*cpuOC != 0 && *cpuOC != 1) {
		return 2
	}
	res, err := rt.StartSandbox(ctx, StartRequest{
		HostConfigPath: *hostCfg,
		Handle:         *handle,
		Vault:          *vault,
		Issuer:         *issuer,
		EIFS3Key:       *eifKey,
		EIFSHA256:      *eifSHA,
		MemMiB:         *memMiB,
		VCPUCount:      *vcpuCount,
		CPUOvercommit:  *cpuOC == 1,
		Bucket:         *bucket,
		Region:         *region,
		BootTimeout:    time.Duration(*bootTimeoutSec * float64(time.Second)),
	})
	if err != nil {
		return writeStartError(stdout, *handle, err)
	}
	writeJSONLine(stdout, res)
	return 0
}

func runStartPooledCLI(ctx context.Context, rt *Runtime, args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("start-pooled", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	hostCfg := fs.String("host-config", DefaultHostConfigPath, "")
	handle := fs.String("handle", "", "")
	eifPath := fs.String("eif-path", "", "")
	eifKey := fs.String("eif-s3-key", "", "")
	eifSHA := fs.String("eif-sha256", "", "")
	memMiB := fs.Int("mem-mib", 0, "")
	vcpuCount := fs.Int("vcpu-count", 0, "")
	cpuOC := fs.Int("cpu-overcommit", 0, "")
	bucket := fs.String("bucket", "", "")
	region := fs.String("region", "", "")
	bootTimeoutSec := fs.Float64("boot-timeout", 30.0, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *handle == "" || *eifSHA == "" || *memMiB <= 0 || *vcpuCount <= 0 || (*cpuOC != 0 && *cpuOC != 1) {
		return 2
	}
	res, err := rt.StartPooledSandbox(ctx, StartPooledRequest{
		HostConfigPath: *hostCfg,
		Handle:         *handle,
		EIFPath:        *eifPath,
		EIFS3Key:       *eifKey,
		EIFSHA256:      *eifSHA,
		MemMiB:         *memMiB,
		VCPUCount:      *vcpuCount,
		CPUOvercommit:  *cpuOC == 1,
		Bucket:         *bucket,
		Region:         *region,
		BootTimeout:    time.Duration(*bootTimeoutSec * float64(time.Second)),
	})
	if err != nil {
		return writeStartError(stdout, *handle, err)
	}
	writeJSONLine(stdout, res)
	return 0
}

func runStopCLI(rt *Runtime, args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	handle := fs.String("handle", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *handle == "" {
		return 2
	}
	res, err := rt.StopSandbox(*handle)
	if err != nil {
		return writeRedactedError(stdout, err)
	}
	writeJSONLine(stdout, res)
	return 0
}

func runCleanupCLI(rt *Runtime, args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("cleanup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	handle := fs.String("handle", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *handle == "" {
		return 2
	}
	res, err := rt.CleanupSandbox(*handle)
	if err != nil {
		return writeRedactedError(stdout, err)
	}
	writeJSONLine(stdout, res)
	return 0
}

func runHealthCLI(ctx context.Context, rt *Runtime, args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	handle := fs.String("handle", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *handle == "" {
		return 2
	}
	res, err := rt.HealthSandbox(ctx, *handle)
	if err != nil {
		return writeRedactedError(stdout, err)
	}
	writeJSONLine(stdout, res)
	return 0
}

func runBridgeCLI(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("bridge", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	vsockUDS := fs.String("vsock-uds", "", "")
	vsockPort := fs.Int("vsock-port", VsockDataPort, "")
	listenSock := fs.String("listen-sock", "", "")
	maxLine := fs.Int("max-line-bytes", DefaultMaxLineBytes, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *vsockUDS == "" || *listenSock == "" {
		return 2
	}
	bridge := NewVsockUnixBridge(*vsockUDS, *vsockPort, *listenSock, *maxLine, 5*time.Second)
	if err := bridge.Bind(); err != nil {
		return 1
	}
	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := bridge.Serve(sigCtx); err != nil {
		return 1
	}
	return 0
}

func runFetchCLI(ctx context.Context, rt *Runtime, args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("fetch", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	region := fs.String("region", "", "")
	bucket := fs.String("bucket", "", "")
	key := fs.String("key", "", "")
	dest := fs.String("dest", "", "")
	sha := fs.String("sha256", "", "")
	modeStr := fs.String("mode", "0600", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *region == "" || *bucket == "" || *key == "" || *dest == "" || *sha == "" {
		return 2
	}
	parsedMode, err := strconv.ParseUint(*modeStr, 8, 32)
	if err != nil {
		return 2
	}
	res, err := rt.FetchArtifact(ctx, FetchRequest{
		Bucket:         *bucket,
		Region:         *region,
		Key:            *key,
		Dest:           *dest,
		ExpectedSHA256: *sha,
		Mode:           os.FileMode(parsedMode),
	})
	if err != nil {
		return writeRedactedError(stdout, err)
	}
	writeJSONLine(stdout, res)
	return 0
}
