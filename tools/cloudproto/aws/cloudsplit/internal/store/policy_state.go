package store

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// PolicyStateFiles are the encrypted local files managed by cloudauth and
// vaultcatalog that cloudpolicy mirrors durably into PolicyStateTable.
var PolicyStateFiles = []string{
	filepath.Join("identity", "links.enc"),
	filepath.Join("vaults", "catalog.sqlite"),
}

// PolicyStateStore durably mirrors cloudpolicy's AEAD-encrypted local state
// files into the KMS-encrypted PolicyStateTable in DynamoDB so stateless
// Fargate tasks survive restarts without an attached filesystem.
type PolicyStateStore struct {
	client DynamoAPI
	table  string
}

func NewPolicyStateStore(client DynamoAPI, table string) (*PolicyStateStore, error) {
	if client == nil || table == "" {
		return nil, errors.New("dynamodb client and policy state table name are required")
	}
	return &PolicyStateStore{client: client, table: table}, nil
}

// Restore hydrates encrypted state files from PolicyStateTable into stateDir
// (creating subdirectories with mode 0700 and files with mode 0600).
func (p *PolicyStateStore) Restore(ctx context.Context, stateDir string) error {
	for _, rel := range PolicyStateFiles {
		pk := "state/" + filepath.ToSlash(rel)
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
			continue
		}
		attr, ok := out.Item["blob"].(*types.AttributeValueMemberS)
		if !ok {
			return fmt.Errorf("malformed state item %q in %s", pk, p.table)
		}
		raw, err := base64.StdEncoding.DecodeString(attr.Value)
		if err != nil {
			return fmt.Errorf("decode state item %q: %w", pk, err)
		}
		dst := filepath.Join(stateDir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(dst, raw, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Sync persists present encrypted state files from stateDir to PolicyStateTable.
func (p *PolicyStateStore) Sync(ctx context.Context, stateDir string) error {
	for _, rel := range PolicyStateFiles {
		src := filepath.Join(stateDir, rel)
		raw, err := os.ReadFile(src)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s for sync: %w", rel, err)
		}
		pk := "state/" + filepath.ToSlash(rel)
		_, err = p.client.PutItem(ctx, &dynamodb.PutItemInput{
			TableName: aws.String(p.table),
			Item: map[string]types.AttributeValue{
				"pk":   &types.AttributeValueMemberS{Value: pk},
				"blob": &types.AttributeValueMemberS{Value: base64.StdEncoding.EncodeToString(raw)},
			},
		})
		if err != nil {
			return fmt.Errorf("sync %s to %s: %w", pk, p.table, err)
		}
	}
	return nil
}
