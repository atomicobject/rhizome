package experiment

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/mailbox"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type store struct {
	client          *s3.Client
	account, bucket string
}

func storeFromConfig(cfg aws.Config, account, bucket string) store {
	return store{s3.NewFromConfig(cfg), account, bucket}
}

func (s store) PutObject(ctx context.Context, in mailbox.PutObjectInput) error {
	if s.bucket != in.Bucket {
		return ErrSafety
	}
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{ExpectedBucketOwner: &s.account, Bucket: &in.Bucket, Key: &in.Key, ContentType: &in.ContentType, Body: bytes.NewReader(in.Body)})
	return err
}
func (s store) GetObject(ctx context.Context, in mailbox.GetObjectInput) (mailbox.GetObjectOutput, error) {
	if s.bucket != in.Bucket {
		return mailbox.GetObjectOutput{}, ErrSafety
	}
	obj, err := s.client.GetObject(ctx, &s3.GetObjectInput{ExpectedBucketOwner: &s.account, Bucket: &in.Bucket, Key: &in.Key})
	if err != nil {
		var missing *types.NoSuchKey
		if errors.As(err, &missing) {
			return mailbox.GetObjectOutput{}, mailbox.ErrObjectNotFound
		}
		return mailbox.GetObjectOutput{}, err
	}
	return mailbox.GetObjectOutput{Body: obj.Body, ContentLength: aws.ToInt64(obj.ContentLength), HasContentLength: obj.ContentLength != nil}, nil
}

type target struct {
	key     *attestation.VaultKey
	fixture trials.Fixture
	box     *mailbox.Mailbox
	mu      sync.Mutex
	doc     []byte
	client  *mailbox.Client
}

func newTarget(ctx context.Context, cfg aws.Config, bucket, account string, f trials.Fixture, k *attestation.VaultKey) (*target, error) {
	box, err := mailbox.NewMailbox(mailbox.MailboxConfig{Store: storeFromConfig(cfg, account, bucket), Bucket: bucket, Vault: f.Vault, BindTimeout: 8 * time.Minute, MaxPollsPerExchange: 2500})
	if err != nil {
		return nil, err
	}
	if _, err = box.PublishChunks(ctx, f.Ciphertext, mailbox.DefaultChunkBytes); err != nil {
		return nil, err
	}
	return &target{box: box, key: k, fixture: f}, nil
}

func (t *target) release() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.doc)
	t.doc = nil
	if t.client != nil {
		err := t.client.Close()
		t.client = nil
		return err
	}
	return nil
}
func (t *target) reset(ctx context.Context) error {
	if err := t.release(); err != nil {
		return err
	}
	_, err := t.box.Reset(ctx)
	return err
}
func (t *target) document() []byte { t.mu.Lock(); defer t.mu.Unlock(); return bytes.Clone(t.doc) }
func (t *target) metrics() trials.TransferMetrics {
	m := t.box.Metrics()
	return trials.TransferMetrics{Exchanges: int64(m.Exchanges), S3Gets: int64(m.S3Gets), S3Puts: int64(m.S3Puts), BindMS: m.BindMS, InPutMS: m.InPutMS, OutPollMS: m.OutPollMS, SubstitutedRefs: int64(m.SubstitutedRefs), SubstitutedBytes: m.SubstitutedBytes, RelayGuestMS: m.RelayGuestMS, RelayObjectFetchMS: m.RelayObjectFetchMS, RelayObjectBytes: m.RelayObjectBytes, RelayTotalMS: m.RelayTotalMS}
}

func (t *target) connect(ctx context.Context, run string, signer ed25519.PrivateKey, generation int64, registry *attestation.RecipientRegistry, check hosted.Authorize, emit trials.EventFunc) (trials.FleetReader, error) {
	issuer, err := attestation.NewVaultKeyIssuer(t.key, &attestation.IssuerOptions{Registry: registry})
	if err != nil {
		return nil, err
	}
	f := t.fixture
	c, err := mailbox.NewClient(mailbox.ClientConfig{Mailbox: t.box, Signer: signer, Canaries: [][]byte{f.Key[:], f.Probes[0].Body, []byte(f.Probes[0].Query)}})
	if err != nil {
		return nil, err
	}
	var doc []byte
	a := hosted.Assignment{Run: run, Vault: f.Vault, Revision: f.Revision, Generation: generation, Ciphertext: f.Ciphertext}
	a.Attest = func(ctx context.Context, nonce, document, pub []byte) error {
		if e := issuer.Attest(ctx, nonce, document, pub); e != nil {
			return e
		}
		doc = bytes.Clone(document)
		return nil
	}
	a.Wrap = func(ctx context.Context, document, secret []byte) ([]byte, error) {
		if e := check(ctx); e != nil {
			return nil, e
		}
		data, e := issuer.Wrap(ctx, document, secret)
		if e != nil {
			return nil, e
		}
		if e = check(ctx); e != nil {
			return nil, e
		}
		return data, nil
	}
	before := t.metrics()
	start := time.Now()
	if err = c.Open(ctx, a, check); err != nil {
		return nil, errors.Join(err, c.Close())
	}
	delta, err := trials.CheckTransferDelta(before, t.metrics(), int64(len(f.Ciphertext)))
	if err != nil {
		return nil, errors.Join(err, c.Close())
	}
	t.mu.Lock()
	t.doc, t.client = doc, c
	t.mu.Unlock()
	m := c.Metrics()
	emit("connected", map[string]any{"session_ms": float64(time.Since(start).Microseconds()) / 1000, "guest_open_ms": float64(m.Open.Microseconds()) / 1000, "reader_peak_rss_at_open_kib": m.PeakRSSKiB, "transfer": delta})
	return c, nil
}
