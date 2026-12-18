package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

type failingDynamo struct{}

func (failingDynamo) PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	return nil, errors.New("dynamodb write unavailable")
}
func (failingDynamo) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{}, nil
}
func (failingDynamo) DeleteItem(context.Context, *dynamodb.DeleteItemInput, ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	return &dynamodb.DeleteItemOutput{}, nil
}

func TestSyncingHandlerFailsClosedWhenPersistenceFails(t *testing.T) {
	dir := t.TempDir()
	catPath := filepath.Join(dir, "vaults", "catalog.sqlite")
	if err := os.MkdirAll(filepath.Dir(catPath), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewPolicyStateStore(failingDynamo{}, "policy-state")
	if err != nil {
		t.Fatal(err)
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = os.WriteFile(catPath, []byte("mutated-catalog"), 0o600)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	h := newSyncingHandler(inner, st, dir)

	// Mutating route MUST NOT acknowledge 200 when DynamoDB commit fails.
	req := httptest.NewRequest(http.MethodPost, "https://d1.cloudfront.net/api/vaults", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("S9 violated: mutating request returned %d instead of 503 on persistence failure", rec.Code)
	}

	// Non-mutating read route bypasses state commit and succeeds.
	readReq := httptest.NewRequest(http.MethodGet, "https://d1.cloudfront.net/api/me", nil)
	readRec := httptest.NewRecorder()
	h.ServeHTTP(readRec, readReq)
	if readRec.Code != http.StatusOK {
		t.Fatalf("read route returned %d, want 200", readRec.Code)
	}
}
