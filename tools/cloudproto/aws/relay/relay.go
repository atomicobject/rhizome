package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"
)

type relayState int

const (
	stateBooting relayState = iota
	stateBinding
	stateServing
	stateStopped
)

type relayConfig struct {
	vault           vaultID
	bindTimeout     time.Duration
	idleTimeout     time.Duration
	exchangeTimeout time.Duration
	maxLifetime     time.Duration
	maxFrames       uint64
	maxBootRebinds  int
	pollInitial     time.Duration
	pollMax         time.Duration
	bindPollMax     time.Duration
	logf            func(string, ...any)
}

func (c relayConfig) withDefaults() relayConfig {
	if c.bindTimeout <= 0 {
		c.bindTimeout = 2 * time.Minute
	}
	if c.idleTimeout <= 0 {
		c.idleTimeout = 15 * time.Minute
	}
	if c.exchangeTimeout <= 0 {
		c.exchangeTimeout = 2 * time.Minute
	}
	if c.maxLifetime <= 0 {
		c.maxLifetime = 2 * time.Hour
	}
	if c.maxFrames == 0 {
		c.maxFrames = 10000
	}
	if c.maxBootRebinds <= 0 {
		c.maxBootRebinds = 16
	}
	if c.pollInitial <= 0 {
		c.pollInitial = 25 * time.Millisecond
	}
	if c.pollMax <= 0 {
		c.pollMax = 250 * time.Millisecond
	}
	if c.bindPollMax <= 0 {
		c.bindPollMax = 500 * time.Millisecond
	}
	if c.pollInitial > c.pollMax {
		c.pollInitial = c.pollMax
	}
	if c.pollInitial > c.bindPollMax {
		c.bindPollMax = c.pollInitial
	}
	if c.logf == nil {
		c.logf = func(string, ...any) {}
	}
	return c
}

type relayRunner struct {
	cfg     relayConfig
	store   mailboxStore
	backend frameBackend
	state   relayState
}

func newRelayRunner(cfg relayConfig, store mailboxStore, backend frameBackend) *relayRunner {
	return &relayRunner{
		cfg:     cfg.withDefaults(),
		store:   store,
		backend: backend,
		state:   stateBooting,
	}
}

func (r *relayRunner) Run(ctx context.Context) error {
	lifeCtx, cancelLife := context.WithTimeout(ctx, r.cfg.maxLifetime)
	defer cancelLife()
	defer func() {
		r.state = stateStopped
	}()

	challenge, relayNonce, firstRaw, firstPolls, err := r.bindAndReceiveFirst(lifeCtx)
	if err != nil {
		if ctx.Err() != nil {
			r.cfg.logf("stopped reason=canceled requests=%d", r.store.RequestCount())
			return nil
		}
		return err
	}

	r.state = stateServing
	r.cfg.logf("bound vault=%s requests=%d", r.cfg.vault, r.store.RequestCount())

	rawPayload := firstRaw
	inPolls := firstPolls

	for seq := uint64(1); seq <= r.cfg.maxFrames; seq++ {
		if seq > 1 {
			var pollErr error
			rawPayload, inPolls, pollErr = r.pollNextInbound(lifeCtx, challenge, relayNonce, seq)
			if pollErr != nil {
				if errors.Is(pollErr, errIdleExpired) || ctx.Err() != nil {
					r.cfg.logf("stopped reason=idle_or_canceled frames=%d requests=%d", seq-1, r.store.RequestCount())
					return nil
				}
				return pollErr
			}
		}

		if err := r.handleFrame(lifeCtx, challenge, relayNonce, seq, rawPayload, inPolls); err != nil {
			if ctx.Err() != nil {
				r.cfg.logf("stopped reason=canceled frames=%d requests=%d", seq-1, r.store.RequestCount())
				return nil
			}
			return err
		}
	}

	r.cfg.logf("stopped reason=max_frames frames=%d requests=%d", r.cfg.maxFrames, r.store.RequestCount())
	return nil
}

var errIdleExpired = errors.New("idle timeout reached")

func (r *relayRunner) bindAndReceiveFirst(ctx context.Context) (hexNonce, hexNonce, []byte, int, error) {
	bindCtx, cancelBind := context.WithTimeout(ctx, r.cfg.bindTimeout)
	defer cancelBind()

	r.state = stateBooting
	challenge, err := r.pollInitialBoot(bindCtx)
	if err != nil {
		return "", "", nil, 0, err
	}

	r.state = stateBinding
	relayNonce, err := r.announceHello(bindCtx, challenge)
	if err != nil {
		return "", "", nil, 0, err
	}

	rebinds := 0
	polls := 0
	backoff := r.cfg.pollInitial
	for {
		polls++
		raw, err := r.store.GetInbound(bindCtx, challenge, relayNonce, 1)
		if err == nil {
			return challenge, relayNonce, raw, polls, nil
		}
		if !errors.Is(err, errNotFound) {
			return "", "", nil, polls, err
		}

		bootBytes, bootErr := r.store.GetBoot(bindCtx)
		if bootErr == nil {
			nextChallenge, parseErr := parseBootDoc(bootBytes, r.cfg.vault)
			if parseErr != nil {
				return "", "", nil, polls, parseErr
			}
			if nextChallenge != challenge {
				rebinds++
				if rebinds > r.cfg.maxBootRebinds {
					return "", "", nil, polls, errors.New("boot rebind limit exceeded")
				}
				challenge = nextChallenge
				relayNonce, err = r.announceHello(bindCtx, challenge)
				if err != nil {
					return "", "", nil, polls, err
				}
				backoff = r.cfg.pollInitial
				continue
			}
		} else if !errors.Is(bootErr, errNotFound) {
			return "", "", nil, polls, bootErr
		}

		if err := sleepWithContext(bindCtx, backoff); err != nil {
			return "", "", nil, polls, errors.New("bind timed out waiting for first frame")
		}
		backoff = nextBackoff(backoff, r.cfg.bindPollMax)
	}
}

func (r *relayRunner) pollInitialBoot(ctx context.Context) (hexNonce, error) {
	backoff := r.cfg.pollInitial
	for {
		data, err := r.store.GetBoot(ctx)
		if err == nil {
			return parseBootDoc(data, r.cfg.vault)
		}
		if !errors.Is(err, errNotFound) {
			return "", err
		}
		if err := sleepWithContext(ctx, backoff); err != nil {
			return "", errors.New("timed out waiting for boot challenge")
		}
		backoff = nextBackoff(backoff, r.cfg.bindPollMax)
	}
}

func (r *relayRunner) announceHello(ctx context.Context, challenge hexNonce) (hexNonce, error) {
	relayNonce, err := newRandomNonce()
	if err != nil {
		return "", err
	}
	doc := helloDoc{
		V:          protocolVersion,
		Vault:      string(r.cfg.vault),
		Challenge:  string(challenge),
		RelayNonce: string(relayNonce),
	}
	payload, err := marshalCompactJSON(doc)
	if err != nil {
		return "", errors.New("encode hello document failed")
	}
	if err := r.store.PutHello(ctx, challenge, payload); err != nil {
		return "", err
	}
	return relayNonce, nil
}

func (r *relayRunner) pollNextInbound(ctx context.Context, challenge, relayNonce hexNonce, seq uint64) ([]byte, int, error) {
	idleCtx, cancelIdle := context.WithTimeout(ctx, r.cfg.idleTimeout)
	defer cancelIdle()

	polls := 0
	backoff := r.cfg.pollInitial
	for {
		polls++
		raw, err := r.store.GetInbound(idleCtx, challenge, relayNonce, seq)
		if err == nil {
			return raw, polls, nil
		}
		if !errors.Is(err, errNotFound) {
			if idleCtx.Err() != nil && ctx.Err() == nil {
				return nil, polls, errIdleExpired
			}
			return nil, polls, err
		}
		if err := sleepWithContext(idleCtx, backoff); err != nil {
			if ctx.Err() == nil {
				return nil, polls, errIdleExpired
			}
			return nil, polls, ctx.Err()
		}
		backoff = nextBackoff(backoff, r.cfg.pollMax)
	}
}

func (r *relayRunner) handleFrame(ctx context.Context, challenge, relayNonce hexNonce, seq uint64, rawPayload []byte, inPolls int) error {
	exCtx, cancelEx := context.WithTimeout(ctx, r.cfg.exchangeTimeout)
	defer cancelEx()

	relayStart := time.Now()
	inFrame, err := parseInboundEnvelope(rawPayload, r.cfg.vault, challenge, relayNonce, seq)
	if err != nil {
		return err
	}

	pieces, err := planFramePieces(inFrame.frame, inFrame.refs)
	if err != nil {
		return err
	}

	var openDur time.Duration
	openStreams := make([]objectStream, 0, len(inFrame.refs))
	defer func() {
		for _, st := range openStreams {
			if st.body != nil {
				_ = st.body.Close()
			}
		}
	}()

	for _, piece := range pieces {
		if piece.ref == nil {
			continue
		}
		t0 := time.Now()
		stream, err := r.store.OpenObject(exCtx, piece.ref.digest)
		openDur += time.Since(t0)
		if err != nil {
			return err
		}
		if stream.hasLength && stream.contentLength != piece.ref.size {
			_ = stream.body.Close()
			return errors.New("referenced object size mismatch")
		}
		openStreams = append(openStreams, stream)
	}

	var (
		streamReadDur time.Duration
		totalObjBytes int64
		objCount      int
		writeEnd      time.Time
	)

	replyFrame, err := r.backend.Exchange(exCtx, func(w io.Writer) error {
		streamIdx := 0
		buf := make([]byte, streamBufBytes)
		for _, piece := range pieces {
			if piece.ref == nil {
				if _, err := w.Write(piece.literal); err != nil {
					return errors.New("write frame fragment to backend failed")
				}
				continue
			}
			stream := openStreams[streamIdx]
			streamIdx++

			if _, err := w.Write([]byte{'"'}); err != nil {
				return errors.New("write opening quote to backend failed")
			}
			n, readDur, err := streamVerifiedBase64(w, stream.body, piece.ref.digest, piece.ref.size, buf)
			streamReadDur += readDur
			if err != nil {
				return err
			}
			totalObjBytes += n
			objCount++
			if _, err := w.Write([]byte{'"'}); err != nil {
				return errors.New("write closing quote to backend failed")
			}
		}
		if _, err := w.Write([]byte{'\n'}); err != nil {
			return errors.New("write frame newline to backend failed")
		}
		writeEnd = time.Now()
		return nil
	})
	if err != nil {
		return err
	}

	guestDur := time.Duration(0)
	if !writeEnd.IsZero() {
		guestDur = time.Since(writeEnd)
	}

	out := outEnvelope{
		V:          protocolVersion,
		Vault:      string(r.cfg.vault),
		Challenge:  string(challenge),
		RelayNonce: string(relayNonce),
		Seq:        seq,
		Frame:      json.RawMessage(replyFrame),
		Metrics: &relayMetrics{
			ObjectFetchMS: durationMS(openDur + streamReadDur),
			ObjectBytes:   totalObjBytes,
			ObjectCount:   objCount,
			GuestMS:       durationMS(guestDur),
			RelayTotalMS:  durationMS(time.Since(relayStart)),
			InPolls:       inPolls,
		},
	}
	outBytes, err := marshalCompactJSON(out)
	if err != nil {
		return errors.New("encode outbound envelope failed")
	}
	if len(outBytes) > maxMailBytes {
		return errors.New("outbound envelope exceeds size limit")
	}
	if err := r.store.PutOutbound(exCtx, challenge, relayNonce, seq, outBytes); err != nil {
		return err
	}
	return nil
}

func streamVerifiedBase64(w io.Writer, src io.Reader, expectedDigest objectDigest, expectedSize int64, buf []byte) (int64, time.Duration, error) {
	hasher := sha256.New()
	b64Enc := base64.NewEncoder(base64.StdEncoding, w)
	limited := io.LimitReader(src, expectedSize+1)

	var (
		total   int64
		readDur time.Duration
	)
	for {
		t0 := time.Now()
		n, readErr := limited.Read(buf)
		readDur += time.Since(t0)
		if n > 0 {
			total += int64(n)
			if total > expectedSize {
				return total, readDur, errors.New("referenced object exceeds declared size")
			}
			_, _ = hasher.Write(buf[:n])
			if _, err := b64Enc.Write(buf[:n]); err != nil {
				return total, readDur, errors.New("write object chunk to backend failed")
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return total, readDur, errors.New("read S3 object stream failed")
		}
	}

	if total != expectedSize {
		return total, readDur, errors.New("referenced object shorter than declared size")
	}
	if err := b64Enc.Close(); err != nil {
		return total, readDur, errors.New("finalize base64 stream failed")
	}
	actualDigest := hex.EncodeToString(hasher.Sum(nil))
	if actualDigest != string(expectedDigest) {
		return total, readDur, errors.New("referenced object sha256 mismatch")
	}
	return total, readDur, nil
}

func marshalCompactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func nextBackoff(cur, maxVal time.Duration) time.Duration {
	next := cur * 2
	if next > maxVal {
		return maxVal
	}
	return next
}

func durationMS(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000.0
}
