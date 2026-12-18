package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectLedgerPathMatchesDirectPackage(t *testing.T) {
	got := directLedgerPath("/tmp/cloudrouter", "rzm-0123456789ab")
	want := filepath.Join("/tmp/cloudrouter", "rzm-0123456789ab-direct-state.json")
	if got != want {
		t.Fatalf("directLedgerPath: got %q, want %q", got, want)
	}
}

func TestPrepareWritableDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := prepareWritableDir(dir, -1, -1); err != nil {
		t.Fatalf("prepareWritableDir: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("unexpected dir mode: %v", info.Mode())
	}
}

// TestRouterLoadConfigRejectsInlineSecretsInDeployedSSMConfig verifies S45.
func TestRouterLoadConfigRejectsInlineSecretsInDeployedSSMConfig(t *testing.T) {
	baseCfg := func() map[string]any {
		return map[string]any{
			"origin":                 "https://d1.cloudfront.net",
			"publisher_internal_url": "http://10.42.16.10:8081",
			"assignments_table":      "assignments",
			"run":                    "rzm-0123456789ab",
			"bucket":                 "rhizome-objects",
			"policy_signer_hex":      strings.Repeat("a", 64),
		}
	}
	t.Setenv("ORIGIN_VERIFY_SECRET", "env-ov")
	t.Setenv("INTERNAL_AUTH_SECRET", "env-internal")

	baseRaw, _ := json.Marshal(baseCfg())
	t.Setenv("RHIZOME_CLOUD_ROUTER_CONFIG", string(baseRaw))
	if _, err := loadConfig(""); err != nil {
		t.Fatalf("valid baseline router env config failed: %v", err)
	}

	prohibited := map[string]string{
		"origin_verify_secret": "inline-ov",
		"internal_auth_secret": "inline-internal",
		"ca_pem":               "-----BEGIN CERTIFICATE-----\n",
		"client_cert_pem":      "-----BEGIN CERTIFICATE-----\n",
		"client_key_pem":       "-----BEGIN PRIVATE KEY-----\n",
	}
	for field, val := range prohibited {
		cfg := baseCfg()
		cfg[field] = val
		raw, _ := json.Marshal(cfg)
		t.Setenv("RHIZOME_CLOUD_ROUTER_CONFIG", string(raw))
		if _, err := loadConfig(""); err == nil {
			t.Fatalf("S45 violated: cloudrouter loadConfig accepted prohibited inline field %q in RHIZOME_CLOUD_ROUTER_CONFIG", field)
		}
	}
}
