package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseConfigPooledE2E(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"pooled":                   true,
		"issuer_hex":               strings.Repeat("a", 64),
		"policy_signer_hex":        strings.Repeat("b", 64),
		"delivery_gate_pubkey_hex": "04" + strings.Repeat("c", 128),
		"bundle_digest":            "sha256:" + strings.Repeat("d", 64),
		"vsock_port":               5000,
		"health_port":              5001,
		"tmpfs_mib":                128,
		"modules":                  []string{"nsm.ko"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseConfig(raw)
	if err != nil {
		t.Fatalf("valid pooled E2E config rejected: %v", err)
	}
	if cfg.PolicySignerHex != strings.Repeat("b", 64) || cfg.BundleDigest != "sha256:"+strings.Repeat("d", 64) {
		t.Fatalf("unexpected parsed E2E fields: %+v", cfg)
	}

	// Reject partial E2E fields.
	partial, _ := json.Marshal(map[string]any{
		"pooled":            true,
		"issuer_hex":        strings.Repeat("a", 64),
		"policy_signer_hex": strings.Repeat("b", 64),
		"vsock_port":        5000,
		"health_port":       5001,
		"tmpfs_mib":         128,
		"modules":           []string{"nsm.ko"},
	})
	if _, err := ParseConfig(partial); err == nil {
		t.Fatal("accepted partial E2E config")
	}

	// Reject E2E fields in non-pooled mode.
	legacy, _ := json.Marshal(map[string]any{
		"vault":                    "v1",
		"issuer_hex":               strings.Repeat("a", 64),
		"policy_signer_hex":        strings.Repeat("b", 64),
		"delivery_gate_pubkey_hex": "04" + strings.Repeat("c", 128),
		"bundle_digest":            "sha256:" + strings.Repeat("d", 64),
		"vsock_port":               5000,
		"health_port":              5001,
		"tmpfs_mib":                128,
		"max_line_bytes":           65536,
		"modules":                  []string{"nsm.ko"},
	})
	if _, err := ParseConfig(legacy); err == nil {
		t.Fatal("accepted E2E fields in non-pooled mode")
	}
}
