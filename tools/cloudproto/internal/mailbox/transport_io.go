package mailbox

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"
)

func (m *Mailbox) Publish(ctx context.Context, ciphertext []byte) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(ciphertext) == 0 || int64(len(ciphertext)) > m.maxObjectBytes {
		return "", fmt.Errorf("%w: ciphertext size out of bounds", ErrMailboxValidation)
	}
	sum := sha256.Sum256(ciphertext)
	digest := hex.EncodeToString(sum[:])
	key := "objects/" + m.vault + "/" + digest

	m.publishMu.Lock()
	defer m.publishMu.Unlock()

	if existing, ok := m.published[digest]; ok {
		m.statsMu.Lock()
		m.metrics.PublishDedupHits++
		m.statsMu.Unlock()
		return existing.Key, nil
	}

	t0 := m.clock()
	if err := m.putObject(ctx, key, ciphertext, "application/octet-stream"); err != nil {
		return "", err
	}
	elapsedMS := durationMS(m.clock().Sub(t0))

	b64Len := base64.StdEncoding.EncodedLen(len(ciphertext))
	b64SHA := sha256OfStandardBase64(ciphertext)
	pub := PublishedObject{
		Key:       key,
		SHA256:    digest,
		B64SHA256: b64SHA,
		Size:      int64(len(ciphertext)),
		B64Len:    b64Len,
	}
	m.published[digest] = pub
	m.publishedByB64[b64SHA] = pub
	m.publishedB64Lens[b64Len] = struct{}{}

	m.statsMu.Lock()
	m.metrics.PublishPuts++
	m.metrics.PublishBytes += int64(len(ciphertext))
	m.metrics.PublishMS += elapsedMS
	m.statsMu.Unlock()
	return key, nil
}

func (m *Mailbox) PublishChunks(ctx context.Context, ciphertext []byte, chunkSize int) ([]string, error) {
	if chunkSize <= 0 {
		chunkSize = DefaultChunkBytes
	}
	if len(ciphertext) == 0 {
		return nil, fmt.Errorf("%w: ciphertext must be non-empty", ErrMailboxValidation)
	}
	chunks := SnapshotChunks(ciphertext, chunkSize)
	keys := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		key, err := m.Publish(ctx, chunk)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func (m *Mailbox) snapshotPublished() (map[string]PublishedObject, map[int]struct{}) {
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	publishedCopy := make(map[string]PublishedObject, len(m.publishedByB64))
	for k, v := range m.publishedByB64 {
		publishedCopy[k] = v
	}
	lensCopy := make(map[int]struct{}, len(m.publishedB64Lens))
	for k := range m.publishedB64Lens {
		lensCopy[k] = struct{}{}
	}
	return publishedCopy, lensCopy
}

func (m *Mailbox) recordExchangeMetrics(ex ExchangeMetrics) {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	cp := ex
	m.lastMetrics = &cp
	m.metrics.Exchanges++
	m.metrics.BindMS += ex.BindMS
	m.metrics.BindPolls += ex.BindPolls
	m.metrics.InPutMS += ex.InPutMS
	m.metrics.InBytes += int64(ex.InBytes)
	m.metrics.OutPollMS += ex.OutPollMS
	m.metrics.OutPolls += ex.OutPolls
	m.metrics.OutBytes += int64(ex.OutBytes)
	m.metrics.ExchangeTotalMS += ex.TotalMS
	m.metrics.SubstitutedRefs += ex.SubstitutedRefs
	m.metrics.SubstitutedBytes += ex.SubstitutedBytes
	if ex.Relay != nil {
		m.metrics.RelayObjectFetchMS += ex.Relay.ObjectFetchMS
		m.metrics.RelayObjectBytes += ex.Relay.ObjectBytes
		m.metrics.RelayGuestMS += ex.Relay.GuestMS
		m.metrics.RelayTotalMS += ex.Relay.RelayTotalMS
	}
}

func (m *Mailbox) awaitHelloLocked(ctx context.Context, challenge string) (string, int, error) {
	key := "mail/" + m.vault + "/out/" + challenge + "/hello"
	raw, polls, err := m.pollObject(ctx, key, MaxBootBytes, m.bindTimeout, "hello")
	if err != nil {
		return "", polls, err
	}
	relayNonce, err := parseHelloDoc(raw, m.vault, challenge)
	if err != nil {
		return "", polls, err
	}
	return relayNonce, polls, nil
}

func (m *Mailbox) consumeBudget(isPut bool) error {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	if m.requestCount >= m.maxRequests {
		return ErrMailboxBudget
	}
	m.requestCount++
	if isPut {
		m.metrics.S3Puts++
	} else {
		m.metrics.S3Gets++
	}
	return nil
}

func (m *Mailbox) putObject(ctx context.Context, key string, body []byte, contentType string) error {
	if err := m.consumeBudget(true); err != nil {
		return err
	}
	err := m.store.PutObject(ctx, PutObjectInput{
		Bucket:      m.bucket,
		Key:         key,
		Body:        body,
		ContentType: contentType,
	})
	if err == nil {
		return nil
	}
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return fmt.Errorf("%w: %w", ErrMailboxTimeout, err)
	}
	var storeErr *StoreError
	if errors.As(err, &storeErr) {
		return fmt.Errorf("%w: S3 PutObject failed with code %s", ErrMailboxTransport, SanitizeS3Code(storeErr.Code))
	}
	return fmt.Errorf("%w: S3 PutObject transport failure", ErrMailboxTransport)
}

func (m *Mailbox) getObjectOnce(ctx context.Context, key string, maxBytes int) ([]byte, bool, error) {
	if err := m.consumeBudget(false); err != nil {
		return nil, false, err
	}
	out, err := m.store.GetObject(ctx, GetObjectInput{
		Bucket: m.bucket,
		Key:    key,
	})
	if err != nil {
		if IsMissingObjectError(err) {
			return nil, false, nil
		}
		if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			return nil, false, fmt.Errorf("%w: %w", ErrMailboxTimeout, err)
		}
		var storeErr *StoreError
		if errors.As(err, &storeErr) {
			return nil, false, fmt.Errorf("%w: S3 GetObject failed with code %s", ErrMailboxTransport, SanitizeS3Code(storeErr.Code))
		}
		return nil, false, fmt.Errorf("%w: S3 GetObject transport failure", ErrMailboxTransport)
	}
	if out.Body == nil {
		return nil, false, fmt.Errorf("%w: S3 GetObject response missing body", ErrMailboxProtocol)
	}
	defer out.Body.Close()

	if out.HasContentLength && out.ContentLength > int64(maxBytes) {
		return nil, false, fmt.Errorf("%w: S3 mailbox object exceeds size limit", ErrMailboxProtocol)
	}
	data, err := io.ReadAll(io.LimitReader(out.Body, int64(maxBytes)+1))
	if err != nil {
		if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			return nil, false, fmt.Errorf("%w: %w", ErrMailboxTimeout, err)
		}
		return nil, false, fmt.Errorf("%w: S3 GetObject stream read failed", ErrMailboxTransport)
	}
	if len(data) > maxBytes {
		return nil, false, fmt.Errorf("%w: S3 mailbox object exceeds size limit", ErrMailboxProtocol)
	}
	return data, true, nil
}

func (m *Mailbox) pollObject(
	ctx context.Context,
	key string,
	maxBytes int,
	timeout time.Duration,
	label string,
) ([]byte, int, error) {
	deadline := m.clock().Add(timeout)
	interval := m.pollInterval
	polls := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, polls, fmt.Errorf("%w: %w", ErrMailboxTimeout, err)
		}
		if polls >= m.maxPollsPerExchange {
			return nil, polls, fmt.Errorf("%w: mailbox %s poll limit exceeded", ErrMailboxBudget, label)
		}
		polls++
		data, found, err := m.getObjectOnce(ctx, key, maxBytes)
		if err != nil {
			return nil, polls, err
		}
		if found {
			return data, polls, nil
		}

		remaining := deadline.Sub(m.clock())
		if remaining <= 0 {
			return nil, polls, fmt.Errorf("%w: mailbox %s timed out", ErrMailboxTimeout, label)
		}
		waitDur := min(interval, remaining)
		if err := m.sleep(ctx, waitDur); err != nil {
			return nil, polls, fmt.Errorf("%w: %w", ErrMailboxTimeout, err)
		}
		interval = min(interval*2, m.maxPollInterval)
	}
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

func randomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func durationMS(d time.Duration) float64 {
	if d < 0 {
		return 0
	}
	return float64(d.Microseconds()) / 1000.0
}

func defaultDuration(v, def time.Duration) time.Duration {
	if v == 0 {
		return def
	}
	return v
}

func defaultInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

func defaultInt64(v, def int64) int64 {
	if v == 0 {
		return def
	}
	return v
}
