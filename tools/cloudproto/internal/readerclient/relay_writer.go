package readerclient

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"sync"
)

const (
	owStateHeader      uint8 = 0
	owStatePassthrough uint8 = 1
	owStateCandidate   uint8 = 2

	smallCandidateBufBytes = 16 << 20
)

type ObjectWriterStats struct {
	PublishWrites     int64
	PublishDedupHits  int64
	SubstitutedFrames int64
	SubstitutedBytes  int64
	PassthroughFrames int64
}

type ObjectWriterOption func(*owConfig)

type owConfig struct {
	maxFrameBytes  int
	maxObjectBytes int
}

func WithMaxFrameBytes(n int) ObjectWriterOption {
	return func(c *owConfig) { c.maxFrameBytes = n }
}

func WithMaxObjectBytes(n int) ObjectWriterOption {
	return func(c *owConfig) { c.maxObjectBytes = n }
}

// ObjectWriter wraps a Go relay --pooled stdin stream and replaces matching raw
// framed snapshots with 44-byte opaque object references.
type ObjectWriter struct {
	stream          io.WriteCloser
	closeStreamOnce sync.Once
	closeStreamErr  error

	mu             sync.Mutex
	root           *os.Root
	dir            string
	maxFrameBytes  int
	maxObjectBytes int
	closed         bool
	poisoned       bool

	publishedByLen map[uint32]map[string]struct{}

	state     uint8
	hdrBuf    [4]byte
	hdrLen    int
	remaining uint32

	candLen      uint32
	candReceived uint32
	candHasher   hash.Hash
	candDigests  map[string]struct{}
	candBuf      []byte
	candFiles    map[string]*os.File

	stats ObjectWriterStats
}

func NewObjectWriter(stream io.WriteCloser, dir string, opts ...ObjectWriterOption) (*ObjectWriter, error) {
	if stream == nil {
		return nil, fmt.Errorf("%w: stream is required", ErrRelayValidation)
	}
	cfg := owConfig{
		maxFrameBytes:  MaxObjectBytes,
		maxObjectBytes: MaxObjectBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.maxFrameBytes < 1 || cfg.maxFrameBytes > MaxObjectBytes {
		return nil, fmt.Errorf("%w: max_frame_bytes must be in [1, %d]", ErrRelayValidation, MaxObjectBytes)
	}
	if cfg.maxObjectBytes < 1 || cfg.maxObjectBytes > MaxObjectBytes {
		return nil, fmt.Errorf("%w: max_object_bytes must be in [1, %d]", ErrRelayValidation, MaxObjectBytes)
	}
	root, resolved, err := openObjectsRoot(dir)
	if err != nil {
		return nil, err
	}
	return &ObjectWriter{
		stream:         stream,
		root:           root,
		dir:            resolved,
		maxFrameBytes:  cfg.maxFrameBytes,
		maxObjectBytes: cfg.maxObjectBytes,
		publishedByLen: make(map[uint32]map[string]struct{}),
		candDigests:    make(map[string]struct{}),
		candFiles:      make(map[string]*os.File),
	}, nil
}

func (w *ObjectWriter) Directory() string {
	return w.dir
}

func (w *ObjectWriter) Stats() ObjectWriterStats {
	w.mu.Lock()
	s := w.stats
	w.mu.Unlock()
	return s
}

func (w *ObjectWriter) Publish(ciphertext []byte) (string, error) {
	if len(ciphertext) < 1 || len(ciphertext) > w.maxObjectBytes {
		return "", fmt.Errorf("%w: ciphertext length %d outside [1, %d]", ErrRelayValidation, len(ciphertext), w.maxObjectBytes)
	}
	sum := sha256.Sum256(ciphertext)
	digest := hex.EncodeToString(sum[:])

	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.requireOpenLocked(); err != nil {
		return "", err
	}
	wroteNew, err := stageImmutableObject(w.root, ciphertext, digest)
	if err != nil {
		return "", err
	}
	if wroteNew {
		w.stats.PublishWrites++
	} else {
		w.stats.PublishDedupHits++
	}
	size := uint32(len(ciphertext))
	if w.publishedByLen[size] == nil {
		w.publishedByLen[size] = make(map[string]struct{})
	}
	w.publishedByLen[size][digest] = struct{}{}
	return digest, nil
}

func (w *ObjectWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.requireOpenLocked(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}

	pos := 0
	total := len(p)
	for pos < total {
		switch w.state {
		case owStateHeader:
			need := 4 - w.hdrLen
			take := min(need, total-pos)
			copy(w.hdrBuf[w.hdrLen:], p[pos:pos+take])
			w.hdrLen += take
			pos += take
			if w.hdrLen < 4 {
				continue
			}

			frameLen := binary.BigEndian.Uint32(w.hdrBuf[:])
			if frameLen == 0 || int(frameLen) > w.maxFrameBytes || frameLen == ObjectRefHeader {
				w.poisoned = true
				w.hdrLen = 0
				return 0, fmt.Errorf("%w: frame length %d outside [1, %d]", ErrRelayValidation, frameLen, w.maxFrameBytes)
			}

			candidates := w.publishedByLen[frameLen]
			if len(candidates) == 0 {
				if err := w.emitLocked(w.hdrBuf[:]); err != nil {
					return 0, err
				}
				w.hdrLen = 0
				w.remaining = frameLen
				w.stats.PassthroughFrames++
				w.state = owStatePassthrough
				continue
			}

			if uint64(total-pos) >= uint64(frameLen) {
				payload := p[pos : pos+int(frameLen)]
				if err := w.emitSingleShotCandidateLocked(payload, frameLen, candidates); err != nil {
					return 0, err
				}
				pos += int(frameLen)
				w.hdrLen = 0
				continue
			}

			w.candLen = frameLen
			w.candReceived = 0
			w.candHasher = sha256.New()
			clear(w.candDigests)
			for d := range candidates {
				w.candDigests[d] = struct{}{}
			}
			w.candBuf = w.candBuf[:0]
			w.closeCandidateFilesLocked()
			w.state = owStateCandidate

		case owStatePassthrough:
			take := int(min(uint64(w.remaining), uint64(total-pos)))
			if err := w.emitLocked(p[pos : pos+take]); err != nil {
				return 0, err
			}
			pos += take
			w.remaining -= uint32(take)
			if w.remaining == 0 {
				w.state = owStateHeader
			}

		case owStateCandidate:
			if w.candReceived == 0 && uint64(total-pos) >= uint64(w.candLen) {
				payload := p[pos : pos+int(w.candLen)]
				if err := w.emitSingleShotCandidateLocked(payload, w.candLen, w.candDigests); err != nil {
					return 0, err
				}
				pos += int(w.candLen)
				w.resetCandidateLocked()
				continue
			}
			take := int(min(uint64(w.candLen-w.candReceived), uint64(total-pos)))
			chunk := p[pos : pos+take]
			pos += take
			if err := w.feedCandidateChunkLocked(chunk); err != nil {
				return 0, err
			}
		}
	}
	return total, nil
}

func (w *ObjectWriter) emitLocked(data []byte) error {
	if err := writeAll(w.stream, data); err != nil {
		w.poisoned = true
		w.closeCandidateFilesLocked()
		return err
	}
	return nil
}

func (w *ObjectWriter) requireOpenLocked() error {
	if w.closed {
		return os.ErrClosed
	}
	if w.poisoned {
		return ErrRelayState
	}
	return nil
}

func (w *ObjectWriter) closeCandidateFilesLocked() {
	for k, f := range w.candFiles {
		_ = f.Close()
		delete(w.candFiles, k)
	}
}

func (w *ObjectWriter) resetCandidateLocked() {
	w.closeCandidateFilesLocked()
	w.hdrLen = 0
	w.candLen = 0
	w.candReceived = 0
	w.candHasher = nil
	clear(w.candDigests)
	w.candBuf = w.candBuf[:0]
	w.state = owStateHeader
}

// Close closes the underlying stream before acquiring mu so blocked writes unblock cleanly.
func (w *ObjectWriter) Close() error {
	w.closeStreamOnce.Do(func() {
		w.closeStreamErr = w.stream.Close()
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.closeStreamErr
	}
	w.closeCandidateFilesLocked()
	w.closed = true
	var rootErr error
	if w.root != nil {
		rootErr = w.root.Close()
		w.root = nil
	}
	return errors.Join(w.closeStreamErr, rootErr)
}
