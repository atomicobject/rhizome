//go:build cloudproto_test_recipient

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func newTestState(t *testing.T, pooled bool) *testRecipientState {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal pub: %v", err)
	}
	return &testRecipientState{
		pooled: pooled,
		key:    key,
		pubDER: pubDER,
	}
}

func TestRecipientPooledLifecycleAndGuards(t *testing.T) {
	st := newTestState(t, true)

	// Attest or bind before prepare must fail.
	var nonce [32]byte
	_, _ = rand.Read(nonce[:])
	if _, err := st.handle([]byte(`{"op":"bind","run":"run-1","vault":"alpha"}`)); err == nil {
		t.Fatal("expected bind before prepare to fail")
	}
	attReq, _ := json.Marshal(map[string]string{"nonce": base64.StdEncoding.EncodeToString(nonce[:])})
	if _, err := st.handle(attReq); err == nil {
		t.Fatal("expected attest before bind to fail")
	}

	// Prepare returns ok + public_key once.
	prepRaw, err := st.handle([]byte(`{"op":"prepare"}`))
	if err != nil {
		t.Fatalf("prepare failed: %v", err)
	}
	var prep prepareReply
	if err := json.Unmarshal(prepRaw, &prep); err != nil || !prep.OK || prep.PublicKey == "" {
		t.Fatalf("unexpected prepare reply: %s", prepRaw)
	}
	if _, err := st.handle([]byte(`{"op":"prepare"}`)); err == nil {
		t.Fatal("expected duplicate prepare to fail")
	}

	// Attest before bind still fails.
	if _, err := st.handle(attReq); err == nil {
		t.Fatal("expected attest before bind to fail")
	}

	// Bind locks PCR16 once.
	bindRaw, err := st.handle([]byte(`{"op":"bind","run":"run-1","vault":"alpha"}`))
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	var bindResp bindReply
	if err := json.Unmarshal(bindRaw, &bindResp); err != nil || !bindResp.OK {
		t.Fatalf("unexpected bind reply: %s", bindRaw)
	}
	if _, err := st.handle([]byte(`{"op":"bind","run":"run-1","vault":"beta"}`)); err == nil {
		t.Fatal("expected second bind to fail")
	}

	// Attest returns document bound to run, vault, pcr16, and SAME public key.
	attRaw, err := st.handle(attReq)
	if err != nil {
		t.Fatalf("attest failed: %v", err)
	}
	var att attestReply
	if err := json.Unmarshal(attRaw, &att); err != nil {
		t.Fatalf("unmarshal attest: %v", err)
	}
	if att.PublicKey != prep.PublicKey {
		t.Fatal("attest returned different public_key than prepare")
	}
	docBytes, err := base64.StdEncoding.DecodeString(att.Document)
	if err != nil {
		t.Fatalf("decode document: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(docBytes, &doc); err != nil {
		t.Fatalf("unmarshal document: %v", err)
	}
	wantPCR := extendPCR16([48]byte{}, "run-1", "alpha")
	if doc["test_only"] != true || doc["pooled"] != true || doc["run"] != "run-1" || doc["vault"] != "alpha" || doc["pcr16_locked"] != true {
		t.Fatalf("unexpected pooled doc: %+v", doc)
	}
	if doc["pcr16"] != hex.EncodeToString(wantPCR[:]) {
		t.Fatalf("unexpected pcr16: got %v", doc["pcr16"])
	}

	// Unwrap works on the same RSA key.
	var secret [32]byte
	_, _ = rand.Read(secret[:])
	env, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &st.key.PublicKey, secret[:], []byte(envelopeLabel))
	if err != nil {
		t.Fatalf("encrypt oaep: %v", err)
	}
	unwrapReq, _ := json.Marshal(map[string]string{"envelope": base64.StdEncoding.EncodeToString(env)})
	unwrapRaw, err := st.handle(unwrapReq)
	if err != nil {
		t.Fatalf("unwrap failed: %v", err)
	}
	var unwrapResp unwrapReply
	if err := json.Unmarshal(unwrapRaw, &unwrapResp); err != nil {
		t.Fatalf("unmarshal unwrap: %v", err)
	}
	gotSecret, _ := base64.StdEncoding.DecodeString(unwrapResp.Secret)
	if string(gotSecret) != string(secret[:]) {
		t.Fatal("unwrapped secret mismatch")
	}
}

func TestRecipientV1Unchanged(t *testing.T) {
	st := newTestState(t, false)
	if _, err := st.handle([]byte(`{"op":"prepare"}`)); err == nil {
		t.Fatal("v1 mode must reject pooled op")
	}
	var nonce [32]byte
	_, _ = rand.Read(nonce[:])
	attReq, _ := json.Marshal(map[string]string{"nonce": base64.StdEncoding.EncodeToString(nonce[:])})
	attRaw, err := st.handle(attReq)
	if err != nil {
		t.Fatalf("v1 attest failed: %v", err)
	}
	var att attestReply
	if err := json.Unmarshal(attRaw, &att); err != nil {
		t.Fatalf("unmarshal v1 attest: %v", err)
	}
	docBytes, _ := base64.StdEncoding.DecodeString(att.Document)
	var doc map[string]any
	_ = json.Unmarshal(docBytes, &doc)
	if doc["test_only"] != true || doc["pooled"] != nil {
		t.Fatalf("unexpected v1 doc: %+v", doc)
	}
}
