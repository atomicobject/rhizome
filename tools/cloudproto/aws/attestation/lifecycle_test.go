package attestation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"
)

func TestVaultKeyValidationLifecycleCleanupAndNegativeProbes(t *testing.T) {
	ctx := context.Background()
	backend := newMockAWSBackend(t)
	backend.pcr8ServiceMap[testPCR8Hex] = "ecs.amazonaws.com"
	adminClients := backend.clientsFor(testAdminARN)
	measurements := map[string]string{
		"pcr17":             testPCR17Hex,
		"pcr8_service_name": "ecs.amazonaws.com",
	}

	if _, err := NewVaultKey(VaultKeyConfig{
		Clients: adminClients, Run: "rzm-UPPERCASE123", Vault: testVaultID, Revision: testRevisionID,
		Measurements: measurements, RoleARN: testIssuerRoleARN,
	}); err == nil || !strings.Contains(err.Error(), "rzm-") {
		t.Fatalf("expected invalid run error, got %v", err)
	}
	if _, err := NewVaultKey(VaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr8": testPCR8Hex}, RoleARN: testIssuerRoleARN,
	}); err == nil || !strings.Contains(err.Error(), "pcr0 or pcr17") {
		t.Fatalf("expected pcr0 or pcr17 error, got %v", err)
	}
	if _, err := NewVaultKey(VaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testDebugZeroPCRHex}, RoleARN: testIssuerRoleARN,
	}); err == nil || !strings.Contains(err.Error(), "all-zero") {
		t.Fatalf("expected all-zero error, got %v", err)
	}
	if _, err := NewVaultKey(VaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: measurements, RoleARN: "arn:aws:iam::" + testAccountID + ":root",
	}); err == nil || !strings.Contains(err.Error(), "role_arn") {
		t.Fatalf("expected role_arn error, got %v", err)
	}

	vk, err := NewVaultKey(VaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: measurements, RoleARN: testIssuerRoleARN,
	})
	if err != nil {
		t.Fatalf("NewVaultKey: %v", err)
	}
	vaultSecret := randomBytes(t, 32)
	wrappedBlob, err := vk.Create(ctx, vaultSecret)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(wrappedBlob) == 0 || vk.KeyARN() == "" || vk.State() != KeyStateActive {
		t.Fatalf("unexpected state after Create: state=%s arn=%q", vk.State(), vk.KeyARN())
	}

	rolePol, err := vk.IssuerRolePolicy("")
	if err != nil {
		t.Fatalf("IssuerRolePolicy: %v", err)
	}
	boundary, err := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
	if err != nil {
		t.Fatalf("IssuerPermissionsBoundary: %v", err)
	}
	backend.registerIssuerRole(testIssuerRoleARN, rolePol, boundary)

	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	validDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: []byte("probe-valid"), publicKey: pubSPKI,
		pcrs: map[int][]byte{17: mustHexBytes(t, testPCR17Hex), 8: mustHexBytes(t, testPCR8Hex)},
	})
	wrongDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: []byte("probe-wrong"), publicKey: pubSPKI,
		pcrs: map[int][]byte{17: mustHexBytes(t, testWrongPCRHex), 8: mustHexBytes(t, testPCR8Hex)},
	})
	debugDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: []byte("probe-debug"), publicKey: pubSPKI,
		pcrs: map[int][]byte{17: mustHexBytes(t, testDebugZeroPCRHex), 8: mustHexBytes(t, testDebugZeroPCRHex)},
	})

	probes, err := vk.ProbeNegativeAccess(ctx, ProbeOptions{
		ValidDocument:            validDoc,
		WrongMeasurementDocument: wrongDoc,
		DebugDocument:            debugDoc,
	})
	if err != nil {
		t.Fatalf("ProbeNegativeAccess: %v", err)
	}
	if len(probes) != 9 {
		t.Fatalf("expected 9 legacy probes, got %d", len(probes))
	}
	for _, p := range probes {
		if !p.Denied || p.ErrorCode != "AccessDeniedException" {
			t.Fatalf("probe %s did not deny cleanly: %+v", p.Name, p)
		}
	}

	envVault, err := vk.Wrap(ctx, validDoc, nil)
	if err != nil {
		t.Fatalf("Wrap(nil): %v", err)
	}
	envSession, err := vk.Wrap(ctx, validDoc, randomBytes(t, 32))
	if err != nil {
		t.Fatalf("Wrap(session): %v", err)
	}
	if len(envVault) == 0 || len(envSession) == 0 || bytes.Equal(envVault, envSession) {
		t.Fatal("expected distinct non-empty CMS envelopes")
	}
	if len(backend.assumeRoleCalls) != 1 || backend.assumeRoleCalls[0].RoleARN != testIssuerRoleARN {
		t.Fatalf("expected 1 cached AssumeRole call, got %+v", backend.assumeRoleCalls)
	}
	wantScopeJSON, _ := rolePol.CompactJSON()
	if len(backend.assumeRoleCalls[0].Policy) > MaxSTSSessionPolicyBytes || backend.assumeRoleCalls[0].Policy != wantScopeJSON {
		t.Fatalf("unexpected STS inline session policy")
	}

	report1, err := vk.Close(ctx)
	if err != nil {
		t.Fatalf("Close 1: %v", err)
	}
	if report1.Status != "pending_deletion" || report1.KeyState != "PendingDeletion" ||
		report1.PendingWindowInDays != 7 || report1.AlreadyScheduled || report1.DeletionDate == "" ||
		vk.State() != KeyStateClosed {
		t.Fatalf("unexpected close report 1: %+v state=%s", report1, vk.State())
	}

	if _, err := vk.Wrap(ctx, validDoc, nil); !errors.Is(err, ErrVaultKey) || !strings.Contains(err.Error(), "state closed") {
		t.Fatalf("expected closed state error, got %v", err)
	}

	report2, err := vk.Close(ctx)
	if err != nil {
		t.Fatalf("Close 2: %v", err)
	}
	if report2.Status != "pending_deletion" || !report2.AlreadyScheduled || report2.DeletionDate != report1.DeletionDate {
		t.Fatalf("unexpected idempotent close report 2: %+v", report2)
	}
}

func TestVaultKeyFailClosedOnMisconfiguredKMSResponsesAndProbes(t *testing.T) {
	ctx := context.Background()
	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	doc := signAttestationDocument(t, pki, signDocOptions{
		nonce: []byte("fail-closed-nonce"), publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex)},
	})

	permBackend := newMockAWSBackend(t)
	permBackend.permissiveDecryptBug = true
	vkPerm, err := NewVaultKey(VaultKeyConfig{
		Clients: permBackend.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
	})
	if err != nil {
		t.Fatalf("NewVaultKey perm: %v", err)
	}
	if _, err := vkPerm.Create(ctx, randomBytes(t, 32)); err != nil {
		t.Fatalf("Create perm: %v", err)
	}
	if _, err := vkPerm.ProbeNegativeAccess(ctx, ProbeOptions{ValidDocument: doc}); !errors.Is(err, ErrNegativeProbeFailure) || !strings.Contains(err.Error(), "UNEXPECTED_SUCCESS") {
		t.Fatalf("expected NegativeProbeFailureError, got %v", err)
	}

	ptBackend := newMockAWSBackend(t)
	ptBackend.returnPlaintextBug = true
	vkPT, _ := NewVaultKey(VaultKeyConfig{
		Clients: ptBackend.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
	})
	if _, err := vkPT.Create(ctx, randomBytes(t, 32)); err != nil {
		t.Fatalf("Create pt: %v", err)
	}
	if _, err := vkPT.Wrap(ctx, doc, nil); !errors.Is(err, ErrVaultKey) || !strings.Contains(err.Error(), "Plaintext") {
		t.Fatalf("expected Plaintext rejection, got %v", err)
	}

	mmBackend := newMockAWSBackend(t)
	mmBackend.mismatchedKeyIDBug = true
	vkMM, _ := NewVaultKey(VaultKeyConfig{
		Clients: mmBackend.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
	})
	if _, err := vkMM.Create(ctx, randomBytes(t, 32)); err != nil {
		t.Fatalf("Create mm: %v", err)
	}
	if _, err := vkMM.Wrap(ctx, doc, nil); !errors.Is(err, ErrVaultKey) || !strings.Contains(err.Error(), "mismatched KeyId") {
		t.Fatalf("expected mismatched KeyId rejection, got %v", err)
	}

	wrongAcct := newMockAWSBackend(t)
	wrongAcct.accountID = "999999999999"
	vkWrong, _ := NewVaultKey(VaultKeyConfig{
		Clients: wrongAcct.clientsFor("arn:aws:iam::999999999999:role/other-admin"), Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
	})
	if _, err := vkWrong.Create(ctx, randomBytes(t, 32)); !errors.Is(err, ErrVaultKey) || !strings.Contains(err.Error(), "does not match expected account") {
		t.Fatalf("expected account mismatch rejection, got %v", err)
	}

	partialBackend := newMockAWSBackend(t)
	partialBackend.failEncrypt = true
	vkPartial, _ := NewVaultKey(VaultKeyConfig{
		Clients: partialBackend.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
	})
	if _, err := vkPartial.Create(ctx, randomBytes(t, 32)); err == nil {
		t.Fatal("expected injected Encrypt error")
	}
	if vkPartial.State() != KeyStateNew || vkPartial.KeyARN() == "" {
		t.Fatalf("expected partial key recorded while staying NEW, got state=%s arn=%q", vkPartial.State(), vkPartial.KeyARN())
	}
	partialReport, err := vkPartial.Close(ctx)
	if err != nil {
		t.Fatalf("Close partial: %v", err)
	}
	if partialReport.Status != "pending_deletion" || partialReport.KeyARN != vkPartial.KeyARN() {
		t.Fatalf("unexpected partial close report: %+v", partialReport)
	}
}

func TestRunOwnershipTagDiscoveryPaginationAndIdempotentCleanup(t *testing.T) {
	ctx := context.Background()
	backend := newMockAWSBackend(t)
	backend.listKeysPageSize = 2
	backend.listTagsPageSize = 1
	clients := backend.clientsFor(testAdminARN)

	delDate := testBaseTime.Add(7 * 24 * time.Hour)
	ownedEnabled := backend.seedKey(map[string]string{"RunId": testRunID, "VaultId": testVaultID, "RevisionId": testRevisionID}, "", kmstypes.KeyStateEnabled, nil, false)
	ownedPending := backend.seedKey(map[string]string{"RunId": testRunID, "VaultId": "vault-2", "RevisionId": testRevisionID}, "", kmstypes.KeyStatePendingDeletion, &delDate, false)
	otherRun := backend.seedKey(map[string]string{"RunId": testOtherRunID}, "", kmstypes.KeyStateEnabled, nil, false)
	awsManaged := backend.seedKey(map[string]string{"RunId": testRunID}, kmstypes.KeyManagerTypeAws, kmstypes.KeyStateEnabled, nil, false)
	foreignDenied := backend.seedKey(map[string]string{"RunId": testRunID}, "", kmstypes.KeyStateEnabled, nil, true)

	found, err := FindRunKeys(ctx, clients, testRunID, testAccountID)
	if err != nil {
		t.Fatalf("FindRunKeys: %v", err)
	}
	foundIDs := map[string]bool{}
	for _, item := range found {
		foundIDs[item.KeyID] = true
	}
	if len(foundIDs) != 2 || !foundIDs[ownedEnabled.keyID] || !foundIDs[ownedPending.keyID] {
		t.Fatalf("unexpected found keys: %+v", found)
	}

	reports, err := CleanupRun(ctx, clients, testRunID, testAccountID, 7)
	if err != nil {
		t.Fatalf("CleanupRun: %v", err)
	}
	byID := map[string]DeletionReport{}
	for _, r := range reports {
		byID[r.KeyID] = r
	}
	if len(byID) != 2 ||
		byID[ownedEnabled.keyID].Status != "pending_deletion" || byID[ownedEnabled.keyID].AlreadyScheduled ||
		byID[ownedPending.keyID].Status != "pending_deletion" || !byID[ownedPending.keyID].AlreadyScheduled {
		t.Fatalf("unexpected cleanup reports: %+v", byID)
	}
	if otherRun.keyState != kmstypes.KeyStateEnabled || awsManaged.keyState != kmstypes.KeyStateEnabled || foreignDenied.keyState != kmstypes.KeyStateEnabled {
		t.Fatal("cleanup must not modify foreign, other-run, or AWS-managed keys")
	}
}

func TestSinglePooledKMSKeyWrapsMultipleRevisionsAndBlocksCrossRevisionAndVault(t *testing.T) {
	ctx := context.Background()
	backend := newMockAWSBackend(t)
	adminClients := backend.clientsFor(testAdminARN)
	pcr16Alpha, _ := ExpectedPCR16(testRunID, testVaultID)
	pcr16Beta, _ := ExpectedPCR16(testRunID, testOtherVaultID)

	vk, err := NewPooledVaultKey(PooledVaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, PCR0: testPCR0Hex, RoleARN: testIssuerRoleARN,
	})
	if err != nil {
		t.Fatalf("NewPooledVaultKey: %v", err)
	}
	keyARN, err := vk.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if keyARN != vk.KeyARN() || backend.uniqueKeyCount() != 1 {
		t.Fatalf("expected 1 pooled key, got count=%d arn=%q", backend.uniqueKeyCount(), keyARN)
	}

	vaultRP, _ := vk.IssuerRolePolicy("", "")
	boundary, _ := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
	backend.registerIssuerRole(testIssuerRoleARN, vaultRP, boundary)

	dek1, err := vk.EncryptRevisionDEK(ctx, testRev1, randomBytes(t, 32))
	if err != nil {
		t.Fatalf("EncryptRevisionDEK rev1: %v", err)
	}
	dek2, err := vk.EncryptRevisionDEK(ctx, testRev2, randomBytes(t, 32))
	if err != nil {
		t.Fatalf("EncryptRevisionDEK rev2: %v", err)
	}
	if dek1.KeyARN != keyARN || dek2.KeyARN != keyARN || bytes.Equal(dek1.CiphertextBlob, dek2.CiphertextBlob) || backend.uniqueKeyCount() != 1 {
		t.Fatal("expected two revision DEKs under one stable KMS key")
	}

	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	nonce := []byte("multi-rev-nonce-01")
	validDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex), 16: mustHexBytes(t, pcr16Alpha)},
	})
	wrongPCR0Doc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testWrongPCRHex), 16: mustHexBytes(t, pcr16Alpha)},
	})
	wrongPCR16Doc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex), 16: mustHexBytes(t, pcr16Beta)},
	})
	zeroPCR16Doc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex), 16: mustHexBytes(t, testDebugZeroPCRHex)},
	})
	debugDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testDebugZeroPCRHex), 16: mustHexBytes(t, testDebugZeroPCRHex)},
	})

	probes, err := vk.ProbeNegativeAccess(ctx, PooledProbeOptions{
		Revision:           testRev1,
		WrappedDEK:         &dek1,
		ValidDocument:      validDoc,
		WrongPCR0Document:  wrongPCR0Doc,
		WrongPCR16Document: wrongPCR16Doc,
		ZeroPCR16Document:  zeroPCR16Doc,
		DebugDocument:      debugDoc,
	})
	if err != nil {
		t.Fatalf("pooled ProbeNegativeAccess: %v", err)
	}
	if len(probes) != 13 {
		t.Fatalf("expected 13 pooled probes, got %d", len(probes))
	}
	for _, p := range probes {
		if !p.Denied || p.ErrorCode != "AccessDeniedException" {
			t.Fatalf("pooled probe %s failed: %+v", p.Name, p)
		}
	}

	verifyOpts := &VerifyOptions{RootCert: pki.rootCert, Now: testBaseTime}
	envDEK1, err := vk.VerifyAndWrapRevisionDEK(ctx, VerifyWrapRevisionRequest{
		Nonce: nonce, Document: validDoc, PublicKey: pubSPKI, Revision: testRev1, WrappedDEK: &dek1, Verify: verifyOpts,
	})
	if err != nil || len(envDEK1) == 0 {
		t.Fatalf("VerifyAndWrapRevisionDEK rev1: %v", err)
	}
	envSess1, err := vk.VerifyAndWrapSessionSecret(ctx, VerifyWrapSessionRequest{
		Nonce: nonce, Document: validDoc, PublicKey: pubSPKI, Revision: testRev1, Secret: randomBytes(t, 32), Verify: verifyOpts,
	})
	if err != nil || len(envSess1) == 0 {
		t.Fatalf("VerifyAndWrapSessionSecret rev1: %v", err)
	}
	envDEK2, err := vk.VerifyAndWrapRevisionDEK(ctx, VerifyWrapRevisionRequest{
		Nonce: nonce, Document: validDoc, PublicKey: pubSPKI, Revision: testRev2, WrappedDEK: &dek2, Verify: verifyOpts,
	})
	if err != nil || len(envDEK2) == 0 {
		t.Fatalf("VerifyAndWrapRevisionDEK rev2: %v", err)
	}

	if len(backend.assumeRoleCalls) != 2 {
		t.Fatalf("expected 2 per-revision STS AssumeRole calls, got %d", len(backend.assumeRoleCalls))
	}
	rev1Pol, _ := vk.IssuerRolePolicy(testRev1, "")
	rev2Pol, _ := vk.IssuerRolePolicy(testRev2, "")
	rev1JSON, _ := rev1Pol.CompactJSON()
	rev2JSON, _ := rev2Pol.CompactJSON()
	if backend.assumeRoleCalls[0].Policy != rev1JSON || backend.assumeRoleCalls[1].Policy != rev2JSON {
		t.Fatal("STS inline session policies did not match per-revision policies")
	}

	if _, err := vk.WrapRevisionDEK(ctx, testRev2, dek1, validDoc); !errors.Is(err, ErrVaultKey) || !strings.Contains(err.Error(), "revision does not match") {
		t.Fatalf("expected cross-revision metadata error, got %v", err)
	}
	if _, err := vk.WrapRevisionDEKBlob(ctx, testRev2, dek1.CiphertextBlob, validDoc); err == nil {
		t.Fatal("expected KMS InvalidCiphertextException on raw blob under wrong revision context")
	} else if code, ok := apiErrorCode(err); !ok || code != "InvalidCiphertextException" {
		t.Fatalf("expected InvalidCiphertextException, got %v", err)
	}

	found, err := FindRunKeys(ctx, adminClients, testRunID, testAccountID)
	if err != nil || len(found) != 1 || found[0].KeyARN != keyARN {
		t.Fatalf("FindRunKeys pooled: err=%v items=%+v", err, found)
	}
	rep1, err := vk.Close(ctx)
	if err != nil || rep1.Status != "pending_deletion" || rep1.AlreadyScheduled || rep1.Revision != "" {
		t.Fatalf("unexpected pooled close 1: err=%v rep=%+v", err, rep1)
	}
	rep2, err := vk.Close(ctx)
	if err != nil || !rep2.AlreadyScheduled {
		t.Fatalf("unexpected pooled close 2: err=%v rep=%+v", err, rep2)
	}
	if _, err := vk.WrapRevisionDEK(ctx, testRev1, dek1, validDoc); !errors.Is(err, ErrVaultKey) || !strings.Contains(err.Error(), "state closed") {
		t.Fatalf("expected closed pooled error, got %v", err)
	}
}

func TestCrossVaultIsolationAndPooledFailClosed(t *testing.T) {
	ctx := context.Background()
	backend := newMockAWSBackend(t)
	adminClients := backend.clientsFor(testAdminARN)
	pcr16Alpha, _ := ExpectedPCR16(testRunID, testVaultID)

	vkAlpha, _ := NewPooledVaultKey(PooledVaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, PCR0: testPCR0Hex, RoleARN: testIssuerRoleARN,
	})
	vkBeta, _ := NewPooledVaultKey(PooledVaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testOtherVaultID, PCR0: testPCR0Hex, RoleARN: testIssuerRoleARN,
	})
	arnAlpha, err := vkAlpha.Create(ctx)
	if err != nil {
		t.Fatalf("create alpha: %v", err)
	}
	arnBeta, err := vkBeta.Create(ctx)
	if err != nil {
		t.Fatalf("create beta: %v", err)
	}
	if arnAlpha == arnBeta {
		t.Fatal("distinct vaults must get distinct KMS keys")
	}

	polA, _ := vkAlpha.IssuerRolePolicy("", "")
	polB, _ := vkBeta.IssuerRolePolicy("", "")
	combined := PolicyDocument{
		Version:   iamPolicyVersion,
		Statement: append(polA.Statement, polB.Statement...),
	}
	boundary, _ := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
	backend.registerIssuerRole(testIssuerRoleARN, combined, boundary)

	dekAlpha, _ := vkAlpha.EncryptRevisionDEK(ctx, testRev1, randomBytes(t, 32))
	dekBeta, _ := vkBeta.EncryptRevisionDEK(ctx, testRev1, randomBytes(t, 32))

	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	docAlpha := signAttestationDocument(t, pki, signDocOptions{
		nonce: []byte("cross-vault-nonce"), publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex), 16: mustHexBytes(t, pcr16Alpha)},
	})

	if _, err := vkAlpha.WrapRevisionDEK(ctx, testRev1, dekAlpha, docAlpha); err != nil {
		t.Fatalf("alpha wrap failed: %v", err)
	}
	if _, err := vkBeta.WrapRevisionDEK(ctx, testRev1, dekBeta, docAlpha); err == nil {
		t.Fatal("expected cross-vault decrypt to be denied")
	} else if code, ok := apiErrorCode(err); !ok || code != "AccessDeniedException" {
		t.Fatalf("expected AccessDeniedException on cross-vault wrap, got %v", err)
	}

	reports, err := CleanupRun(ctx, adminClients, testRunID, testAccountID, 7)
	if err != nil || len(reports) != 2 {
		t.Fatalf("CleanupRun cross-vault: err=%v reports=%+v", err, reports)
	}

	for _, tc := range []struct {
		name      string
		plaintext bool
		mismatch  bool
		wantSub   string
	}{
		{"plaintext_bug", true, false, "Plaintext"},
		{"mismatched_key_id", false, true, "mismatched KeyId"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newMockAWSBackend(t)
			b.returnPlaintextBug = tc.plaintext
			b.mismatchedKeyIDBug = tc.mismatch
			vk, _ := NewPooledVaultKey(PooledVaultKeyConfig{
				Clients: b.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, PCR0: testPCR0Hex, RoleARN: testIssuerRoleARN,
			})
			_, _ = vk.Create(ctx)
			dek, _ := vk.EncryptRevisionDEK(ctx, testRev1, randomBytes(t, 32))
			if _, err := vk.WrapRevisionDEK(ctx, testRev1, dek, docAlpha); !errors.Is(err, ErrVaultKey) || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("expected VaultKeyError %q, got %v", tc.wantSub, err)
			}
		})
	}

	permBackend := newMockAWSBackend(t)
	permBackend.permissiveDecryptBug = true
	vkPerm, _ := NewPooledVaultKey(PooledVaultKeyConfig{
		Clients: permBackend.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, PCR0: testPCR0Hex, RoleARN: testIssuerRoleARN,
	})
	_, _ = vkPerm.Create(ctx)
	dekPerm, _ := vkPerm.EncryptRevisionDEK(ctx, testRev1, randomBytes(t, 32))
	if _, err := vkPerm.ProbeNegativeAccess(ctx, PooledProbeOptions{
		Revision: testRev1, WrappedDEK: &dekPerm, ValidDocument: docAlpha,
	}); !errors.Is(err, ErrNegativeProbeFailure) || !strings.Contains(err.Error(), "UNEXPECTED_SUCCESS") {
		t.Fatalf("expected pooled NegativeProbeFailureError, got %v", err)
	}
}

func TestHandshakeAdaptersEnforceStageOrderExpiryBurnAndRegistry(t *testing.T) {
	ctx := context.Background()
	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	nonce := []byte("handshake-nonce-01")
	pcr16Alpha, _ := ExpectedPCR16(testRunID, testVaultID)

	docLegacy := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex)},
	})
	docPooled := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex), 16: mustHexBytes(t, pcr16Alpha)},
	})
	otherDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: []byte("other-nonce"), publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex), 16: mustHexBytes(t, pcr16Alpha)},
	})

	runAdapterChecks := func(t *testing.T, name string, doc []byte, makeAdapter func(nowFn func() time.Time, reg *RecipientRegistry) (HandshakeAdapter, *mockAWSBackend)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			curTime := testBaseTime
			nowFn := func() time.Time { return curTime }
			reg := NewRecipientRegistry()
			adapter, _ := makeAdapter(nowFn, reg)

			var attestFn func(context.Context, []byte, []byte, []byte) error = adapter.Attest
			var wrapFn func(context.Context, []byte, []byte) ([]byte, error) = adapter.Wrap

			if _, err := wrapFn(ctx, doc, nil); !errors.Is(err, ErrAttestation) {
				t.Fatalf("wrap(nil) before attest: want AttestationError, got %v", err)
			}
			if _, err := wrapFn(ctx, doc, randomBytes(t, 32)); !errors.Is(err, ErrAttestation) {
				t.Fatalf("wrap(challenge) before attest: want AttestationError, got %v", err)
			}

			if err := attestFn(ctx, nonce, doc, pubSPKI); err != nil {
				t.Fatalf("Attest: %v", err)
			}
			if err := attestFn(ctx, nonce, doc, pubSPKI); !errors.Is(err, ErrAttestation) {
				t.Fatalf("second Attest: want AttestationError, got %v", err)
			}
			if _, err := wrapFn(ctx, doc, nil); !errors.Is(err, ErrAttestation) {
				t.Fatalf("wrap(nil) before challenge: want AttestationError, got %v", err)
			}
			if _, err := wrapFn(ctx, otherDoc, randomBytes(t, 32)); !errors.Is(err, ErrAttestation) {
				t.Fatalf("wrap with wrong document: want AttestationError, got %v", err)
			}
			chalEnv, err := wrapFn(ctx, doc, randomBytes(t, 32))
			if err != nil || len(chalEnv) == 0 {
				t.Fatalf("challenge Wrap: err=%v len=%d", err, len(chalEnv))
			}
			if _, err := wrapFn(ctx, doc, randomBytes(t, 32)); !errors.Is(err, ErrAttestation) {
				t.Fatalf("second challenge Wrap: want AttestationError, got %v", err)
			}
			relEnv, err := wrapFn(ctx, doc, nil)
			if err != nil || len(relEnv) == 0 {
				t.Fatalf("release Wrap(nil): err=%v len=%d", err, len(relEnv))
			}
			if _, err := wrapFn(ctx, doc, nil); !errors.Is(err, ErrAttestation) {
				t.Fatalf("second release Wrap(nil): want AttestationError, got %v", err)
			}

			adapter2, _ := makeAdapter(nowFn, reg)
			if err := adapter2.Attest(ctx, nonce, doc, pubSPKI); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "repeated recipient") {
				t.Fatalf("expected repeated recipient rejection, got %v", err)
			}

			adapterBurn, burnBackend := makeAdapter(nowFn, nil)
			if err := adapterBurn.Attest(ctx, nonce, doc, pubSPKI); err != nil {
				t.Fatalf("Attest for burn test: %v", err)
			}
			burnBackend.failDecryptErr = awsAPIError("InternalFailure", "ambiguous kms failure")
			if _, err := adapterBurn.Wrap(ctx, doc, randomBytes(t, 32)); err == nil {
				t.Fatal("expected injected KMS failure")
			}
			burnBackend.failDecryptErr = nil
			if _, err := adapterBurn.Wrap(ctx, doc, randomBytes(t, 32)); !errors.Is(err, ErrAttestation) {
				t.Fatalf("burned issuer must reject retry after KMS failure, got %v", err)
			}

			expTime := testBaseTime
			adapterExp, _ := makeAdapter(func() time.Time { return expTime }, nil)
			if err := adapterExp.Attest(ctx, nonce, doc, pubSPKI); err != nil {
				t.Fatalf("Attest for expiry test: %v", err)
			}
			expTime = testBaseTime.Add(DefaultMaxAge)
			if _, err := adapterExp.Wrap(ctx, doc, randomBytes(t, 32)); !errors.Is(err, ErrAttestation) {
				t.Fatalf("expired issuer must reject Wrap, got %v", err)
			}
		})
	}

	runAdapterChecks(t, "legacy_VaultKeyIssuer", docLegacy, func(nowFn func() time.Time, reg *RecipientRegistry) (HandshakeAdapter, *mockAWSBackend) {
		b := newMockAWSBackend(t)
		vk, err := NewVaultKey(VaultKeyConfig{
			Clients: b.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
			Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
		})
		if err != nil {
			t.Fatalf("NewVaultKey: %v", err)
		}
		if _, err := vk.Create(ctx, randomBytes(t, 32)); err != nil {
			t.Fatalf("Create: %v", err)
		}
		rp, _ := vk.IssuerRolePolicy("")
		pb, _ := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
		b.registerIssuerRole(testIssuerRoleARN, rp, pb)
		issuer, err := NewVaultKeyIssuer(vk, &IssuerOptions{RootCert: pki.rootCert, Now: nowFn, Registry: reg})
		if err != nil {
			t.Fatalf("NewVaultKeyIssuer: %v", err)
		}
		return issuer, b
	})

	runAdapterChecks(t, "pooled_PooledRevisionIssuer", docPooled, func(nowFn func() time.Time, reg *RecipientRegistry) (HandshakeAdapter, *mockAWSBackend) {
		b := newMockAWSBackend(t)
		vk, err := NewPooledVaultKey(PooledVaultKeyConfig{
			Clients: b.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, PCR0: testPCR0Hex, RoleARN: testIssuerRoleARN,
		})
		if err != nil {
			t.Fatalf("NewPooledVaultKey: %v", err)
		}
		if _, err := vk.Create(ctx); err != nil {
			t.Fatalf("Create: %v", err)
		}
		rp, _ := vk.IssuerRolePolicy("", "")
		pb, _ := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
		b.registerIssuerRole(testIssuerRoleARN, rp, pb)
		dek, err := vk.EncryptRevisionDEK(ctx, testRev1, randomBytes(t, 32))
		if err != nil {
			t.Fatalf("EncryptRevisionDEK: %v", err)
		}
		issuer, err := NewPooledRevisionIssuer(vk, testRev1, dek, &IssuerOptions{RootCert: pki.rootCert, Now: nowFn, Registry: reg})
		if err != nil {
			t.Fatalf("NewPooledRevisionIssuer: %v", err)
		}
		return issuer, b
	})
}

func TestDeletionReportAndInventoryJSONSerialization(t *testing.T) {
	rep := DeletionReport{
		Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		KeyID: "kid", KeyARN: "arn", Status: "pending_deletion",
		KeyState: "PendingDeletion", DeletionDate: "2026-12-23T17:00:00Z",
		PendingWindowInDays: 7, AlreadyScheduled: false,
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal DeletionReport: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal DeletionReport: %v", err)
	}
	if got["run"] != testRunID || got["status"] != "pending_deletion" || got["already_scheduled"] != false {
		t.Fatalf("unexpected DeletionReport JSON: %s", string(raw))
	}
}

func TestClientsSTSRefreshNotCreatedCloseAndAccessors(t *testing.T) {
	ctx := context.Background()

	if _, err := NewAWSClients(aws.Config{}, nil); err == nil {
		t.Fatal("expected NewAWSClients to require explicit Region")
	}
	clients, err := NewAWSClients(aws.Config{Region: testRegion}, nil)
	if err != nil {
		t.Fatalf("NewAWSClients: %v", err)
	}
	assumedClient, err := clients.AssumedKMS(ctx, ststypes.Credentials{
		AccessKeyId:     aws.String("AKIAEXAMPLE"),
		SecretAccessKey: aws.String("secret"),
		SessionToken:    aws.String("token"),
	}, testRegion)
	if err != nil || assumedClient == nil {
		t.Fatalf("default AssumedKMS factory: err=%v client=%v", err, assumedClient)
	}

	now := testBaseTime
	backend := newMockAWSBackend(t)
	backend.nowFn = func() time.Time { return now }
	adminClients := backend.clientsFor(testAdminARN)

	uncreatedLegacy, err := NewVaultKey(VaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
	})
	if err != nil {
		t.Fatalf("NewVaultKey uncreated: %v", err)
	}
	if uncreatedLegacy.Run() != testRunID || uncreatedLegacy.Vault() != testVaultID ||
		uncreatedLegacy.Revision() != testRevisionID || uncreatedLegacy.RoleARN() != testIssuerRoleARN ||
		uncreatedLegacy.EncryptionContext()["vault"] != testVaultID || uncreatedLegacy.WrappedKey() != nil {
		t.Fatal("unexpected legacy VaultKey accessor values")
	}
	if rep, err := uncreatedLegacy.Close(ctx); err != nil || rep.Status != "not_created" || uncreatedLegacy.State() != KeyStateClosed {
		t.Fatalf("uncreated legacy Close: err=%v rep=%+v", err, rep)
	}

	uncreatedPooled, err := NewPooledVaultKey(PooledVaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, PCR0: testPCR0Hex, RoleARN: testIssuerRoleARN,
	})
	if err != nil {
		t.Fatalf("NewPooledVaultKey uncreated: %v", err)
	}
	wantPCR16, _ := ExpectedPCR16(testRunID, testVaultID)
	if uncreatedPooled.Run() != testRunID || uncreatedPooled.Vault() != testVaultID ||
		uncreatedPooled.PCR0() != testPCR0Hex || uncreatedPooled.PCR16() != wantPCR16 ||
		uncreatedPooled.RoleARN() != testIssuerRoleARN || uncreatedPooled.Measurements()["pcr16"] != wantPCR16 ||
		uncreatedPooled.State() != KeyStateNew || uncreatedPooled.KeyID() != "" {
		t.Fatal("unexpected PooledVaultKey accessor values")
	}
	if rep, err := uncreatedPooled.Close(ctx); err != nil || rep.Status != "not_created" || uncreatedPooled.State() != KeyStateClosed {
		t.Fatalf("uncreated pooled Close: err=%v rep=%+v", err, rep)
	}

	vk, err := NewVaultKey(VaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
	})
	if err != nil {
		t.Fatalf("NewVaultKey: %v", err)
	}
	blob, err := vk.Create(ctx, randomBytes(t, 32))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if vk.KeyID() == "" || !bytes.Equal(vk.WrappedKey(), blob) {
		t.Fatal("unexpected KeyID or WrappedKey after Create")
	}
	rp, _ := vk.IssuerRolePolicy("")
	pb, _ := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
	backend.registerIssuerRole(testIssuerRoleARN, rp, pb)

	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	doc := signAttestationDocument(t, pki, signDocOptions{
		nonce: []byte("sts-refresh"), publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex)},
	})
	if _, err := vk.Wrap(ctx, doc, nil); err != nil {
		t.Fatalf("Wrap 1: %v", err)
	}
	now = now.Add(14*time.Minute + time.Second)
	if _, err := vk.Wrap(ctx, doc, nil); err != nil {
		t.Fatalf("Wrap 2 after STS leeway expiry: %v", err)
	}
	if len(backend.assumeRoleCalls) != 2 {
		t.Fatalf("expected STS session refresh after expiry leeway, got %d AssumeRole calls", len(backend.assumeRoleCalls))
	}

	reattached, err := NewVaultKey(VaultKeyConfig{
		Clients: adminClients, Run: testRunID, Vault: testVaultID, Revision: testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex}, RoleARN: testIssuerRoleARN,
		KeyID: vk.KeyID(), KeyARN: vk.KeyARN(), WrappedKey: vk.WrappedKey(),
	})
	if err != nil || reattached.State() != KeyStateActive {
		t.Fatalf("reattached VaultKey: err=%v state=%v", err, reattached.State())
	}

	backend.permissiveDecryptBug = true
	results, err := vk.ProbeNegativeAccess(ctx, ProbeOptions{ValidDocument: doc, NoErrorOnFailure: true})
	if err != nil {
		t.Fatalf("NoErrorOnFailure probe returned unexpected error: %v", err)
	}
	anyFailed := false
	for _, r := range results {
		if !r.Denied {
			anyFailed = true
		}
	}
	if !anyFailed {
		t.Fatal("expected permissive probe to record non-denied ProbeResult")
	}
}
