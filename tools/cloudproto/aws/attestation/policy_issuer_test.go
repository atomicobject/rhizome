package attestation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
)

func TestLegacyKMSKeyPolicyAndIAMHelpers(t *testing.T) {
	measurements := map[string]string{
		"pcr17":             testPCR17Hex,
		"pcr8_service_name": "ecs.amazonaws.com",
	}
	kp, err := KMSKeyPolicy(KeyPolicyConfig{
		AccountID:    testAccountID,
		RoleARN:      testIssuerRoleARN,
		Run:          testRunID,
		Vault:        testVaultID,
		Revision:     testRevisionID,
		Measurements: measurements,
	})
	if err != nil {
		t.Fatalf("KMSKeyPolicy: %v", err)
	}
	kpJSON, err := kp.CompactJSON()
	if err != nil || len(kpJSON) >= 32768 {
		t.Fatalf("unexpected key policy size=%d err=%v", len(kpJSON), err)
	}

	keyARN := "arn:aws:kms:" + testRegion + ":" + testAccountID + ":key/11111111-1111-4111-8111-000000000001"
	rp, err := IssuerRolePolicy(keyARN, testRunID, testVaultID, testRevisionID, measurements)
	if err != nil {
		t.Fatalf("IssuerRolePolicy: %v", err)
	}
	rpJSON, _ := rp.CompactJSON()
	if len(rpJSON) > MaxSTSSessionPolicyBytes {
		t.Fatalf("legacy issuer session policy exceeds 2048 bytes: %d", len(rpJSON))
	}

	pb, err := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
	if err != nil {
		t.Fatalf("IssuerPermissionsBoundary: %v", err)
	}
	trust, err := IssuerTrustPolicy(testAdminARN, testRunID)
	if err != nil {
		t.Fatalf("IssuerTrustPolicy: %v", err)
	}
	if trust.Statement[0].Principal.(map[string]any)["AWS"] != testAdminARN {
		t.Fatalf("unexpected trust principal: %#v", trust.Statement[0].Principal)
	}
	if trust.Statement[0].Condition["StringEquals"]["sts:ExternalId"] != testRunID {
		t.Fatalf("unexpected external id condition: %#v", trust.Statement[0].Condition)
	}

	validCtx := map[string]any{
		"aws:PrincipalArn":                          testIssuerRoleARN,
		"aws:ResourceTag/RunId":                     testRunID,
		"kms:EncryptionContextKeys":                 []string{"revision", "run", "vault"},
		"kms:EncryptionContext:run":                 testRunID,
		"kms:EncryptionContext:vault":               testVaultID,
		"kms:EncryptionContext:revision":            testRevisionID,
		"kms:RecipientAttestation:PCR17":            strings.ToUpper(testPCR17Hex),
		"kms:RecipientAttestation:PCR8:ServiceName": "ecs.amazonaws.com",
	}

	if got := evaluateStrictPolicy(t, kp, testIssuerRoleARN, "kms:Decrypt", "*", validCtx, testAccountID, true); got != "allow" {
		t.Fatalf("expected issuer decrypt allow on kp, got %s", got)
	}
	if got := evaluateStrictPolicy(t, rp, testIssuerRoleARN, "kms:Decrypt", keyARN, validCtx, testAccountID, false); got != "allow" {
		t.Fatalf("expected issuer decrypt allow on rp, got %s", got)
	}
	if got := evaluateStrictPolicy(t, pb, testIssuerRoleARN, "kms:Decrypt", keyARN, validCtx, testAccountID, false); got != "allow" {
		t.Fatalf("expected issuer decrypt allow on pb, got %s", got)
	}

	withCtx := func(overrides map[string]any) map[string]any {
		m := make(map[string]any, len(validCtx)+len(overrides))
		for k, v := range validCtx {
			m[k] = v
		}
		for k, v := range overrides {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		return m
	}

	if got := evaluateStrictPolicy(t, kp, testAdminARN, "kms:Decrypt", "*", withCtx(map[string]any{"aws:PrincipalArn": testAdminARN}), testAccountID, true); got != "explicit_deny" {
		t.Fatalf("admin decrypt with valid recipient: want explicit_deny, got %s", got)
	}
	noRecip := withCtx(map[string]any{
		"kms:RecipientAttestation:PCR17":            nil,
		"kms:RecipientAttestation:PCR8:ServiceName": nil,
	})
	if got := evaluateStrictPolicy(t, kp, testAdminARN, "kms:Decrypt", "*", withCtx(map[string]any{
		"aws:PrincipalArn":                          testAdminARN,
		"kms:RecipientAttestation:PCR17":            nil,
		"kms:RecipientAttestation:PCR8:ServiceName": nil,
	}), testAccountID, true); got != "explicit_deny" {
		t.Fatalf("admin decrypt without recipient: want explicit_deny, got %s", got)
	}
	if got := evaluateStrictPolicy(t, kp, testIssuerRoleARN, "kms:Decrypt", "*", noRecip, testAccountID, true); got != "explicit_deny" {
		t.Fatalf("issuer decrypt without recipient: want explicit_deny, got %s", got)
	}
	if got := evaluateStrictPolicy(t, kp, testIssuerRoleARN, "kms:Decrypt", "*", withCtx(map[string]any{"kms:RecipientAttestation:PCR17": testWrongPCRHex}), testAccountID, true); got != "explicit_deny" {
		t.Fatalf("wrong PCR17: want explicit_deny, got %s", got)
	}
	if got := evaluateStrictPolicy(t, kp, testIssuerRoleARN, "kms:Decrypt", "*", withCtx(map[string]any{"kms:RecipientAttestation:PCR8:ServiceName": "eks.amazonaws.com"}), testAccountID, true); got != "explicit_deny" {
		t.Fatalf("wrong service: want explicit_deny, got %s", got)
	}
	if got := evaluateStrictPolicy(t, kp, testIssuerRoleARN, "kms:Decrypt", "*", withCtx(map[string]any{"kms:EncryptionContext:vault": "vault-beta"}), testAccountID, true); got != "explicit_deny" {
		t.Fatalf("wrong vault: want explicit_deny, got %s", got)
	}
	if got := evaluateStrictPolicy(t, kp, testIssuerRoleARN, "kms:Decrypt", "*", withCtx(map[string]any{"kms:EncryptionContextKeys": []string{"revision", "run", "vault", "extra"}}), testAccountID, true); got != "explicit_deny" {
		t.Fatalf("extra context key: want explicit_deny, got %s", got)
	}

	for _, forbidden := range []string{"kms:GenerateDataKey", "kms:DeriveSharedSecret", "kms:ReEncryptTo", "kms:CreateGrant"} {
		if got := evaluateStrictPolicy(t, kp, testIssuerRoleARN, forbidden, "*", validCtx, testAccountID, true); got != "explicit_deny" {
			t.Fatalf("forbidden %s: want explicit_deny, got %s", forbidden, got)
		}
	}
	for _, adminAction := range []string{"kms:PutKeyPolicy", "kms:DescribeKey", "kms:DisableKey", "kms:ScheduleKeyDeletion", "kms:ListResourceTags"} {
		if got := evaluateStrictPolicy(t, kp, testAdminARN, adminAction, "*", map[string]any{"aws:PrincipalArn": testAdminARN}, testAccountID, true); got != "allow" {
			t.Fatalf("admin %s: want allow, got %s", adminAction, got)
		}
	}

	wrongRunTag := withCtx(map[string]any{"aws:ResourceTag/RunId": testOtherRunID})
	if got := evaluateStrictPolicy(t, rp, testIssuerRoleARN, "kms:Decrypt", keyARN, wrongRunTag, testAccountID, false); got != "implicit_deny" {
		t.Fatalf("wrong run tag on rp: want implicit_deny, got %s", got)
	}
	if got := evaluateStrictPolicy(t, pb, testIssuerRoleARN, "kms:Decrypt", keyARN, wrongRunTag, testAccountID, false); got != "implicit_deny" {
		t.Fatalf("wrong run tag on pb: want implicit_deny, got %s", got)
	}
}

func TestPooledKMSPolicyAndRolePolicyEnforceIssuerContextAndPCR0PCR16(t *testing.T) {
	pcr16Alpha, _ := ExpectedPCR16(testRunID, testVaultID)
	pcr16Beta, _ := ExpectedPCR16(testRunID, testOtherVaultID)

	kp, err := PooledKMSKeyPolicy(PooledKeyPolicyConfig{
		AccountID: testAccountID,
		RoleARN:   testIssuerRoleARN,
		Run:       testRunID,
		Vault:     testVaultID,
		PCR0:      testPCR0Hex,
	})
	if err != nil {
		t.Fatalf("PooledKMSKeyPolicy: %v", err)
	}
	kpJSON, _ := kp.CompactJSON()
	if len(kpJSON) >= 32768 {
		t.Fatalf("pooled key policy too large: %d", len(kpJSON))
	}

	keyARN := "arn:aws:kms:" + testRegion + ":" + testAccountID + ":key/22222222-2222-4222-8222-000000000001"
	vaultRP, err := PooledIssuerRolePolicy(keyARN, testRunID, testVaultID, testPCR0Hex, "", nil)
	if err != nil {
		t.Fatalf("PooledIssuerRolePolicy(vault): %v", err)
	}
	rev1SP, err := PooledIssuerRolePolicy(keyARN, testRunID, testVaultID, testPCR0Hex, testRev1, nil)
	if err != nil {
		t.Fatalf("PooledIssuerRolePolicy(rev1): %v", err)
	}
	rev1JSON, _ := rev1SP.CompactJSON()
	if len(rev1JSON) > MaxSTSSessionPolicyBytes {
		t.Fatalf("pooled STS session policy exceeds 2048 bytes: %d", len(rev1JSON))
	}
	pb, err := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
	if err != nil {
		t.Fatalf("IssuerPermissionsBoundary: %v", err)
	}

	validRev1 := map[string]any{
		"aws:PrincipalArn":               testIssuerRoleARN,
		"aws:ResourceTag/RunId":          testRunID,
		"aws:ResourceTag/VaultId":        testVaultID,
		"kms:EncryptionContextKeys":      []string{"revision", "run", "vault"},
		"kms:EncryptionContext:run":      testRunID,
		"kms:EncryptionContext:vault":    testVaultID,
		"kms:EncryptionContext:revision": testRev1,
		"kms:RecipientAttestation:PCR0":  strings.ToUpper(testPCR0Hex),
		"kms:RecipientAttestation:PCR16": strings.ToUpper(pcr16Alpha),
	}
	withCtx := func(overrides map[string]any) map[string]any {
		m := make(map[string]any, len(validRev1)+len(overrides))
		for k, v := range validRev1 {
			m[k] = v
		}
		for k, v := range overrides {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		return m
	}
	validRev2 := withCtx(map[string]any{"kms:EncryptionContext:revision": testRev2})

	for _, ctxMap := range []map[string]any{validRev1, validRev2} {
		if got := evaluateStrictPolicy(t, kp, testIssuerRoleARN, "kms:Decrypt", "*", ctxMap, testAccountID, true); got != "allow" {
			t.Fatalf("kp decrypt: want allow, got %s", got)
		}
		if got := evaluateStrictPolicy(t, vaultRP, testIssuerRoleARN, "kms:Decrypt", keyARN, ctxMap, testAccountID, false); got != "allow" {
			t.Fatalf("vaultRP decrypt: want allow, got %s", got)
		}
		if got := evaluateStrictPolicy(t, pb, testIssuerRoleARN, "kms:Decrypt", keyARN, ctxMap, testAccountID, false); got != "allow" {
			t.Fatalf("pb decrypt: want allow, got %s", got)
		}
	}

	if got := evaluateStrictPolicy(t, rev1SP, testIssuerRoleARN, "kms:Decrypt", keyARN, validRev1, testAccountID, false); got != "allow" {
		t.Fatalf("rev1SP rev1: want allow, got %s", got)
	}
	if got := evaluateStrictPolicy(t, rev1SP, testIssuerRoleARN, "kms:Decrypt", keyARN, validRev2, testAccountID, false); got != "implicit_deny" {
		t.Fatalf("rev1SP rev2: want implicit_deny, got %s", got)
	}

	denyCases := []struct {
		name      string
		principal string
		action    string
		ctx       map[string]any
	}{
		{"admin_decrypt", testAdminARN, "kms:Decrypt", withCtx(map[string]any{"aws:PrincipalArn": testAdminARN})},
		{"no_pcr16", testIssuerRoleARN, "kms:Decrypt", withCtx(map[string]any{"kms:RecipientAttestation:PCR16": nil})},
		{"wrong_pcr16", testIssuerRoleARN, "kms:Decrypt", withCtx(map[string]any{"kms:RecipientAttestation:PCR16": pcr16Beta})},
		{"zero_pcr16", testIssuerRoleARN, "kms:Decrypt", withCtx(map[string]any{"kms:RecipientAttestation:PCR16": testDebugZeroPCRHex})},
		{"wrong_pcr0", testIssuerRoleARN, "kms:Decrypt", withCtx(map[string]any{"kms:RecipientAttestation:PCR0": testWrongPCRHex})},
		{"absent_rev_decrypt", testIssuerRoleARN, "kms:Decrypt", withCtx(map[string]any{"kms:EncryptionContext:revision": nil, "kms:EncryptionContextKeys": []string{"run", "vault"}})},
		{"absent_rev_encrypt", testAdminARN, "kms:Encrypt", withCtx(map[string]any{"aws:PrincipalArn": testAdminARN, "kms:EncryptionContext:revision": nil, "kms:EncryptionContextKeys": []string{"run", "vault"}})},
		{"empty_rev", testIssuerRoleARN, "kms:Decrypt", withCtx(map[string]any{"kms:EncryptionContext:revision": ""})},
		{"wrong_vault", testIssuerRoleARN, "kms:Decrypt", withCtx(map[string]any{"kms:EncryptionContext:vault": testOtherVaultID})},
		{"extra_key", testIssuerRoleARN, "kms:Decrypt", withCtx(map[string]any{"kms:EncryptionContextKeys": []string{"revision", "run", "vault", "extra"}})},
		{"export_generate_data_key", testIssuerRoleARN, "kms:GenerateDataKey", validRev1},
		{"export_derive_shared_secret", testIssuerRoleARN, "kms:DeriveSharedSecret", validRev1},
		{"export_reencrypt_to", testIssuerRoleARN, "kms:ReEncryptTo", validRev1},
		{"export_create_grant", testIssuerRoleARN, "kms:CreateGrant", validRev1},
	}
	for _, tc := range denyCases {
		if got := evaluateStrictPolicy(t, kp, tc.principal, tc.action, "*", tc.ctx, testAccountID, true); got != "explicit_deny" {
			t.Fatalf("%s: want explicit_deny, got %s", tc.name, got)
		}
	}
}

func TestIssuerTemplateAndCreateIssuerRole(t *testing.T) {
	principal := "arn:aws:sts::000000000000:assumed-role/Operator/test"
	run := "rzm-123456789abc"

	tmpl, err := IssuerTemplate(run, principal)
	if err != nil {
		t.Fatalf("IssuerTemplate: %v", err)
	}
	raw, err := json.Marshal(tmpl)
	if err != nil {
		t.Fatalf("marshal template: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal template: %v", err)
	}

	resources := decoded["Resources"].(map[string]any)
	roleProps := resources["Issuer"].(map[string]any)["Properties"].(map[string]any)
	if _, hasManaged := roleProps["ManagedPolicyArns"]; hasManaged {
		t.Fatal("Issuer role must not attach ManagedPolicyArns")
	}
	if roleProps["PermissionsBoundary"].(map[string]any)["Ref"] != "Boundary" {
		t.Fatalf("unexpected PermissionsBoundary: %#v", roleProps["PermissionsBoundary"])
	}
	trustStmts := roleProps["AssumeRolePolicyDocument"].(map[string]any)["Statement"].([]any)
	if len(trustStmts) != 1 || trustStmts[0].(map[string]any)["Principal"].(map[string]any)["AWS"] != principal {
		t.Fatalf("unexpected trust policy: %#v", trustStmts)
	}

	boundaryProps := resources["Boundary"].(map[string]any)["Properties"].(map[string]any)
	boundaryStmts := boundaryProps["PolicyDocument"].(map[string]any)["Statement"].([]any)
	rights := boundaryStmts[0].(map[string]any)
	actions := asStringSlice(rights["Action"])
	if len(actions) != 2 || actions[0] != "kms:Encrypt" || actions[1] != "kms:Decrypt" {
		t.Fatalf("unexpected boundary actions: %v", actions)
	}
	strEq := rights["Condition"].(map[string]any)["StringEquals"].(map[string]any)
	if strEq["aws:ResourceTag/RunId"] != run || strEq["kms:EncryptionContext:run"] != run {
		t.Fatalf("unexpected boundary conditions: %#v", strEq)
	}

	if _, err := IssuerTemplate(run, "*"); err == nil {
		t.Fatal("expected wildcard principal to be rejected")
	}
	if _, err := IssuerTemplate("bad-run", principal); err == nil {
		t.Fatal("expected invalid run ID to be rejected")
	}
	if _, err := IssuerTemplate(run, "arn:aws:iam::000000000000:root"); err == nil {
		t.Fatal("expected root principal to be rejected by IssuerTemplate")
	}

	wantARN := "arn:aws:iam::000000000000:role/" + run + "-issuer"
	cf := &mockCloudFormationClient{
		stackID:      "arn:aws:cloudformation:us-east-1:000000000000:stack/" + run + "-issuer/1",
		pendingPolls: 1,
		outputs: []cftypes.Output{
			{OutputKey: aws.String("IssuerArn"), OutputValue: aws.String(wantARN)},
		},
	}
	gotARN, err := CreateIssuerRole(context.Background(), cf, run, principal, &IssuerRoleOptions{
		PollDelay:   time.Millisecond,
		WaitTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("CreateIssuerRole: %v", err)
	}
	if gotARN != wantARN {
		t.Fatalf("got ARN %q, want %q", gotARN, wantARN)
	}
	if len(cf.createInputs) != 1 {
		t.Fatalf("expected 1 CreateStack call, got %d", len(cf.createInputs))
	}
	in := cf.createInputs[0]
	if aws.ToString(in.StackName) != run+"-issuer" ||
		aws.ToString(in.ClientRequestToken) != run+"-issuer" ||
		in.OnFailure != cftypes.OnFailureDelete ||
		aws.ToInt32(in.TimeoutInMinutes) != 5 ||
		len(in.Capabilities) != 1 || in.Capabilities[0] != cftypes.CapabilityCapabilityNamedIam {
		t.Fatalf("unexpected CreateStack input: %+v", in)
	}
	if cf.describeCalls < 2 {
		t.Fatalf("expected waiter polling + final describe, got %d describe calls", cf.describeCalls)
	}

	cfMissingOut := &mockCloudFormationClient{
		stackID: "arn:aws:cloudformation:us-east-1:000000000000:stack/missing/1",
	}
	if _, err := CreateIssuerRole(context.Background(), cfMissingOut, run, principal, &IssuerRoleOptions{
		PollDelay:   time.Millisecond,
		WaitTimeout: time.Second,
	}); err == nil {
		t.Fatal("expected error when IssuerArn output is missing")
	}
}
