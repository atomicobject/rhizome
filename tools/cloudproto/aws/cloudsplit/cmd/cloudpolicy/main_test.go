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

func TestSyncingHandlerQuarantinesTaskOnPersistenceFailure(t *testing.T) {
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
	fatalCalled := false
	h := newSyncingHandler(inner, st, dir, func(error) { fatalCalled = true })

	// Before any failure, reads succeed.
	readReq := httptest.NewRequest(http.MethodGet, "https://d1.cloudfront.net/api/me", nil)
	readRec := httptest.NewRecorder()
	h.ServeHTTP(readRec, readReq)
	if readRec.Code != http.StatusOK {
		t.Fatalf("read route before failure returned %d, want 200", readRec.Code)
	}

	// Mutating route MUST NOT acknowledge 200 when DynamoDB commit fails.
	req := httptest.NewRequest(http.MethodPost, "https://d1.cloudfront.net/api/vaults", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !fatalCalled {
		t.Fatalf("S9 violated: mutating request returned %d (fatal=%v), want 503 + fatal quarantine", rec.Code, fatalCalled)
	}

	// S9: After failed commit, ALL subsequent reads, health checks, and mutations MUST fail closed (503).
	for _, path := range []string{"/healthz", "/api/me", "/api/vaults"} {
		method := http.MethodGet
		if path == "/api/vaults" {
			method = http.MethodPost
		}
		qReq := httptest.NewRequest(method, "https://d1.cloudfront.net"+path, nil)
		qRec := httptest.NewRecorder()
		h.ServeHTTP(qRec, qReq)
		if qRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("S9 violated: quarantined handler served %d on %s %s, want 503", qRec.Code, method, path)
		}
	}
}

func TestLoadConfigRejectsInlineSecretsInDeployedSSMConfig(t *testing.T) {
	t.Setenv("RHIZOME_CLOUD_POLICY_CONFIG", `{"origin":"https://d1.cloudfront.net","assignments_table":"a","bundle_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","broker_seed_b64":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}`)
	if _, err := loadConfig(""); err == nil {
		t.Fatal("S38 violated: loadConfig accepted inline broker_seed_b64 in RHIZOME_CLOUD_POLICY_CONFIG")
	}
}
