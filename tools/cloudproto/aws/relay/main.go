package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type cliConfig struct {
	pooled          bool
	vault           vaultID
	issuer          issuerHex
	bucket          bucketName
	region          regionName
	socketPath      string
	vsockPort       uint32
	objectsDir      string
	objectPrefix    string
	guestBin        string
	tmpDir          string
	mmapCapBytes    int64
	loopback        *loopbackEndpoint
	bindTimeout     time.Duration
	idleTimeout     time.Duration
	exchangeTimeout time.Duration
	maxLifetime     time.Duration
	s3CallTimeout   time.Duration
	maxRequests     int64
	maxFrames       uint64
	pollInitial     time.Duration
	pollMax         time.Duration
	socketDialWait  time.Duration
}

func parseCLIArgs(args []string) (cliConfig, error) {
	fs := flag.NewFlagSet("relay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		pooled          bool
		rawVault        string
		rawIssuer       string
		rawBucket       string
		rawRegion       string
		socketPath      string
		rawVsockPort    uint
		objectsDir      string
		rawObjectPrefix string
		guestBin        string
		tmpDir          string
		mmapCapBytes    int64
		rawS3Endpoint   string
		bindTimeout     time.Duration
		idleTimeout     time.Duration
		exchangeTO      time.Duration
		maxLifetime     time.Duration
		s3CallTimeout   time.Duration
		maxRequests     int64
		maxFrames       uint64
		pollInitial     time.Duration
		pollMax         time.Duration
		socketWait      time.Duration
	)

	fs.BoolVar(&pooled, "pooled", false, "persistent bidirectional framed relay over stdin/stdout to one guest")
	fs.StringVar(&rawVault, "vault", "", "opaque vault identifier (v1 mailbox mode only)")
	fs.StringVar(&rawIssuer, "issuer", "", "pinned issuer public key hex (v1 mailbox mode only)")
	fs.StringVar(&rawBucket, "bucket", "", "S3 bucket name")
	fs.StringVar(&rawRegion, "region", "", "AWS region")
	fs.StringVar(&socketPath, "socket", "", "Unix stream socket path to guest or Firecracker vsock UDS")
	fs.UintVar(&rawVsockPort, "vsock-port", 0, "Firecracker vsock port for CONNECT handshake on --socket (--pooled only)")
	fs.StringVar(&objectsDir, "objects", "", "private local directory of immutable sha256 objects (--pooled only)")
	fs.StringVar(&rawObjectPrefix, "object-prefix", "", "S3 key prefix for immutable sha256 objects (--pooled only)")
	fs.StringVar(&guestBin, "guest-bin", "/cloudguest", "guest executable path for ECS mode")
	fs.StringVar(&tmpDir, "tmp-dir", "/tmp", "isolated temporary directory for child guest")
	fs.Int64Var(&mmapCapBytes, "mmap-cap", 0, "SQLite mmap cap in bytes passed via RHIZOME_SQLITE_MMAP_SIZE")
	fs.StringVar(&rawS3Endpoint, "s3-endpoint", "", "loopback S3 endpoint URL for local testing")
	fs.DurationVar(&bindTimeout, "bind-timeout", 2*time.Minute, "maximum wait for initial launch bind")
	fs.DurationVar(&idleTimeout, "idle-timeout", 15*time.Minute, "maximum idle wait between frames")
	fs.DurationVar(&exchangeTO, "exchange-timeout", 2*time.Minute, "maximum duration for a single frame exchange")
	fs.DurationVar(&maxLifetime, "max-lifetime", 2*time.Hour, "hard relay process lifetime limit")
	fs.DurationVar(&s3CallTimeout, "s3-call-timeout", 30*time.Second, "timeout per S3 request")
	fs.Int64Var(&maxRequests, "max-requests", 12000, "maximum total S3 requests per relay process")
	fs.Uint64Var(&maxFrames, "max-frames", 10000, "maximum frames processed per relay process")
	fs.DurationVar(&pollInitial, "poll-initial", 25*time.Millisecond, "initial mailbox poll interval")
	fs.DurationVar(&pollMax, "poll-max", 250*time.Millisecond, "maximum bound mailbox poll interval")
	fs.DurationVar(&socketWait, "socket-dial-timeout", 30*time.Second, "maximum wait to connect --socket")

	if err := fs.Parse(args); err != nil {
		return cliConfig{}, errors.New("invalid command-line flags")
	}
	if fs.NArg() != 0 {
		return cliConfig{}, errors.New("unexpected positional arguments")
	}

	setFlags := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		setFlags[f.Name] = true
	})

	if maxRequests <= 0 {
		return cliConfig{}, errors.New("max-requests must be positive")
	}
	if maxFrames == 0 {
		return cliConfig{}, errors.New("max-frames must be positive")
	}
	if bindTimeout <= 0 || idleTimeout <= 0 || exchangeTO <= 0 || maxLifetime <= 0 || s3CallTimeout <= 0 || pollInitial <= 0 || pollMax <= 0 || socketWait <= 0 {
		return cliConfig{}, errors.New("all timeouts and poll intervals must be positive")
	}

	if pooled {
		for _, forbidden := range []string{"vault", "issuer", "guest-bin", "tmp-dir", "mmap-cap", "bind-timeout", "exchange-timeout", "poll-initial", "poll-max"} {
			if setFlags[forbidden] {
				return cliConfig{}, fmt.Errorf("--%s is not permitted in --pooled mode", forbidden)
			}
		}
		if socketPath == "" {
			return cliConfig{}, errors.New("--socket is required in --pooled mode")
		}
		if uint64(rawVsockPort) > 0xFFFFFFFF {
			return cliConfig{}, errors.New("--vsock-port out of uint32 range")
		}
		if setFlags["vsock-port"] && rawVsockPort == 0 {
			return cliConfig{}, errors.New("--vsock-port must be positive when specified")
		}
		if setFlags["objects"] && objectsDir == "" {
			return cliConfig{}, errors.New("--objects must not be empty")
		}
		if objectsDir != "" && (setFlags["bucket"] || setFlags["region"] || setFlags["object-prefix"] || setFlags["s3-endpoint"]) {
			return cliConfig{}, errors.New("--objects cannot be combined with S3 flags in --pooled mode")
		}

		var (
			bucket       bucketName
			region       regionName
			objectPrefix string
			loopback     *loopbackEndpoint
		)
		if setFlags["bucket"] || setFlags["region"] || setFlags["object-prefix"] || setFlags["s3-endpoint"] {
			var err error
			bucket, err = parseBucketName(rawBucket)
			if err != nil {
				return cliConfig{}, err
			}
			region, err = parseRegionName(rawRegion)
			if err != nil {
				return cliConfig{}, err
			}
			objectPrefix, err = parseObjectPrefix(rawObjectPrefix)
			if err != nil {
				return cliConfig{}, err
			}
			if rawS3Endpoint != "" {
				ep, err := parseLoopbackEndpoint(rawS3Endpoint)
				if err != nil {
					return cliConfig{}, err
				}
				loopback = &ep
			}
		}

		return cliConfig{
			pooled:         true,
			bucket:         bucket,
			region:         region,
			socketPath:     socketPath,
			vsockPort:      uint32(rawVsockPort),
			objectsDir:     objectsDir,
			objectPrefix:   objectPrefix,
			loopback:       loopback,
			idleTimeout:    idleTimeout,
			maxLifetime:    maxLifetime,
			s3CallTimeout:  s3CallTimeout,
			maxRequests:    maxRequests,
			maxFrames:      maxFrames,
			socketDialWait: socketWait,
		}, nil
	}

	for _, pooledOnly := range []string{"objects", "vsock-port", "object-prefix"} {
		if setFlags[pooledOnly] {
			return cliConfig{}, fmt.Errorf("--%s requires --pooled", pooledOnly)
		}
	}

	vault, err := parseVaultID(rawVault)
	if err != nil {
		return cliConfig{}, err
	}
	issuer, err := parseIssuerHex(rawIssuer)
	if err != nil {
		return cliConfig{}, err
	}
	bucket, err := parseBucketName(rawBucket)
	if err != nil {
		return cliConfig{}, err
	}
	region, err := parseRegionName(rawRegion)
	if err != nil {
		return cliConfig{}, err
	}
	if mmapCapBytes < 0 || mmapCapBytes > maxMmapCapBytes {
		return cliConfig{}, errors.New("mmap-cap must be between 0 and 67108864 bytes")
	}
	if pollInitial > pollMax {
		return cliConfig{}, errors.New("poll-initial cannot exceed poll-max")
	}

	var loopback *loopbackEndpoint
	if rawS3Endpoint != "" {
		ep, err := parseLoopbackEndpoint(rawS3Endpoint)
		if err != nil {
			return cliConfig{}, err
		}
		loopback = &ep
	}

	return cliConfig{
		vault:           vault,
		issuer:          issuer,
		bucket:          bucket,
		region:          region,
		socketPath:      socketPath,
		guestBin:        guestBin,
		tmpDir:          tmpDir,
		mmapCapBytes:    mmapCapBytes,
		loopback:        loopback,
		bindTimeout:     bindTimeout,
		idleTimeout:     idleTimeout,
		exchangeTimeout: exchangeTO,
		maxLifetime:     maxLifetime,
		s3CallTimeout:   s3CallTimeout,
		maxRequests:     maxRequests,
		maxFrames:       maxFrames,
		pollInitial:     pollInitial,
		pollMax:         pollMax,
		socketDialWait:  socketWait,
	}, nil
}

func runCLI(ctx context.Context, args []string, logOut io.Writer) error {
	return runCLIWithIO(ctx, args, os.Stdin, os.Stdout, logOut)
}

func runCLIWithIO(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, logOut io.Writer) error {
	cfg, err := parseCLIArgs(args)
	if err != nil {
		return err
	}
	logf := func(format string, a ...any) {
		if logOut != nil {
			_, _ = fmt.Fprintf(logOut, "relay: "+format+"\n", a...)
		}
	}

	if cfg.pooled {
		return runPooledCLI(ctx, cfg, stdin, stdout, logf)
	}

	creds, err := buildCredentialsProvider(credentialOptions{})
	if err != nil {
		return err
	}
	store, err := newS3MailboxStore(s3StoreConfig{
		bucket:           cfg.bucket,
		region:           cfg.region,
		vault:            cfg.vault,
		creds:            creds,
		loopback:         cfg.loopback,
		maxTotalRequests: cfg.maxRequests,
		callTimeout:      cfg.s3CallTimeout,
	})
	if err != nil {
		return err
	}
	defer store.Close()

	var backend frameBackend
	var childExited <-chan struct{}
	mode := "child"
	if cfg.socketPath != "" {
		mode = "socket"
		dialCtx, cancelDial := context.WithTimeout(ctx, cfg.socketDialWait)
		backend, err = dialSocketBackend(dialCtx, cfg.socketPath)
		cancelDial()
		if err != nil {
			return err
		}
	} else {
		cb, startErr := startChildBackend(childBackendConfig{
			guestBin:     cfg.guestBin,
			vault:        cfg.vault,
			issuer:       cfg.issuer,
			tmpDir:       cfg.tmpDir,
			mmapCapBytes: cfg.mmapCapBytes,
		})
		if startErr != nil {
			return startErr
		}
		backend = cb
		childExited = cb.Exited()
	}
	defer func() { _ = backend.Close() }()

	runCtx, cancelRun := context.WithCancelCause(ctx)
	defer cancelRun(nil)
	if childExited != nil {
		watchStop := make(chan struct{})
		defer close(watchStop)
		go func() {
			select {
			case <-childExited:
				cancelRun(errors.New("guest process exited unexpectedly"))
			case <-watchStop:
			}
		}()
	}

	logf("started vault=%s mode=%s", cfg.vault, mode)
	runner := newRelayRunner(relayConfig{
		vault:           cfg.vault,
		bindTimeout:     cfg.bindTimeout,
		idleTimeout:     cfg.idleTimeout,
		exchangeTimeout: cfg.exchangeTimeout,
		maxLifetime:     cfg.maxLifetime,
		maxFrames:       cfg.maxFrames,
		pollInitial:     cfg.pollInitial,
		pollMax:         cfg.pollMax,
		bindPollMax:     max(cfg.pollMax, 250*time.Millisecond),
		logf:            logf,
	}, store, backend)
	err = runner.Run(runCtx)
	if err == nil && ctx.Err() == nil {
		if cause := context.Cause(runCtx); cause != nil && !errors.Is(cause, context.Canceled) {
			return cause
		}
	}
	return err
}

func runPooledCLI(ctx context.Context, cfg cliConfig, stdin io.Reader, stdout io.Writer, logf func(string, ...any)) error {
	var objStore pooledObjectStore
	storeKind := "none"
	switch {
	case cfg.objectsDir != "":
		storeKind = "local"
		ls, err := newLocalObjectStore(cfg.objectsDir)
		if err != nil {
			return err
		}
		defer func() { _ = ls.Close() }()
		objStore = ls
	case cfg.bucket != "":
		storeKind = "s3"
		creds, err := buildCredentialsProvider(credentialOptions{})
		if err != nil {
			return err
		}
		ss, err := newPooledS3ObjectStore(pooledS3StoreConfig{
			bucket:           cfg.bucket,
			region:           cfg.region,
			objectPrefix:     cfg.objectPrefix,
			creds:            creds,
			loopback:         cfg.loopback,
			maxTotalRequests: cfg.maxRequests,
			callTimeout:      cfg.s3CallTimeout,
		})
		if err != nil {
			return err
		}
		defer func() { _ = ss.Close() }()
		objStore = ss
	}

	dialCtx, cancelDial := context.WithTimeout(ctx, cfg.socketDialWait)
	conn, err := dialPooledGuest(dialCtx, cfg.socketPath, cfg.vsockPort)
	cancelDial()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	logf("started mode=pooled vsock_port=%d store=%s", cfg.vsockPort, storeKind)
	return runPooledRelay(ctx, pooledRelayConfig{
		idleTimeout: cfg.idleTimeout,
		maxLifetime: cfg.maxLifetime,
		maxFrames:   cfg.maxFrames,
		logf:        logf,
	}, stdin, stdout, conn, objStore)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runCLI(ctx, os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "relay: fatal: %v\n", err)
		os.Exit(1)
	}
}
