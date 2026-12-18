package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// ErrStateConflict indicates another cloudpolicy task committed a newer state
// version to PolicyStateTable, preventing a silent last-writer-wins overwrite.
var ErrStateConflict = errors.New("policy state version conflict")

var errChunkMissing = errors.New("state chunk missing")

// PolicyStateChunkBytes bounds each raw chunk to 180 KiB (~240 KiB base64),
// leaving generous headroom below DynamoDB's 400 KiB item size limit.
const PolicyStateChunkBytes = 180 << 10

// PolicyStateFiles are the encrypted local files managed by cloudauth and
// vaultcatalog that cloudpolicy mirrors durably into PolicyStateTable.
var PolicyStateFiles = []string{
	filepath.Join("identity", "links.enc"),
	filepath.Join("vaults", "catalog.sqlite"),
}

type fileStateVersion struct {
	version     uint64
	writeID     string
	chunks      int
	sha256      string
	prevWriteID string
	prevChunks  int
}

// PolicyStateStore durably mirrors cloudpolicy's AEAD-encrypted local state
// files into KMS-encrypted PolicyStateTable using write_id-isolated chunked
// items and conditional metadata commits. It reconciles ambiguous DynamoDB
// retries via write_id (S36), retains the previous generation during rolling
// reads, and retries Restore when metadata advances concurrently (S39).
type PolicyStateStore struct {
	client DynamoAPI
	table  string

	mu       sync.Mutex
	versions map[string]fileStateVersion
}

func NewPolicyStateStore(client DynamoAPI, table string) (*PolicyStateStore, error) {
	if client == nil || table == "" {
		return nil, errors.New("dynamodb client and policy state table name are required")
	}
	return &PolicyStateStore{
		client:   client,
		table:    table,
		versions: make(map[string]fileStateVersion),
	}, nil
}

func stateMetaPK(rel string) string {
	return "state/" + filepath.ToSlash(rel)
}

func stateChunkPK(rel, writeID string, idx int) string {
	return fmt.Sprintf("state/%s/w/%s/%d", filepath.ToSlash(rel), writeID, idx)
}

func newWriteID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (p *PolicyStateStore) getMeta(ctx context.Context, rel string) (map[string]types.AttributeValue, error) {
	pk := stateMetaPK(rel)
	out, err := p.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(p.table),
		ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: pk},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("read metadata %s from %s: %w", pk, p.table, err)
	}
	return out.Item, nil
}

// Restore hydrates encrypted state files from PolicyStateTable into stateDir
// (creating subdirectories with mode 0700 and files with mode 0600) and records
// the observed versions for subsequent optimistic-concurrency commits.
func (p *PolicyStateStore) Restore(ctx context.Context, stateDir string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, rel := range PolicyStateFiles {
		var (
			raw  []byte
			meta fileStateVersion
		)
		// S39: If a concurrent writer rotates generations mid-restore and a
		// chunk disappears, reread metadata and retry up to 3 times when the
		// live generation advanced.
		const maxAttempts = 3
		for attempt := range maxAttempts {
			item, err := p.getMeta(ctx, rel)
			if err != nil {
				return err
			}
			if len(item) == 0 {
				delete(p.versions, rel)
				raw = nil
				break
			}
			var readErr error
			raw, meta, readErr = p.readItemLocked(ctx, rel, item)
			if readErr == nil {
				break
			}
			if errors.Is(readErr, errChunkMissing) && attempt+1 < maxAttempts {
				latest, lerr := p.getMeta(ctx, rel)
				if lerr == nil && len(latest) > 0 {
					latestWID, _ := latest["write_id"].(*types.AttributeValueMemberS)
					if latestWID != nil && latestWID.Value != meta.writeID {
						continue
					}
				}
			}
			return readErr
		}
		if raw == nil && meta.version == 0 {
			continue
		}
		dst := filepath.Join(stateDir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		tmp := dst + ".restore.tmp"
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		p.versions[rel] = meta
	}
	return nil
}

func (p *PolicyStateStore) readItemLocked(ctx context.Context, rel string, item map[string]types.AttributeValue) ([]byte, fileStateVersion, error) {
	verAttr, hasVer := item["version"].(*types.AttributeValueMemberN)
	writeIDAttr, hasWriteID := item["write_id"].(*types.AttributeValueMemberS)
	chunksAttr, hasChunks := item["chunks"].(*types.AttributeValueMemberN)
	shaAttr, hasSha := item["sha256"].(*types.AttributeValueMemberS)
	if !hasVer || !hasWriteID || !hasChunks || !hasSha {
		return nil, fileStateVersion{}, fmt.Errorf("malformed state metadata item for %s in %s", rel, p.table)
	}
	ver, err := strconv.ParseUint(verAttr.Value, 10, 64)
	if err != nil || ver == 0 || writeIDAttr.Value == "" {
		return nil, fileStateVersion{}, fmt.Errorf("invalid version for %s", rel)
	}
	nChunks, err := strconv.Atoi(chunksAttr.Value)
	if err != nil || nChunks < 0 || nChunks > 4096 {
		return nil, fileStateVersion{}, fmt.Errorf("invalid chunk count for %s", rel)
	}
	meta := fileStateVersion{version: ver, writeID: writeIDAttr.Value, chunks: nChunks, sha256: shaAttr.Value}
	// S44: Restore persisted previous-generation metadata so a replacement task
	// can prune N-2 chunks on its next commit without stranding generations.
	if prevWIDAttr, ok := item["prev_write_id"].(*types.AttributeValueMemberS); ok && prevWIDAttr.Value != "" {
		if prevChunksAttr, ok := item["prev_chunks"].(*types.AttributeValueMemberN); ok {
			if pc, err := strconv.Atoi(prevChunksAttr.Value); err == nil && pc >= 0 && pc <= 4096 {
				meta.prevWriteID = prevWIDAttr.Value
				meta.prevChunks = pc
			}
		}
	}
	var assembled []byte
	for i := range nChunks {
		cpk := stateChunkPK(rel, writeIDAttr.Value, i)
		cout, err := p.client.GetItem(ctx, &dynamodb.GetItemInput{
			TableName:      aws.String(p.table),
			ConsistentRead: aws.Bool(true),
			Key: map[string]types.AttributeValue{
				"pk": &types.AttributeValueMemberS{Value: cpk},
			},
		})
		if err != nil {
			return nil, meta, fmt.Errorf("restore chunk %s: %w", cpk, err)
		}
		dataAttr, ok := cout.Item["data"].(*types.AttributeValueMemberS)
		if !ok {
			return nil, meta, fmt.Errorf("%w: %s", errChunkMissing, cpk)
		}
		part, err := base64.StdEncoding.DecodeString(dataAttr.Value)
		if err != nil {
			return nil, meta, fmt.Errorf("decode chunk %s: %w", cpk, err)
		}
		assembled = append(assembled, part...)
	}
	sum := sha256.Sum256(assembled)
	gotSha := hex.EncodeToString(sum[:])
	if gotSha != shaAttr.Value {
		return nil, meta, fmt.Errorf("checksum mismatch restoring %s", rel)
	}
	return assembled, meta, nil
}

// Sync atomically commits changed encrypted state files from stateDir into
// PolicyStateTable using write_id-isolated chunks and conditional metadata PutItem.
// Reconciles ambiguous SDK retries via strongly consistent metadata reread (S36)
// and defers chunk deletion by one generation (S39).
func (p *PolicyStateStore) Sync(ctx context.Context, stateDir string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, rel := range PolicyStateFiles {
		src := filepath.Join(stateDir, rel)
		raw, err := os.ReadFile(src)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s for sync: %w", rel, err)
		}
		sum := sha256.Sum256(raw)
		digest := hex.EncodeToString(sum[:])
		prev := p.versions[rel]
		if prev.version > 0 && prev.sha256 == digest {
			continue
		}
		nextVer := prev.version + 1
		writeID, err := newWriteID()
		if err != nil {
			return fmt.Errorf("generate write_id for %s: %w", rel, err)
		}
		nChunks := (len(raw) + PolicyStateChunkBytes - 1) / PolicyStateChunkBytes
		if len(raw) == 0 {
			nChunks = 0
		}
		for i := range nChunks {
			start := i * PolicyStateChunkBytes
			end := min(start+PolicyStateChunkBytes, len(raw))
			cpk := stateChunkPK(rel, writeID, i)
			_, err := p.client.PutItem(ctx, &dynamodb.PutItemInput{
				TableName: aws.String(p.table),
				Item: map[string]types.AttributeValue{
					"pk":   &types.AttributeValueMemberS{Value: cpk},
					"data": &types.AttributeValueMemberS{Value: base64.StdEncoding.EncodeToString(raw[start:end])},
				},
			})
			if err != nil {
				p.cleanupChunksBestEffort(ctx, rel, writeID, i)
				return fmt.Errorf("write chunk %s: %w", cpk, err)
			}
		}

		metaItem := map[string]types.AttributeValue{
			"pk":       &types.AttributeValueMemberS{Value: stateMetaPK(rel)},
			"version":  &types.AttributeValueMemberN{Value: strconv.FormatUint(nextVer, 10)},
			"write_id": &types.AttributeValueMemberS{Value: writeID},
			"chunks":   &types.AttributeValueMemberN{Value: strconv.Itoa(nChunks)},
			"sha256":   &types.AttributeValueMemberS{Value: digest},
			"size":     &types.AttributeValueMemberN{Value: strconv.Itoa(len(raw))},
		}
		if prev.writeID != "" {
			metaItem["prev_write_id"] = &types.AttributeValueMemberS{Value: prev.writeID}
			metaItem["prev_chunks"] = &types.AttributeValueMemberN{Value: strconv.Itoa(prev.chunks)}
		}
		metaInput := &dynamodb.PutItemInput{
			TableName: aws.String(p.table),
			Item:      metaItem,
		}
		if prev.version == 0 {
			metaInput.ConditionExpression = aws.String("attribute_not_exists(pk)")
		} else {
			metaInput.ConditionExpression = aws.String("version = :prev")
			metaInput.ExpressionAttributeValues = map[string]types.AttributeValue{
				":prev": &types.AttributeValueMemberN{Value: strconv.FormatUint(prev.version, 10)},
			}
		}
		if _, err := p.client.PutItem(ctx, metaInput); err != nil {
			var condErr *types.ConditionalCheckFailedException
			if errors.As(err, &condErr) {
				// S36: Reconcile ambiguous retries by strongly rereading live metadata
				// BEFORE deleting any chunks. If live metadata already references our
				// writeID, our earlier attempt committed — never delete committed chunks!
				live, lerr := p.getMeta(ctx, rel)
				if lerr == nil && len(live) > 0 {
					liveWID, _ := live["write_id"].(*types.AttributeValueMemberS)
					if liveWID != nil && liveWID.Value == writeID {
						p.advanceVersionLocked(ctx, rel, prev, nextVer, writeID, nChunks, digest)
						continue
					}
					// Confirmed another writer owns metadata -> safe to delete our orphan chunks.
					p.cleanupChunksBestEffort(ctx, rel, writeID, nChunks)
				}
				return fmt.Errorf("%w: %s (expected version %d)", ErrStateConflict, rel, prev.version)
			}
			return fmt.Errorf("commit metadata for %s: %w", rel, err)
		}

		p.advanceVersionLocked(ctx, rel, prev, nextVer, writeID, nChunks, digest)
	}
	return nil
}

// advanceVersionLocked retains the immediate prior generation (N-1) so concurrent
// rolling Restores are never broken, and prunes only N-2 chunks (S39).
func (p *PolicyStateStore) advanceVersionLocked(ctx context.Context, rel string, prev fileStateVersion, nextVer uint64, writeID string, nChunks int, digest string) {
	pruneWID, pruneChunks := prev.prevWriteID, prev.prevChunks
	p.versions[rel] = fileStateVersion{
		version:     nextVer,
		writeID:     writeID,
		chunks:      nChunks,
		sha256:      digest,
		prevWriteID: prev.writeID,
		prevChunks:  prev.chunks,
	}
	if pruneWID != "" && pruneChunks > 0 {
		p.cleanupChunksBestEffort(ctx, rel, pruneWID, pruneChunks)
	}
}

func (p *PolicyStateStore) cleanupChunksBestEffort(ctx context.Context, rel, writeID string, chunks int) {
	for i := range chunks {
		_, _ = p.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
			TableName: aws.String(p.table),
			Key: map[string]types.AttributeValue{
				"pk": &types.AttributeValueMemberS{Value: stateChunkPK(rel, writeID, i)},
			},
		})
	}
}
