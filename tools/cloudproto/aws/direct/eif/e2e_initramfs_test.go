package eif

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildPooledGuestInitramfsE2EPinning(t *testing.T) {
	issuer := strings.Repeat("a", 64)
	policy := strings.Repeat("b", 64)
	gate := "04" + strings.Repeat("c", 128)
	digest := "sha256:" + strings.Repeat("d", 64)

	mods := make(map[string][]byte, len(RequiredGuestModules))
	for _, spec := range RequiredGuestModules {
		mods[spec.Name] = []byte("mod-" + spec.Name)
	}

	baseCfg := PooledInitramfsConfig{
		IssuerHex:       issuer,
		GuestInitBytes:  []byte("init"),
		CloudguestBytes: []byte("guest"),
		RecipientBytes:  []byte("rec"),
		CACertsBytes:    []byte("ca"),
		KernelModules:   mods,
	}
	plainImg, err := BuildPooledGuestInitramfs(baseCfg)
	if err != nil {
		t.Fatalf("plain pooled initramfs: %v", err)
	}

	e2eCfg := baseCfg
	e2eCfg.PolicySignerHex = policy
	e2eCfg.DeliveryGatePubKeyHex = gate
	e2eCfg.BundleDigest = digest
	e2eImg1, err := BuildPooledGuestInitramfs(e2eCfg)
	if err != nil {
		t.Fatalf("e2e pooled initramfs 1: %v", err)
	}
	e2eImg2, err := BuildPooledGuestInitramfs(e2eCfg)
	if err != nil {
		t.Fatalf("e2e pooled initramfs 2: %v", err)
	}
	if !bytes.Equal(e2eImg1, e2eImg2) {
		t.Fatal("e2e pooled initramfs must be deterministic")
	}
	if bytes.Equal(plainImg, e2eImg1) {
		t.Fatal("e2e pinning must change measured initramfs bytes")
	}

	entries, err := ParseCPIOGzEntries(e2eImg1)
	if err != nil {
		t.Fatalf("parse cpio: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(entries["etc/rhizome-guest.json"], &parsed); err != nil {
		t.Fatalf("parse guest config: %v", err)
	}
	if parsed["policy_signer_hex"] != policy || parsed["delivery_gate_pubkey_hex"] != gate || parsed["bundle_digest"] != digest {
		t.Fatalf("unexpected guest config: %#v", parsed)
	}

	// Partial E2E config must be rejected.
	partial := baseCfg
	partial.PolicySignerHex = policy
	if _, err := BuildPooledGuestInitramfs(partial); err == nil {
		t.Fatal("accepted partial E2E initramfs config")
	}
	badGate := e2eCfg
	badGate.DeliveryGatePubKeyHex = "02" + strings.Repeat("c", 128)
	if _, err := BuildPooledGuestInitramfs(badGate); err == nil {
		t.Fatal("accepted non-uncompressed delivery gate pubkey")
	}
}
