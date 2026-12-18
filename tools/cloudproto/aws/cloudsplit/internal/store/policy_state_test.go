package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type fakeDynamoDB struct {
	mu           sync.Mutex
	items        map[string]map[string]types.AttributeValue
	maxItemBytes int
	failNextPut  error
}

func newFakeDynamoDB() *fakeDynamoDB {
	return &fakeDynamoDB{items: make(map[string]map[string]types.AttributeValue)}
}

func (f *fakeDynamoDB) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNextPut != nil {
		err := f.failNextPut
		f.failNextPut = nil
		return nil, err
	}
	pk := in.Item["pk"].(*types.AttributeValueMemberS).Value
	size := len(pk)
	for k, v := range in.Item {
		size += len(k)
		switch tv := v.(type) {
		case *types.AttributeValueMemberS:
			size += len(tv.Value)
		case *types.AttributeValueMemberN:
			size += len(tv.Value)
		}
	}
	if size > f.maxItemBytes {
		f.maxItemBytes = size
	}
	// Enforce DynamoDB's real 400 KiB item size limit.
	if size > 400*1024 {
		return nil, errors.New("ValidationException: Item size has exceeded the maximum allowed size")
	}
	existing, exists := f.items[pk]
	if in.ConditionExpression != nil {
		switch *in.ConditionExpression {
		case "attribute_not_exists(pk)":
			if exists {
				return nil, &types.ConditionalCheckFailedException{}
			}
		case "version = :prev":
			want := in.ExpressionAttributeValues[":prev"].(*types.AttributeValueMemberN).Value
			if !exists {
				return nil, &types.ConditionalCheckFailedException{}
			}
			got, ok := existing["version"].(*types.AttributeValueMemberN)
			if !ok || got.Value != want {
				return nil, &types.ConditionalCheckFailedException{}
			}
		}
	}
	cp := make(map[string]types.AttributeValue, len(in.Item))
	for k, v := range in.Item {
		cp[k] = v
	}
	f.items[pk] = cp
	return &dynamodb.PutItemOutput{}, nil
}

func (f *fakeDynamoDB) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pk := in.Key["pk"].(*types.AttributeValueMemberS).Value
	item, ok := f.items[pk]
	if !ok {
		return &dynamodb.GetItemOutput{}, nil
	}
	cp := make(map[string]types.AttributeValue, len(item))
	for k, v := range item {
		cp[k] = v
	}
	return &dynamodb.GetItemOutput{Item: cp}, nil
}

func (f *fakeDynamoDB) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pk := in.Key["pk"].(*types.AttributeValueMemberS).Value
	delete(f.items, pk)
	return &dynamodb.DeleteItemOutput{}, nil
}

func TestPolicyStateStoreChunkingAndOptimisticConcurrency(t *testing.T) {
	db := newFakeDynamoDB()
	storeA, err := NewPolicyStateStore(db, "policy-state")
	if err != nil {
		t.Fatal(err)
	}
	dirA := t.TempDir()
	catPathA := filepath.Join(dirA, "vaults", "catalog.sqlite")
	if err := os.MkdirAll(filepath.Dir(catPathA), 0o700); err != nil {
		t.Fatal(err)
	}
	// S30: 450 KiB binary exceeds DynamoDB's 400 KiB item limit when base64-encoded (~600 KiB),
	// so it MUST chunk cleanly across multiple items each below 300 KiB.
	large := make([]byte, 450*1024)
	if _, err := rand.Read(large); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catPathA, large, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := storeA.Sync(context.Background(), dirA); err != nil {
		t.Fatalf("sync large catalog: %v", err)
	}
	if db.maxItemBytes >= 300*1024 {
		t.Fatalf("chunk item too large: %d bytes", db.maxItemBytes)
	}

	// Restore into Task B and verify byte-for-byte equality.
	storeB, err := NewPolicyStateStore(db, "policy-state")
	if err != nil {
		t.Fatal(err)
	}
	dirB := t.TempDir()
	if err := storeB.Restore(context.Background(), dirB); err != nil {
		t.Fatalf("restore into task B: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dirB, "vaults", "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, large) {
		t.Fatal("restored large catalog did not match original bytes")
	}

	// S9: Concurrent writer conflict — Task A commits v2, then Task B (still at v1)
	// attempts to commit a conflicting write. Task B MUST fail with ErrStateConflict
	// and MUST NOT clobber Task A's v2 data.
	v2Data := []byte("authoritative-v2-state-from-task-A")
	if err := os.WriteFile(catPathA, v2Data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := storeA.Sync(context.Background(), dirA); err != nil {
		t.Fatalf("task A commit v2: %v", err)
	}

	staleData := []byte("stale-v1-overwrite-from-task-B")
	if err := os.WriteFile(filepath.Join(dirB, "vaults", "catalog.sqlite"), staleData, 0o600); err != nil {
		t.Fatal(err)
	}
	err = storeB.Sync(context.Background(), dirB)
	if !errors.Is(err, ErrStateConflict) {
		t.Fatalf("overlapping task B sync: got %v, want ErrStateConflict", err)
	}

	// Verify Task C restores Task A's v2 intact.
	storeC, _ := NewPolicyStateStore(db, "policy-state")
	dirC := t.TempDir()
	if err := storeC.Restore(context.Background(), dirC); err != nil {
		t.Fatalf("restore into task C: %v", err)
	}
	gotC, err := os.ReadFile(filepath.Join(dirC, "vaults", "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotC, v2Data) {
		t.Fatalf("task A v2 was clobbered: got %q, want %q", gotC, v2Data)
	}
}

type ambiguousRetryDynamo struct {
	*fakeDynamoDB
	simulateLostResponse bool
}

func (a *ambiguousRetryDynamo) PutItem(ctx context.Context, in *dynamodb.PutItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	out, err := a.fakeDynamoDB.PutItem(ctx, in, optFns...)
	if err == nil && a.simulateLostResponse && in.ConditionExpression != nil {
		// Simulate server committing metadata, response dropped, and SDK retry
		// observing ConditionalCheckFailedException.
		a.simulateLostResponse = false
		return nil, &types.ConditionalCheckFailedException{}
	}
	return out, err
}

// TestPolicyStateStoreReconcilesAmbiguousRetryAndConcurrentRestore verifies S36 & S39.
func TestPolicyStateStoreReconcilesAmbiguousRetryAndConcurrentRestore(t *testing.T) {
	base := newFakeDynamoDB()
	db := &ambiguousRetryDynamo{fakeDynamoDB: base, simulateLostResponse: true}
	st, err := NewPolicyStateStore(db, "policy-state")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	catPath := filepath.Join(dir, "vaults", "catalog.sqlite")
	if err := os.MkdirAll(filepath.Dir(catPath), 0o700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("committed-despite-lost-response")
	if err := os.WriteFile(catPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	// S36: Ambiguous retry sees ConditionalCheckFailedException after commit;
	// Sync MUST reconcile write_id, succeed, and NOT delete committed chunks!
	if err := st.Sync(context.Background(), dir); err != nil {
		t.Fatalf("S36 violated: ambiguous retry failed instead of reconciling: %v", err)
	}
	dirCheck := t.TempDir()
	reader, _ := NewPolicyStateStore(base, "policy-state")
	if err := reader.Restore(context.Background(), dirCheck); err != nil {
		t.Fatalf("S36 violated: committed chunks were deleted on ambiguous retry: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(dirCheck, "vaults", "catalog.sqlite"))
	if !bytes.Equal(got, payload) {
		t.Fatalf("restored mismatch: got %q, want %q", got, payload)
	}

	// S39: Simulate concurrent generation advance deleting v1 chunks while a
	// reader had just read v1 metadata -> Restore retries on v2 and succeeds!
	v1Meta := base.items["state/vaults/catalog.sqlite"]
	v1WID := v1Meta["write_id"].(*types.AttributeValueMemberS).Value
	// Advance to v2 & v3 so v1's chunk gets pruned.
	_ = os.WriteFile(catPath, []byte("gen-2"), 0o600)
	if err := st.Sync(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(catPath, []byte("gen-3-final"), 0o600)
	if err := st.Sync(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	// Feed stale v1 metadata on the first GetItem, then real v3 metadata on retry.
	firstRead := true
	racy := &racyGetDynamo{
		DynamoAPI: base,
		onGetMeta: func(pk string) map[string]types.AttributeValue {
			if pk == "state/vaults/catalog.sqlite" && firstRead {
				firstRead = false
				return v1Meta
			}
			return nil
		},
	}
	_ = v1WID
	rStore, _ := NewPolicyStateStore(racy, "policy-state")
	dirRacy := t.TempDir()
	if err := rStore.Restore(context.Background(), dirRacy); err != nil {
		t.Fatalf("S39 violated: Restore failed on concurrent generation advance: %v", err)
	}
	gotRacy, _ := os.ReadFile(filepath.Join(dirRacy, "vaults", "catalog.sqlite"))
	if !bytes.Equal(gotRacy, []byte("gen-3-final")) {
		t.Fatalf("S39 restore got %q, want gen-3-final", gotRacy)
	}

	// S44: Previous-generation cleanup state survives task replacement.
	// Store A commits gen 1 & gen 2; fresh Store B restores gen 2 and commits gen 3 ->
	// gen 1 chunk MUST be pruned from DynamoDB while gen 2 chunk stays retained.
	freshDB := newFakeDynamoDB()
	storeA, _ := NewPolicyStateStore(freshDB, "policy-state")
	dirA := t.TempDir()
	catA := filepath.Join(dirA, "vaults", "catalog.sqlite")
	_ = os.MkdirAll(filepath.Dir(catA), 0o700)
	_ = os.WriteFile(catA, []byte("gen-1"), 0o600)
	if err := storeA.Sync(context.Background(), dirA); err != nil {
		t.Fatal(err)
	}
	gen1WID := freshDB.items["state/vaults/catalog.sqlite"]["write_id"].(*types.AttributeValueMemberS).Value
	_ = os.WriteFile(catA, []byte("gen-2"), 0o600)
	if err := storeA.Sync(context.Background(), dirA); err != nil {
		t.Fatal(err)
	}
	gen2WID := freshDB.items["state/vaults/catalog.sqlite"]["write_id"].(*types.AttributeValueMemberS).Value

	storeB, _ := NewPolicyStateStore(freshDB, "policy-state")
	dirB := t.TempDir()
	if err := storeB.Restore(context.Background(), dirB); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dirB, "vaults", "catalog.sqlite"), []byte("gen-3"), 0o600)
	if err := storeB.Sync(context.Background(), dirB); err != nil {
		t.Fatal(err)
	}
	gen1ChunkKey := stateChunkPK(filepath.Join("vaults", "catalog.sqlite"), gen1WID, 0)
	gen2ChunkKey := stateChunkPK(filepath.Join("vaults", "catalog.sqlite"), gen2WID, 0)
	if _, exists := freshDB.items[gen1ChunkKey]; exists {
		t.Fatalf("S44 violated: gen-1 chunk %s was stranded after task replacement", gen1ChunkKey)
	}
	if _, exists := freshDB.items[gen2ChunkKey]; !exists {
		t.Fatalf("S39 violated: gen-2 chunk %s should still be retained after gen-3 commit", gen2ChunkKey)
	}
}

type racyGetDynamo struct {
	DynamoAPI
	onGetMeta func(pk string) map[string]types.AttributeValue
}

func (r *racyGetDynamo) GetItem(ctx context.Context, in *dynamodb.GetItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	pk := in.Key["pk"].(*types.AttributeValueMemberS).Value
	if override := r.onGetMeta(pk); override != nil {
		return &dynamodb.GetItemOutput{Item: override}, nil
	}
	return r.DynamoAPI.GetItem(ctx, in, optFns...)
}
