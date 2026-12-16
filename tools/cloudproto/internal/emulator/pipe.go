package emulator

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

const (
	protocolVersion  = 1
	frameHeaderBytes = 8
	maxMetaBytes     = 64 << 10
)

var (
	errFrameOversized = errors.New("emulator: frame payload exceeds limit")
	errFrameMalformed = errors.New("emulator: frame header is malformed")
	errHelperDesync   = errors.New("emulator: helper response framing mismatch")
)

type requestMeta struct {
	Version         int    `json:"v"`
	ID              uint64 `json:"id"`
	Op              string `json:"op"`
	TimeoutMS       int64  `json:"timeout_ms,omitempty"`
	Key             string `json:"key,omitempty"`
	Endpoint        string `json:"endpoint,omitempty"`
	Region          string `json:"region,omitempty"`
	Bucket          string `json:"bucket,omitempty"`
	AccessKeyID     string `json:"access_key_id,omitempty"`
	SecretAccessKey string `json:"secret_access_key,omitempty"`
	CreateBucket    bool   `json:"create_bucket,omitempty"`
}

type responseMeta struct {
	Version   int    `json:"v"`
	ID        uint64 `json:"id"`
	OK        bool   `json:"ok"`
	Code      string `json:"code,omitempty"`
	Error     string `json:"error,omitempty"`
	ReqPuts   int64  `json:"req_puts"`
	ReqGets   int64  `json:"req_gets"`
	TotalPuts int64  `json:"total_puts"`
	TotalGets int64  `json:"total_gets"`
}

type helperInitConfig struct {
	endpoint        string
	region          string
	bucket          string
	accessKeyID     string
	secretAccessKey string
	caPEM           []byte
}

func (c *helperInitConfig) clearSecrets() {
	c.accessKeyID = ""
	c.secretAccessKey = ""
	for i := range c.caPEM {
		c.caPEM[i] = 0
	}
	c.caPEM = nil
}

type helperSession struct {
	cmd       *exec.Cmd
	reqW      *os.File
	respR     *os.File
	workDir   string
	stderr    *cappedBuffer
	waitDone  chan struct{}
	nextID    uint64
	secrets   []string
	closeMu   sync.Mutex
	closed    bool
	closeOnce sync.Once
	closeErr  error
}

func startHelperSession(ctx context.Context, helperPath string, cfg helperInitConfig, createBucket bool) (*helperSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	workDir, err := os.MkdirTemp("", "rhizome-s3helper-work-*")
	if err != nil {
		return nil, fmt.Errorf("emulator: create helper work dir: %w", err)
	}
	if err := os.Chmod(workDir, 0o700); err != nil {
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("emulator: secure helper work dir: %w", err)
	}

	reqR, reqW, err := os.Pipe()
	if err != nil {
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("emulator: create request pipe: %w", err)
	}
	respR, respW, err := os.Pipe()
	if err != nil {
		_ = reqR.Close()
		_ = reqW.Close()
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("emulator: create response pipe: %w", err)
	}

	stderr := newCappedBuffer(16 << 10)
	cmd := exec.Command(helperPath)
	cmd.Dir = workDir
	cmd.Env = []string{
		"PATH=/usr/bin:/bin",
		"TMPDIR=" + workDir,
	}
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = stderr
	cmd.ExtraFiles = []*os.File{reqR, respW}

	if err := cmd.Start(); err != nil {
		_ = reqR.Close()
		_ = reqW.Close()
		_ = respR.Close()
		_ = respW.Close()
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("emulator: start s3helper: %w", err)
	}
	_ = reqR.Close()
	_ = respW.Close()

	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitDone)
	}()

	sess := &helperSession{
		cmd:      cmd,
		reqW:     reqW,
		respR:    respR,
		workDir:  workDir,
		stderr:   stderr,
		waitDone: waitDone,
		secrets:  []string{cfg.accessKeyID, cfg.secretAccessKey},
	}

	resp, _, err := sess.call(ctx, requestMeta{
		Op:              "init",
		Endpoint:        cfg.endpoint,
		Region:          cfg.region,
		Bucket:          cfg.bucket,
		AccessKeyID:     cfg.accessKeyID,
		SecretAccessKey: cfg.secretAccessKey,
		CreateBucket:    createBucket,
	}, cfg.caPEM)
	if err != nil {
		_ = sess.abort()
		return nil, fmt.Errorf("emulator: init s3helper: %w", err)
	}
	if !resp.OK {
		_ = sess.abort()
		return nil, fmt.Errorf("emulator: init s3helper (%s): %s", resp.Code, scrubSecrets(resp.Error, sess.secrets...))
	}
	return sess, nil
}

type callResult struct {
	resp    responseMeta
	payload []byte
	err     error
}

func (s *helperSession) call(ctx context.Context, meta requestMeta, payload []byte) (responseMeta, []byte, error) {
	if err := ctx.Err(); err != nil {
		return responseMeta{}, nil, err
	}

	s.nextID++
	meta.Version = protocolVersion
	meta.ID = s.nextID

	if deadline, ok := ctx.Deadline(); ok {
		rem := time.Until(deadline)
		if rem <= 0 {
			return responseMeta{}, nil, context.DeadlineExceeded
		}
		ms := rem.Milliseconds()
		if ms < 1 {
			ms = 1
		}
		meta.TimeoutMS = ms
	}

	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return responseMeta{}, nil, fmt.Errorf("emulator: encode helper request: %w", err)
	}

	resCh := make(chan callResult, 1)
	go func() {
		if err := writeFrame(s.reqW, metaBytes, payload); err != nil {
			resCh <- callResult{err: err}
			return
		}
		respBytes, respPayload, err := readFrame(s.respR, MaxCiphertextBytes)
		if err != nil {
			resCh <- callResult{err: err}
			return
		}
		var resp responseMeta
		if err := json.Unmarshal(respBytes, &resp); err != nil {
			resCh <- callResult{err: fmt.Errorf("emulator: decode helper response: %w", err)}
			return
		}
		if resp.Version != protocolVersion || resp.ID != meta.ID {
			resCh <- callResult{err: errHelperDesync}
			return
		}
		resCh <- callResult{resp: resp, payload: respPayload}
	}()

	select {
	case res := <-resCh:
		if res.err != nil {
			return responseMeta{}, nil, res.err
		}
		return res.resp, res.payload, nil
	case <-ctx.Done():
		_ = s.abort()
		<-resCh
		return responseMeta{}, nil, ctx.Err()
	}
}

func (s *helperSession) close() error {
	return s.shutdown(false)
}

func (s *helperSession) abort() error {
	return s.shutdown(true)
}

func (s *helperSession) shutdown(force bool) error {
	s.closeMu.Lock()
	alreadyClosing := s.closed
	s.closed = true
	if force {
		_ = s.reqW.Close()
		_ = s.respR.Close()
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
	}
	s.closeMu.Unlock()

	if alreadyClosing && !force {
		return s.closeErr
	}

	s.closeOnce.Do(func() {
		_ = s.reqW.Close()
		if force {
			_ = s.respR.Close()
			if s.cmd.Process != nil {
				_ = s.cmd.Process.Kill()
			}
		}

		waitLimit := 2 * time.Second
		if force {
			waitLimit = 5 * time.Second
		}

		var errs []error
		select {
		case <-s.waitDone:
		case <-time.After(waitLimit):
			_ = s.respR.Close()
			if s.cmd.Process != nil {
				_ = s.cmd.Process.Kill()
			}
			select {
			case <-s.waitDone:
			case <-time.After(2 * time.Second):
				errs = append(errs, errors.New("emulator: timed out reaping s3helper"))
			}
		}

		_ = s.respR.Close()
		if err := os.RemoveAll(s.workDir); err != nil {
			errs = append(errs, fmt.Errorf("emulator: remove helper work dir: %w", err))
		}
		s.closeErr = errors.Join(errs...)
	})
	return s.closeErr
}

func readFrame(r io.Reader, maxPayload uint32) ([]byte, []byte, error) {
	var header [frameHeaderBytes]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, nil, err
	}
	metaLen := binary.BigEndian.Uint32(header[0:4])
	payloadLen := binary.BigEndian.Uint32(header[4:8])
	if metaLen == 0 || metaLen > maxMetaBytes {
		return nil, nil, errFrameMalformed
	}
	if payloadLen > maxPayload {
		return nil, nil, errFrameOversized
	}
	meta := make([]byte, metaLen)
	if _, err := io.ReadFull(r, meta); err != nil {
		return nil, nil, err
	}
	if payloadLen == 0 {
		return meta, nil, nil
	}
	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, nil, err
	}
	return meta, payload, nil
}

func writeFrame(w io.Writer, meta []byte, payload []byte) error {
	if len(meta) == 0 || len(meta) > maxMetaBytes {
		return errFrameMalformed
	}
	if len(payload) > MaxCiphertextBytes {
		return errFrameOversized
	}
	buf := make([]byte, frameHeaderBytes+len(meta))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(meta)))
	binary.BigEndian.PutUint32(buf[4:8], uint32(len(payload)))
	copy(buf[frameHeaderBytes:], meta)
	if err := writeAll(w, buf); err != nil {
		return err
	}
	if len(payload) > 0 {
		return writeAll(w, payload)
	}
	return nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
