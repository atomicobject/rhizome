// Package store implements DynamoDB and in-memory persistence for split-authority
// Rhizome Cloud state (attested assignments, published revisions, and encrypted policy blobs).
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var ErrNotFound = errors.New("record not found")

// AssignmentStore persists attested Nitro VM assignments and published revisions.
// Publisher/Key Issuer writes; PolicyService and Router read.
type AssignmentStore interface {
	PutAssignment(ctx context.Context, a wire.ActiveAssignment) error
	GetAssignment(ctx context.Context, vault string) (wire.ActiveAssignment, error)
	DeleteAssignment(ctx context.Context, vault string) error

	PutRevision(ctx context.Context, rev wire.PublishedRevision) error
	GetRevision(ctx context.Context, vault string) (wire.PublishedRevision, error)
}

// MemoryAssignmentStore is an in-memory AssignmentStore for offline tests.
type MemoryAssignmentStore struct {
	mu          sync.RWMutex
	assignments map[string]wire.ActiveAssignment
	revisions   map[string]wire.PublishedRevision
}

func NewMemoryAssignmentStore() *MemoryAssignmentStore {
	return &MemoryAssignmentStore{
		assignments: make(map[string]wire.ActiveAssignment),
		revisions:   make(map[string]wire.PublishedRevision),
	}
}

func (m *MemoryAssignmentStore) PutAssignment(_ context.Context, a wire.ActiveAssignment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.assignments[a.Vault] = a
	return nil
}

func (m *MemoryAssignmentStore) GetAssignment(_ context.Context, vault string) (wire.ActiveAssignment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.assignments[vault]
	if !ok {
		return wire.ActiveAssignment{}, ErrNotFound
	}
	return a, nil
}

func (m *MemoryAssignmentStore) DeleteAssignment(_ context.Context, vault string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.assignments, vault)
	return nil
}

func (m *MemoryAssignmentStore) PutRevision(_ context.Context, rev wire.PublishedRevision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revisions[rev.Vault] = rev
	return nil
}

func (m *MemoryAssignmentStore) GetRevision(_ context.Context, vault string) (wire.PublishedRevision, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.revisions[vault]
	if !ok {
		return wire.PublishedRevision{}, ErrNotFound
	}
	return r, nil
}

// DynamoAPI is the minimal DynamoDB subset required by DynamoAssignmentStore.
type DynamoAPI interface {
	PutItem(ctx context.Context, params *dynamodb.PutItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, params *dynamodb.GetItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	DeleteItem(ctx context.Context, params *dynamodb.DeleteItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
}

// DynamoAssignmentStore stores assignments and revisions in DynamoDB using
// strongly consistent reads so revocation and cutover never observe stale heads.
type DynamoAssignmentStore struct {
	client DynamoAPI
	table  string
}

func NewDynamoAssignmentStore(client DynamoAPI, table string) (*DynamoAssignmentStore, error) {
	if client == nil || table == "" {
		return nil, errors.New("dynamodb client and table name are required")
	}
	return &DynamoAssignmentStore{client: client, table: table}, nil
}

func (d *DynamoAssignmentStore) putJSON(ctx context.Context, pk string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	_, err = d.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(d.table),
		Item: map[string]types.AttributeValue{
			"pk":   &types.AttributeValueMemberS{Value: pk},
			"data": &types.AttributeValueMemberS{Value: string(raw)},
		},
	})
	return err
}

func (d *DynamoAssignmentStore) getJSON(ctx context.Context, pk string, dst any) error {
	out, err := d.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(d.table),
		ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: pk},
		},
	})
	if err != nil {
		return err
	}
	if len(out.Item) == 0 {
		return ErrNotFound
	}
	attr, ok := out.Item["data"].(*types.AttributeValueMemberS)
	if !ok {
		return fmt.Errorf("malformed item %q in %s", pk, d.table)
	}
	return json.Unmarshal([]byte(attr.Value), dst)
}

func (d *DynamoAssignmentStore) PutAssignment(ctx context.Context, a wire.ActiveAssignment) error {
	return d.putJSON(ctx, "assign/"+a.Vault, a)
}

func (d *DynamoAssignmentStore) GetAssignment(ctx context.Context, vault string) (wire.ActiveAssignment, error) {
	var a wire.ActiveAssignment
	if err := d.getJSON(ctx, "assign/"+vault, &a); err != nil {
		return wire.ActiveAssignment{}, err
	}
	return a, nil
}

func (d *DynamoAssignmentStore) DeleteAssignment(ctx context.Context, vault string) error {
	_, err := d.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName: aws.String(d.table),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: "assign/" + vault},
		},
	})
	return err
}

func (d *DynamoAssignmentStore) PutRevision(ctx context.Context, rev wire.PublishedRevision) error {
	return d.putJSON(ctx, "rev/"+rev.Vault, rev)
}

func (d *DynamoAssignmentStore) GetRevision(ctx context.Context, vault string) (wire.PublishedRevision, error) {
	var rev wire.PublishedRevision
	if err := d.getJSON(ctx, "rev/"+vault, &rev); err != nil {
		return wire.PublishedRevision{}, err
	}
	return rev, nil
}
