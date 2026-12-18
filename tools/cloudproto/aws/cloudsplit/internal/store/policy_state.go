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
	version uint64
	writeID string
	chunks  int
	sha256  string
}

// PolicyStateStore durably mirrors cloudpolicy's AEAD-encrypted local state
// files into KMS-encrypted PolicyStateTable using versioned, chunked items and
// conditional metadata commits so items stay below DynamoDB's 400 KiB limit and
// overlapping tasks cannot silently overwrite newer commits.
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

// Restore hydrates encrypted state files from PolicyStateTable into stateDir
// (creating subdirectories with mode 0700 and files with mode 0600) and records
// the observed versions for subsequent optimistic-concurrency commits.
func (p *PolicyStateStore) Restore(ctx context.Context, stateDir string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, rel := range PolicyStateFiles {
		pk := stateMetaPK(rel)
		out, err := p.client.GetItem(ctx, &dynamodb.GetItemInput{
			TableName:      aws.String(p.table),
			ConsistentRead: aws.Bool(true),
			Key: map[string]types.AttributeValue{
				"pk": &types.AttributeValueMemberS{Value: pk},
			},
		})
		if err != nil {
			return fmt.Errorf("restore %s from %s: %w", pk, p.table, err)
		}
		if len(out.Item) == 0 {
			delete(p.versions, rel)
			continue
		}
		raw, meta, err := p.readItemLocked(ctx, rel, out.Item)
		if err != nil {
			return err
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
	// Support chunked versioned format with unique write_id isolation.
	verAttr, hasVer := item["version"].(*types.AttributeValueMemberN)
	writeIDAttr, hasWriteID := item["write_id"].(*types.AttributeValueMemberS)
	chunksAttr, hasChunks := item["chunks"].(*types.AttributeValueMemberN)
	shaAttr, hasSha := item["sha256"].(*types.AttributeValueMemberS)
	if hasVer && hasWriteID && hasChunks && hasSha {
		ver, err := strconv.ParseUint(verAttr.Value, 10, 64)
		if err != nil || ver == 0 || writeIDAttr.Value == "" {
			return nil, fileStateVersion{}, fmt.Errorf("invalid version for %s", rel)
		}
		nChunks, err := strconv.Atoi(chunksAttr.Value)
		if err != nil || nChunks < 0 || nChunks > 4096 {
			return nil, fileStateVersion{}, fmt.Errorf("invalid chunk count for %s", rel)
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
				return nil, fileStateVersion{}, fmt.Errorf("restore chunk %s: %w", cpk, err)
			}
			dataAttr, ok := cout.Item["data"].(*types.AttributeValueMemberS)
			if !ok {
				return nil, fileStateVersion{}, fmt.Errorf("missing chunk %s", cpk)
			}
			part, err := base64.StdEncoding.DecodeString(dataAttr.Value)
			if err != nil {
				return nil, fileStateVersion{}, fmt.Errorf("decode chunk %s: %w", cpk, err)
			}
			assembled = append(assembled, part...)
		}
		sum := sha256.Sum256(assembled)
		gotSha := hex.EncodeToString(sum[:])
		if gotSha != shaAttr.Value {
			return nil, fileStateVersion{}, fmt.Errorf("checksum mismatch restoring %s", rel)
		}
		return assembled, fileStateVersion{version: ver, writeID: writeIDAttr.Value, chunks: nChunks, sha256: gotSha}, nil
	}
	return nil, fileStateVersion{}, fmt.Errorf("malformed state metadata item for %s in %s", rel, p.table)
}

// Sync atomically commits changed encrypted state files from stateDir into
// PolicyStateTable using versioned chunks and conditional metadata PutItem.
// Returns ErrStateConflict if another writer advanced the item version.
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

		metaInput := &dynamodb.PutItemInput{
			TableName: aws.String(p.table),
			Item: map[string]types.AttributeValue{
				"pk":       &types.AttributeValueMemberS{Value: stateMetaPK(rel)},
				"version":  &types.AttributeValueMemberN{Value: strconv.FormatUint(nextVer, 10)},
				"write_id": &types.AttributeValueMemberS{Value: writeID},
				"chunks":   &types.AttributeValueMemberN{Value: strconv.Itoa(nChunks)},
				"sha256":   &types.AttributeValueMemberS{Value: digest},
				"size":     &types.AttributeValueMemberN{Value: strconv.Itoa(len(raw))},
			},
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
				// Clean up ONLY our own writeID's orphan chunks; never touch another writer's chunks.
				p.cleanupChunksBestEffort(ctx, rel, writeID, nChunks)
				return fmt.Errorf("%w: %s (expected version %d)", ErrStateConflict, rel, prev.version)
			}
			return fmt.Errorf("commit metadata for %s: %w", rel, err)
		}

		// Commit succeeded: update local version tracking and prune previous write's chunks.
		oldWriteID, oldChunks := prev.writeID, prev.chunks
		p.versions[rel] = fileStateVersion{version: nextVer, writeID: writeID, chunks: nChunks, sha256: digest}
		if oldWriteID != "" && oldChunks > 0 {
			p.cleanupChunksBestEffort(ctx, rel, oldWriteID, oldChunks)
		}
	}
	return nil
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
