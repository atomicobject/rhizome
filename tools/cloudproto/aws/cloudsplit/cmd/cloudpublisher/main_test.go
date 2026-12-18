package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// TestPublisherLoadConfigRejectsInlineSecretsInDeployedSSMConfig verifies S45 for cloudpublisher.
func TestPublisherLoadConfigRejectsInlineSecretsInDeployedSSMConfig(t *testing.T) {
	seed := base64.StdEncoding.EncodeToString(make([]byte, 32))
	baseCfg := func() map[string]any {
		return map[string]any{
			"run":               "rzm-0123456789ab",
			"bucket":            "rhizome-objects",
			"pcr0":              strings.Repeat("a", 96),
			"bundle_digest":     "sha256:" + strings.Repeat("b", 64),
			"issuer_role_arn":   "arn:aws:iam::111122223333:role/publisher-key-issuer",
			"assignments_table": "assignments",
			"vault_keys":        map[string]string{"v1": "arn:aws:kms:us-east-1:111122223333:key/k1"},
		}
	}
	t.Setenv("ISSUER_SEED_B64", seed)
	t.Setenv("INTERNAL_AUTH_SECRET", "env-internal")
	t.Setenv("ORIGIN_VERIFY_SECRET", "env-ov")

	baseRaw, _ := json.Marshal(baseCfg())
	t.Setenv("RHIZOME_CLOUD_PUBLISHER_CONFIG", string(baseRaw))
	if _, err := loadConfig(""); err != nil {
		t.Fatalf("valid baseline publisher env config failed: %v", err)
	}

	prohibited := map[string]string{
		"origin_verify_secret": "inline-ov",
		"internal_auth_secret": "inline-internal",
		"issuer_seed_b64":      seed,
		"webhook_secret":       "inline-webhook",
		"github_app_key_pem":   "-----BEGIN RSA PRIVATE KEY-----\n",
	}
	for field, val := range prohibited {
		cfg := baseCfg()
		cfg[field] = val
		raw, _ := json.Marshal(cfg)
		t.Setenv("RHIZOME_CLOUD_PUBLISHER_CONFIG", string(raw))
		if _, err := loadConfig(""); err == nil {
			t.Fatalf("S45 violated: cloudpublisher loadConfig accepted prohibited inline field %q in RHIZOME_CLOUD_PUBLISHER_CONFIG", field)
		}
	}
}
