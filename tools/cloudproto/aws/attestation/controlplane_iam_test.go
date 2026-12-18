package attestation

import (
	"strings"
	"testing"
)

const (
	testCognitoPoolARN       = "arn:aws:cognito-idp:" + testRegion + ":" + testAccountID + ":userpool/us-east-1_RhizomePool"
	testSessionTableARN      = "arn:aws:dynamodb:" + testRegion + ":" + testAccountID + ":table/rzm-sessions"
	testPolicyTableARN       = "arn:aws:dynamodb:" + testRegion + ":" + testAccountID + ":table/rzm-policy"
	testAuthorityTableARN    = "arn:aws:dynamodb:" + testRegion + ":" + testAccountID + ":table/rzm-authority"
	testLedgerTableARN       = "arn:aws:dynamodb:" + testRegion + ":" + testAccountID + ":table/rzm-ledger"
	testPlacementTableARN    = "arn:aws:dynamodb:" + testRegion + ":" + testAccountID + ":table/rzm-placement"
	testEnrollmentTableARN   = "arn:aws:dynamodb:" + testRegion + ":" + testAccountID + ":table/rzm-enrollment"
	testDeploymentTableARN   = "arn:aws:dynamodb:" + testRegion + ":" + testAccountID + ":table/rzm-deployments"
	testStagedDeployTableARN = "arn:aws:dynamodb:" + testRegion + ":" + testAccountID + ":table/rzm-staged-deploys"
	testAVPPolicyStoreARN    = "arn:aws:verifiedpermissions::" + testAccountID + ":policy-store/store-0123456789abcdef"
	testParticleKeyARN       = "arn:aws:kms:" + testRegion + ":" + testAccountID + ":key/33333333-3333-4333-8333-000000000001"
	testPolicySignKeyARN     = "arn:aws:kms:" + testRegion + ":" + testAccountID + ":key/44444444-4444-4444-8444-000000000001"
	testBrokerSecretKeyARN   = "arn:aws:kms:" + testRegion + ":" + testAccountID + ":key/55555555-5555-4555-8555-000000000001"
	testBrokerSecretARN      = "arn:aws:secretsmanager:" + testRegion + ":" + testAccountID + ":secret:rzm-model-openai-AbCdEf"
	testOtherSecretARN       = "arn:aws:secretsmanager:" + testRegion + ":" + testAccountID + ":secret:rzm-unrelated-secret-ZyXwVu"
	testBundlePrefixARN      = "arn:aws:s3:::rzm-cloudproto-artifacts/bundles/*"
	testSnapshotPrefixARN    = "arn:aws:s3:::rzm-cloudproto-artifacts/snapshots/*"
	testHostLogGroupARN      = "arn:aws:logs:" + testRegion + ":" + testAccountID + ":log-group:/rhizome/compute-host:*"
)

func mustEval(t *testing.T, doc PolicyDocument, req EvaluationRequest) PolicyDecision {
	t.Helper()
	got, err := EvaluatePolicy(doc, req)
	if err != nil {
		t.Fatalf("EvaluatePolicy(%s, %s): %v", req.Action, req.Resource, err)
	}
	return got
}

func assertDenied(t *testing.T, roleName string, doc PolicyDocument, req EvaluationRequest) {
	t.Helper()
	got := mustEval(t, doc, req)
	if got == PolicyDecisionAllow {
		t.Fatalf("%s MUST be denied action=%s resource=%s ctx=%#v, got allow", roleName, req.Action, req.Resource, req.Context)
	}
}

func assertAllowed(t *testing.T, roleName string, doc PolicyDocument, req EvaluationRequest) {
	t.Helper()
	got := mustEval(t, doc, req)
	if got != PolicyDecisionAllow {
		t.Fatalf("%s expected allow for action=%s resource=%s, got %s", roleName, req.Action, req.Resource, got)
	}
}

func TestRouterSchedulerRolePolicySeparation(t *testing.T) {
	doc, err := RouterSchedulerRolePolicy(RouterSchedulerRolePolicyConfig{
		PlacementTableARN: testPlacementTableARN,
		PolicyTableARN:    testPolicyTableARN,
		AuthorityTableARN: testAuthorityTableARN,
	})
	if err != nil {
		t.Fatalf("RouterSchedulerRolePolicy: %v", err)
	}

	// Legitimate actions allowed.
	assertAllowed(t, "RouterSchedulerRole", doc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testPlacementTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"pk", "hostId", "assignmentId"}},
	})
	assertAllowed(t, "RouterSchedulerRole", doc, EvaluationRequest{
		Action:   "ec2:DescribeInstances",
		Resource: "*",
	})

	// Negative security tests.
	assertDenied(t, "RouterSchedulerRole", doc, EvaluationRequest{Action: "kms:Decrypt", Resource: testParticleKeyARN})
	assertDenied(t, "RouterSchedulerRole", doc, EvaluationRequest{Action: "secretsmanager:GetSecretValue", Resource: testBrokerSecretARN})
	assertDenied(t, "RouterSchedulerRole", doc, EvaluationRequest{Action: "kms:PutKeyPolicy", Resource: testParticleKeyARN})
	assertDenied(t, "RouterSchedulerRole", doc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testPolicyTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"viewers"}},
	})
	assertDenied(t, "RouterSchedulerRole", doc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testAuthorityTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"approved", "approvedUntilMs"}},
	})
	// Even on its own placement table, approval attributes are explicitly denied.
	assertDenied(t, "RouterSchedulerRole", doc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testPlacementTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"approved"}},
	})
	assertDenied(t, "RouterSchedulerRole", doc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testPlacementTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"approvedUntilMs"}},
	})
}

func TestComputeHostRolePolicySeparation(t *testing.T) {
	doc, err := ComputeHostRolePolicy(ComputeHostRolePolicyConfig{
		BundleBucketPrefixARN:   testBundlePrefixARN,
		SnapshotBucketPrefixARN: testSnapshotPrefixARN,
		HostLogGroupARN:         testHostLogGroupARN,
	})
	if err != nil {
		t.Fatalf("ComputeHostRolePolicy: %v", err)
	}

	// Legitimate read-only ciphertext fetch & telemetry logs allowed.
	assertAllowed(t, "ComputeHostRole", doc, EvaluationRequest{
		Action:   "s3:GetObject",
		Resource: "arn:aws:s3:::rzm-cloudproto-artifacts/bundles/particle-a/v1.wasm",
	})
	assertAllowed(t, "ComputeHostRole", doc, EvaluationRequest{
		Action:   "s3:GetObjectVersion",
		Resource: "arn:aws:s3:::rzm-cloudproto-artifacts/bundles/particle-a/v1.wasm",
	})
	assertAllowed(t, "ComputeHostRole", doc, EvaluationRequest{
		Action:   "s3:GetObject",
		Resource: "arn:aws:s3:::rzm-cloudproto-artifacts/snapshots/particle-a/snap.enc",
	})
	assertAllowed(t, "ComputeHostRole", doc, EvaluationRequest{
		Action:   "s3:GetObjectVersion",
		Resource: "arn:aws:s3:::rzm-cloudproto-artifacts/snapshots/particle-a/snap.enc",
	})
	assertAllowed(t, "ComputeHostRole", doc, EvaluationRequest{
		Action:   "logs:PutLogEvents",
		Resource: "arn:aws:logs:" + testRegion + ":" + testAccountID + ":log-group:/rhizome/compute-host:log-stream:i-123",
	})

	// Negative security tests.
	assertDenied(t, "ComputeHostRole", doc, EvaluationRequest{Action: "kms:Decrypt", Resource: testParticleKeyARN})
	assertDenied(t, "ComputeHostRole", doc, EvaluationRequest{Action: "kms:Encrypt", Resource: testParticleKeyARN})
	assertDenied(t, "ComputeHostRole", doc, EvaluationRequest{Action: "kms:PutKeyPolicy", Resource: testParticleKeyARN})
	assertDenied(t, "ComputeHostRole", doc, EvaluationRequest{Action: "secretsmanager:GetSecretValue", Resource: testBrokerSecretARN})
	assertDenied(t, "ComputeHostRole", doc, EvaluationRequest{
		Action:   "s3:PutObject",
		Resource: "arn:aws:s3:::rzm-cloudproto-artifacts/bundles/particle-a/manifest.json",
	})
	assertDenied(t, "ComputeHostRole", doc, EvaluationRequest{
		Action:   "dynamodb:PutItem",
		Resource: testPolicyTableARN,
	})
	assertDenied(t, "ComputeHostRole", doc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testDeploymentTableARN,
	})
}

func TestKeyIssuerRolePolicySeparation(t *testing.T) {
	pcr16, err := ExpectedPCR16(testRunID, testVaultID)
	if err != nil {
		t.Fatalf("ExpectedPCR16: %v", err)
	}
	otherPCR16, _ := ExpectedPCR16(testRunID, testOtherVaultID)

	doc, err := KeyIssuerRolePolicy(KeyIssuerRolePolicyConfig{
		KeyARN:             testParticleKeyARN,
		Run:                testRunID,
		Vault:              testVaultID,
		PCR0:               testPCR0Hex,
		EnrollmentTableARN: testEnrollmentTableARN,
		DeploymentTableARN: testDeploymentTableARN,
	})
	if err != nil {
		t.Fatalf("KeyIssuerRolePolicy: %v", err)
	}

	validCtx := map[string]any{
		"aws:ResourceTag/RunId":          testRunID,
		"aws:ResourceTag/VaultId":        testVaultID,
		"kms:EncryptionContextKeys":      []string{"revision", "run", "vault"},
		"kms:EncryptionContext:run":      testRunID,
		"kms:EncryptionContext:vault":    testVaultID,
		"kms:EncryptionContext:revision": testRev1,
		"kms:RecipientAttestation:PCR0":  strings.ToUpper(testPCR0Hex),
		"kms:RecipientAttestation:PCR16": strings.ToUpper(pcr16),
	}
	cloneWith := func(overrides map[string]any) map[string]any {
		out := make(map[string]any, len(validCtx)+len(overrides))
		for k, v := range validCtx {
			out[k] = v
		}
		for k, v := range overrides {
			if v == nil {
				delete(out, k)
			} else {
				out[k] = v
			}
		}
		return out
	}

	// Legitimate attested decrypt & read-only enrollment/deployment lookups allowed.
	assertAllowed(t, "KeyIssuerRole", doc, EvaluationRequest{
		Action:   "kms:Decrypt",
		Resource: testParticleKeyARN,
		Context:  validCtx,
	})
	assertAllowed(t, "KeyIssuerRole", doc, EvaluationRequest{
		Action:   "dynamodb:GetItem",
		Resource: testEnrollmentTableARN,
	})

	// Negative security tests.
	assertDenied(t, "KeyIssuerRole", doc, EvaluationRequest{Action: "kms:PutKeyPolicy", Resource: testParticleKeyARN})
	assertDenied(t, "KeyIssuerRole", doc, EvaluationRequest{Action: "secretsmanager:GetSecretValue", Resource: testBrokerSecretARN})
	// kms:Decrypt without PCR0 or PCR16 attestation conditions -> explicitly denied!
	if got := mustEval(t, doc, EvaluationRequest{
		Action:   "kms:Decrypt",
		Resource: testParticleKeyARN,
		Context:  cloneWith(map[string]any{"kms:RecipientAttestation:PCR0": nil}),
	}); got != PolicyDecisionExplicitDeny {
		t.Fatalf("KeyIssuerRole kms:Decrypt without PCR0: want explicit_deny, got %s", got)
	}
	if got := mustEval(t, doc, EvaluationRequest{
		Action:   "kms:Decrypt",
		Resource: testParticleKeyARN,
		Context:  cloneWith(map[string]any{"kms:RecipientAttestation:PCR16": nil}),
	}); got != PolicyDecisionExplicitDeny {
		t.Fatalf("KeyIssuerRole kms:Decrypt without PCR16: want explicit_deny, got %s", got)
	}
	if got := mustEval(t, doc, EvaluationRequest{
		Action:   "kms:Decrypt",
		Resource: testParticleKeyARN,
		Context:  cloneWith(map[string]any{"kms:RecipientAttestation:PCR0": testWrongPCRHex}),
	}); got != PolicyDecisionExplicitDeny {
		t.Fatalf("KeyIssuerRole kms:Decrypt wrong PCR0: want explicit_deny, got %s", got)
	}
	if got := mustEval(t, doc, EvaluationRequest{
		Action:   "kms:Decrypt",
		Resource: testParticleKeyARN,
		Context:  cloneWith(map[string]any{"kms:RecipientAttestation:PCR16": otherPCR16}),
	}); got != PolicyDecisionExplicitDeny {
		t.Fatalf("KeyIssuerRole kms:Decrypt wrong PCR16: want explicit_deny, got %s", got)
	}
	// KeyIssuer cannot write enrollment or policy tables.
	assertDenied(t, "KeyIssuerRole", doc, EvaluationRequest{Action: "dynamodb:PutItem", Resource: testEnrollmentTableARN})
	assertDenied(t, "KeyIssuerRole", doc, EvaluationRequest{Action: "dynamodb:UpdateItem", Resource: testPolicyTableARN})
}

func TestAPIBrokerRolePolicySeparation(t *testing.T) {
	doc, err := APIBrokerRolePolicy(APIBrokerRolePolicyConfig{
		Region:             testRegion,
		BrokerSecretARN:    testBrokerSecretARN,
		BrokerSecretKeyARN: testBrokerSecretKeyARN,
		AuthorityTableARN:  testAuthorityTableARN,
		LedgerTableARN:     testLedgerTableARN,
		PolicyTableARN:     testPolicyTableARN,
	})
	if err != nil {
		t.Fatalf("APIBrokerRolePolicy: %v", err)
	}

	// Legitimate broker operations allowed.
	assertAllowed(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "secretsmanager:GetSecretValue",
		Resource: testBrokerSecretARN,
	})
	assertAllowed(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "kms:Decrypt",
		Resource: testBrokerSecretKeyARN,
		Context: map[string]any{
			"kms:ViaService":                  "secretsmanager." + testRegion + ".amazonaws.com",
			"kms:EncryptionContext:SecretARN": testBrokerSecretARN,
		},
	})
	assertAllowed(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "dynamodb:PutItem",
		Resource: testAuthorityTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"pk", "grantDigest", "challenge", "purgeAt"}},
	})
	assertAllowed(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "dynamodb:DeleteItem",
		Resource: testAuthorityTableARN,
		Context:  map[string]any{"dynamodb:EnclosingOperation": []string{"TransactWriteItems"}},
	})
	assertAllowed(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testLedgerTableARN,
		Context:  map[string]any{"dynamodb:EnclosingOperation": []string{"TransactWriteItems"}},
	})

	// Negative security tests:
	// 1. CANNOT approve challenges (UpdateItem or PutItem with approved / approvedUntilMs).
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testAuthorityTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"approved", "approvedUntilMs"}},
	})
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "dynamodb:PutItem",
		Resource: testAuthorityTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"pk", "grantDigest", "challenge", "approved"}},
	})
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "dynamodb:PutItem",
		Resource: testAuthorityTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"pk", "grantDigest", "challenge", "approvedUntilMs"}},
	})
	// Absent dynamodb:Attributes MUST NOT bypass ForAllValues:StringEquals!
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{
		Action:   "dynamodb:PutItem",
		Resource: testAuthorityTableARN,
		Context:  map[string]any{},
	})
	// 2. CANNOT modify policy tables.
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{Action: "dynamodb:UpdateItem", Resource: testPolicyTableARN})
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{Action: "dynamodb:PutItem", Resource: testPolicyTableARN})
	// 3. CANNOT decrypt Particle KMS keys or read unrelated secrets.
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{Action: "kms:Decrypt", Resource: testParticleKeyARN})
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{Action: "kms:Decrypt", Resource: testBrokerSecretKeyARN})
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{Action: "secretsmanager:GetSecretValue", Resource: testOtherSecretARN})
	assertDenied(t, "APIBrokerRole", doc, EvaluationRequest{Action: "kms:PutKeyPolicy", Resource: testBrokerSecretKeyARN})
}

func TestPublisherPolicyServiceAndSignInRolePolicies(t *testing.T) {
	pubDoc, err := PublisherRolePolicy(PublisherRolePolicyConfig{
		KeyARN:                  testParticleKeyARN,
		Run:                     testRunID,
		Vault:                   testVaultID,
		BundleBucketPrefixARN:   testBundlePrefixARN,
		SnapshotBucketPrefixARN: testSnapshotPrefixARN,
		StagedDeployTableARN:    testStagedDeployTableARN,
	})
	if err != nil {
		t.Fatalf("PublisherRolePolicy: %v", err)
	}
	assertAllowed(t, "PublisherRole", pubDoc, EvaluationRequest{
		Action:   "s3:PutObject",
		Resource: "arn:aws:s3:::rzm-cloudproto-artifacts/bundles/particle-a/v2.wasm",
	})
	assertAllowed(t, "PublisherRole", pubDoc, EvaluationRequest{
		Action:   "s3:GetObject",
		Resource: "arn:aws:s3:::rzm-cloudproto-artifacts/bundles/particle-a/v2.wasm",
	})
	assertAllowed(t, "PublisherRole", pubDoc, EvaluationRequest{
		Action:   "s3:GetObjectVersion",
		Resource: "arn:aws:s3:::rzm-cloudproto-artifacts/snapshots/particle-a/snap.enc",
	})
	assertAllowed(t, "PublisherRole", pubDoc, EvaluationRequest{
		Action:   "kms:Encrypt",
		Resource: testParticleKeyARN,
		Context: map[string]any{
			"aws:ResourceTag/RunId":          testRunID,
			"aws:ResourceTag/VaultId":        testVaultID,
			"kms:EncryptionContextKeys":      []string{"revision", "run", "vault"},
			"kms:EncryptionContext:run":      testRunID,
			"kms:EncryptionContext:vault":    testVaultID,
			"kms:EncryptionContext:revision": testRev1,
		},
	})
	assertDenied(t, "PublisherRole", pubDoc, EvaluationRequest{Action: "kms:Decrypt", Resource: testParticleKeyARN})
	assertDenied(t, "PublisherRole", pubDoc, EvaluationRequest{Action: "secretsmanager:GetSecretValue", Resource: testBrokerSecretARN})
	assertDenied(t, "PublisherRole", pubDoc, EvaluationRequest{Action: "kms:PutKeyPolicy", Resource: testParticleKeyARN})
	assertDenied(t, "PublisherRole", pubDoc, EvaluationRequest{Action: "dynamodb:UpdateItem", Resource: testPolicyTableARN})

	polDoc, err := PolicyServiceRolePolicy(PolicyServiceRolePolicyConfig{
		AVPPolicyStoreARN:   testAVPPolicyStoreARN,
		PolicyTableARN:      testPolicyTableARN,
		AuthorityTableARN:   testAuthorityTableARN,
		PolicySigningKeyARN: testPolicySignKeyARN,
	})
	if err != nil {
		t.Fatalf("PolicyServiceRolePolicy: %v", err)
	}
	assertAllowed(t, "PolicyServiceRole", polDoc, EvaluationRequest{
		Action:   "verifiedpermissions:IsAuthorizedWithToken",
		Resource: testAVPPolicyStoreARN,
	})
	assertAllowed(t, "PolicyServiceRole", polDoc, EvaluationRequest{
		Action:   "dynamodb:UpdateItem",
		Resource: testAuthorityTableARN,
		Context:  map[string]any{"dynamodb:Attributes": []string{"pk", "grantDigest", "challenge", "approved", "approvedUntilMs"}},
	})
	assertAllowed(t, "PolicyServiceRole", polDoc, EvaluationRequest{
		Action:   "kms:Sign",
		Resource: testPolicySignKeyARN,
	})
	assertDenied(t, "PolicyServiceRole", polDoc, EvaluationRequest{Action: "kms:Decrypt", Resource: testParticleKeyARN})
	assertDenied(t, "PolicyServiceRole", polDoc, EvaluationRequest{Action: "kms:Decrypt", Resource: testPolicySignKeyARN})
	assertDenied(t, "PolicyServiceRole", polDoc, EvaluationRequest{Action: "secretsmanager:GetSecretValue", Resource: testBrokerSecretARN})
	assertDenied(t, "PolicyServiceRole", polDoc, EvaluationRequest{Action: "kms:PutKeyPolicy", Resource: testPolicySignKeyARN})

	signInDoc, err := SignInRolePolicy(SignInRolePolicyConfig{
		CognitoUserPoolARN: testCognitoPoolARN,
		SessionTableARN:    testSessionTableARN,
	})
	if err != nil {
		t.Fatalf("SignInRolePolicy: %v", err)
	}
	assertAllowed(t, "SignInRole", signInDoc, EvaluationRequest{
		Action:   "cognito-idp:GetUser",
		Resource: testCognitoPoolARN,
	})
	assertAllowed(t, "SignInRole", signInDoc, EvaluationRequest{
		Action:   "dynamodb:PutItem",
		Resource: testSessionTableARN,
	})
	assertDenied(t, "SignInRole", signInDoc, EvaluationRequest{Action: "kms:Decrypt", Resource: testParticleKeyARN})
	assertDenied(t, "SignInRole", signInDoc, EvaluationRequest{Action: "secretsmanager:GetSecretValue", Resource: testBrokerSecretARN})
	assertDenied(t, "SignInRole", signInDoc, EvaluationRequest{Action: "dynamodb:UpdateItem", Resource: testPolicyTableARN})
}

func TestEvaluatePolicyResourcePolicyAndOperators(t *testing.T) {
	pcr16, _ := ExpectedPCR16(testRunID, testVaultID)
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
	validCtx := map[string]any{
		"aws:PrincipalArn":               testIssuerRoleARN,
		"kms:EncryptionContextKeys":      []string{"revision", "run", "vault"},
		"kms:EncryptionContext:run":      testRunID,
		"kms:EncryptionContext:vault":    testVaultID,
		"kms:EncryptionContext:revision": testRev1,
		"kms:RecipientAttestation:PCR0":  testPCR0Hex,
		"kms:RecipientAttestation:PCR16": pcr16,
	}
	if got := mustEval(t, kp, EvaluationRequest{
		PrincipalARN:     testIssuerRoleARN,
		Action:           "kms:Decrypt",
		Resource:         "*",
		Context:          validCtx,
		AccountID:        testAccountID,
		IsResourcePolicy: true,
	}); got != PolicyDecisionAllow {
		t.Fatalf("PooledKMSKeyPolicy valid issuer decrypt: want allow, got %s", got)
	}
	if got := mustEval(t, kp, EvaluationRequest{
		PrincipalARN:     testAdminARN,
		Action:           "kms:Decrypt",
		Resource:         "*",
		Context:          map[string]any{"aws:PrincipalArn": testAdminARN},
		AccountID:        testAccountID,
		IsResourcePolicy: true,
	}); got != PolicyDecisionExplicitDeny {
		t.Fatalf("PooledKMSKeyPolicy non-issuer decrypt: want explicit_deny, got %s", got)
	}
}

func TestEvaluatePolicyNegatedOperatorsOnAbsentKeyMatchAWS(t *testing.T) {
	operators := []struct {
		op  string
		val string
	}{
		{"StringNotEquals", "expected"},
		{"StringNotEqualsIgnoreCase", "EXPECTED"},
		{"StringNotLike", "expected*"},
		{"ArnNotEquals", testIssuerRoleARN},
		{"ArnNotLike", "arn:aws:iam::123456789012:role/*"},
	}

	for _, tc := range operators {
		t.Run(tc.op, func(t *testing.T) {
			// Deny with negated operator triggers when key is absent (matching AWS IAM).
			denyDoc := PolicyDocument{
				Version: iamPolicyVersion,
				Statement: []PolicyStatement{
					{
						Sid:      "AllowAll",
						Effect:   "Allow",
						Action:   "s3:GetObject",
						Resource: "*",
					},
					{
						Sid:      "DenyIfNotExpected",
						Effect:   "Deny",
						Action:   "s3:GetObject",
						Resource: "*",
						Condition: map[string]map[string]any{
							tc.op: {"custom:tag": tc.val},
						},
					},
				},
			}
			if got := mustEval(t, denyDoc, EvaluationRequest{
				Action:   "s3:GetObject",
				Resource: "arn:aws:s3:::bucket/key",
				Context:  map[string]any{},
			}); got != PolicyDecisionExplicitDeny {
				t.Fatalf("Deny with %s on absent key: want explicit_deny, got %s", tc.op, got)
			}

			// Allow with negated operator + Null:false does NOT allow when key is absent.
			allowWithNullGuard := PolicyDocument{
				Version: iamPolicyVersion,
				Statement: []PolicyStatement{
					{
						Sid:      "AllowIfPresentAndNotExpected",
						Effect:   "Allow",
						Action:   "s3:GetObject",
						Resource: "*",
						Condition: map[string]map[string]any{
							tc.op:  {"custom:tag": tc.val},
							"Null": {"custom:tag": "false"},
						},
					},
				},
			}
			if got := mustEval(t, allowWithNullGuard, EvaluationRequest{
				Action:   "s3:GetObject",
				Resource: "arn:aws:s3:::bucket/key",
				Context:  map[string]any{},
			}); got != PolicyDecisionImplicitDeny {
				t.Fatalf("Allow with %s + Null:false on absent key: want implicit_deny, got %s", tc.op, got)
			}
		})
	}
}
