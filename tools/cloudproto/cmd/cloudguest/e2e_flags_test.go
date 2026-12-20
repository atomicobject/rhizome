package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestRunGuestE2EFlagValidation(t *testing.T) {
	t.Parallel()
	issuerPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	policyPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuerHex := hex.EncodeToString(issuerPub)
	policyHex := hex.EncodeToString(policyPub)
	gateHex := hex.EncodeToString(gatePriv.PublicKey().Bytes())

	cases := []struct {
		name string
		args []string
	}{
		{
			name: "e2e requires pooled",
			args: []string{"--vault", "v1", "--issuer", issuerHex, "--policy-signer", policyHex, "--delivery-gate-pubkey", gateHex, "--bundle-digest", "sha256:abc"},
		},
		{
			name: "partial e2e missing gate and digest",
			args: []string{"--pooled", "--issuer", issuerHex, "--policy-signer", policyHex},
		},
		{
			name: "bad gate pubkey",
			args: []string{"--pooled", "--issuer", issuerHex, "--policy-signer", policyHex, "--delivery-gate-pubkey", "02" + strings.Repeat("a", 128), "--bundle-digest", "sha256:abc"},
		},
		{
			name: "missing bundle digest",
			args: []string{"--pooled", "--issuer", issuerHex, "--policy-signer", policyHex, "--delivery-gate-pubkey", gateHex},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			err := runGuest(context.Background(), tc.args, bytes.NewReader(nil), &out, guestOptions{
				verifyScratch: func(string) error { return nil },
			})
			if !errors.Is(err, errUsage) {
				t.Fatalf("got %v, want errUsage", err)
			}
		})
	}
}
