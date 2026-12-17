package readerclient

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
)

func (w *ObjectWriter) emitSingleShotCandidateLocked(payload []byte, frameLen uint32, candidates map[string]struct{}) error {
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	if _, ok := candidates[digest]; ok {
		ref, err := EncodeObjectRef(digest, frameLen)
		if err != nil {
			w.poisoned = true
			return err
		}
		if err := w.emitLocked(ref); err != nil {
			return err
		}
		w.stats.SubstitutedFrames++
		w.stats.SubstitutedBytes += int64(frameLen)
		return nil
	}
	if err := w.emitLocked(w.hdrBuf[:]); err != nil {
		return err
	}
	if err := w.emitLocked(payload); err != nil {
		return err
	}
	w.stats.PassthroughFrames++
	return nil
}

func (w *ObjectWriter) feedCandidateChunkLocked(chunk []byte) error {
	if w.candLen <= smallCandidateBufBytes {
		w.candBuf = append(w.candBuf, chunk...)
		_, _ = w.candHasher.Write(chunk)
		w.candReceived += uint32(len(chunk))
		if w.candReceived == w.candLen {
			digest := hex.EncodeToString(w.candHasher.Sum(nil))
			if _, ok := w.candDigests[digest]; ok {
				ref, err := EncodeObjectRef(digest, w.candLen)
				if err != nil {
					w.poisoned = true
					return err
				}
				if err := w.emitLocked(ref); err != nil {
					return err
				}
				w.stats.SubstitutedFrames++
				w.stats.SubstitutedBytes += int64(w.candLen)
			} else {
				if err := w.emitLocked(w.hdrBuf[:]); err != nil {
					return err
				}
				if err := w.emitLocked(w.candBuf); err != nil {
					return err
				}
				w.stats.PassthroughFrames++
			}
			w.resetCandidateLocked()
		}
		return nil
	}

	// Large chunked payload (>16 MiB): stream-compare against staged files in O(1) RAM.
	if len(w.candFiles) == 0 {
		names := make([]string, 0, len(w.candDigests))
		for cand := range w.candDigests {
			names = append(names, cand)
		}
		slices.Sort(names)
		for _, cand := range names {
			f, err := openRegularNoFollow(w.root, cand)
			if err != nil {
				w.poisoned = true
				w.closeCandidateFilesLocked()
				return err
			}
			w.candFiles[cand] = f
		}
	}

	_, _ = w.candHasher.Write(chunk)
	var lastMatching string
	stagedBuf := make([]byte, len(chunk))
	for cand, f := range w.candFiles {
		lastMatching = cand
		n, err := io.ReadFull(f, stagedBuf)
		if err != nil || n != len(chunk) || !bytes.Equal(stagedBuf, chunk) {
			_ = f.Close()
			delete(w.candFiles, cand)
		}
	}

	if len(w.candFiles) == 0 {
		prefixLen := int64(w.candReceived)
		rem := w.candLen - (w.candReceived + uint32(len(chunk)))
		if err := w.emitLocked(w.hdrBuf[:]); err != nil {
			return err
		}
		if prefixLen > 0 {
			if err := w.replayFilePrefixLocked(lastMatching, prefixLen); err != nil {
				return err
			}
		}
		if err := w.emitLocked(chunk); err != nil {
			return err
		}
		w.stats.PassthroughFrames++
		w.resetCandidateLocked()
		if rem > 0 {
			w.remaining = rem
			w.state = owStatePassthrough
		}
		return nil
	}

	w.candReceived += uint32(len(chunk))
	if w.candReceived == w.candLen {
		digest := hex.EncodeToString(w.candHasher.Sum(nil))
		if _, ok := w.candDigests[digest]; !ok {
			w.poisoned = true
			w.resetCandidateLocked()
			return fmt.Errorf("%w: staged candidate object changed during streaming match", ErrRelayIntegrity)
		}
		ref, err := EncodeObjectRef(digest, w.candLen)
		if err != nil {
			w.poisoned = true
			return err
		}
		if err := w.emitLocked(ref); err != nil {
			return err
		}
		w.stats.SubstitutedFrames++
		w.stats.SubstitutedBytes += int64(w.candLen)
		w.resetCandidateLocked()
	}
	return nil
}

func (w *ObjectWriter) replayFilePrefixLocked(digest string, length int64) error {
	f, err := openRegularNoFollow(w.root, digest)
	if err != nil {
		w.poisoned = true
		return err
	}
	defer f.Close()

	buf := make([]byte, streamChunkBytes)
	rem := length
	for rem > 0 {
		want := int(min(int64(len(buf)), rem))
		n, err := f.Read(buf[:want])
		if n > 0 {
			if emitErr := w.emitLocked(buf[:n]); emitErr != nil {
				return emitErr
			}
			rem -= int64(n)
		}
		if err != nil {
			w.poisoned = true
			return fmt.Errorf("%w: staged object truncated during prefix replay", ErrRelayIntegrity)
		}
	}
	return nil
}

type objectStream struct {
	r         io.ReadCloser
	w         *ObjectWriter
	closeOnce sync.Once
	closeErr  error
}

// NewObjectStream joins a reader and an ObjectWriter into an io.ReadWriteCloser
// recognized by readerclient.New for transparent snapshot object staging.
func NewObjectStream(r io.ReadCloser, w *ObjectWriter) io.ReadWriteCloser {
	return &objectStream{r: r, w: w}
}

func (s *objectStream) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *objectStream) Write(p []byte) (int, error) { return s.w.Write(p) }
func (s *objectStream) Publish(data []byte) (string, error) {
	return s.w.Publish(data)
}
func (s *objectStream) Stats() ObjectWriterStats { return s.w.Stats() }

func (s *objectStream) Close() error {
	s.closeOnce.Do(func() {
		wErr := s.w.Close()
		rErr := s.r.Close()
		s.closeErr = errors.Join(wErr, rErr)
	})
	return s.closeErr
}
