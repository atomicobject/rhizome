package main

import (
	"bytes"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

type fakePooledNSM struct {
	pcr16              [pcrSHA384Bytes]byte
	locked             bool
	calls              []string
	attestNonces       [][]byte
	attestPublicKeys   [][]byte
	describeBeforeErr  error
	describeAfterErr   error
	describeCalls      int
	extendErr          error
	extendOverride     []byte
	lockErr            error
	skipActualLock     bool
	verifyDataOverride []byte
	attestErr          error
	attestDoc          []byte
}

func (f *fakePooledNSM) DescribePCR(index uint16) (bool, []byte, error) {
	if index != pooledPCRIndex {
		return false, nil, errors.New("unexpected pcr index")
	}
	f.calls = append(f.calls, "describe")
	f.describeCalls++
	if f.describeCalls == 1 && f.describeBeforeErr != nil {
		return false, nil, f.describeBeforeErr
	}
	if f.describeCalls >= 2 && f.describeAfterErr != nil {
		return false, nil, f.describeAfterErr
	}
	if f.describeCalls >= 2 && f.verifyDataOverride != nil {
		return f.locked, append([]byte(nil), f.verifyDataOverride...), nil
	}
	return f.locked, append([]byte(nil), f.pcr16[:]...), nil
}

func (f *fakePooledNSM) ExtendPCR(index uint16, data []byte) ([]byte, error) {
	if index != pooledPCRIndex {
		return nil, errors.New("unexpected pcr index")
	}
	f.calls = append(f.calls, "extend")
	if f.extendErr != nil {
		return nil, f.extendErr
	}
	if f.locked {
		return nil, errors.New("nsm error: ReadOnlyIndex")
	}
	h := sha512.New384()
	h.Write(f.pcr16[:])
	h.Write(data)
	h.Sum(f.pcr16[:0])
	if f.extendOverride != nil {
		return append([]byte(nil), f.extendOverride...), nil
	}
	return append([]byte(nil), f.pcr16[:]...), nil
}

func (f *fakePooledNSM) LockPCR(index uint16) error {
	if index != pooledPCRIndex {
		return errors.New("unexpected pcr index")
	}
	f.calls = append(f.calls, "lock")
	if f.lockErr != nil {
		return f.lockErr
	}
	if !f.skipActualLock {
		f.locked = true
	}
	return nil
}

func (f *fakePooledNSM) Attest(nonce, publicKey []byte) ([]byte, error) {
	f.calls = append(f.calls, "attest")
	f.attestNonces = append(f.attestNonces, append([]byte(nil), nonce...))
	f.attestPublicKeys = append(f.attestPublicKeys, append([]byte(nil), publicKey...))
	if f.attestErr != nil {
		return nil, f.attestErr
	}
	if len(f.attestDoc) > 0 {
		return append([]byte(nil), f.attestDoc...), nil
	}
	out := append([]byte("pooled-doc:"), nonce...)
	out = append(out, f.pcr16[:]...)
	return out, nil
}

func (f *fakePooledNSM) Close() error { return nil }

func TestVaultBindingCanonicalAndDomainSeparated(t *testing.T) {
	run := "rzm-a1b2c3d4e5f6"
	vault := "vault-alpha-01"

	got, err := encodeVaultBinding(run, vault)
	if err != nil {
		t.Fatalf("encodeVaultBinding: %v", err)
	}

	var want []byte
	for _, part := range []string{vaultBindingDomain, run, vault} {
		want = binary.BigEndian.AppendUint32(want, uint32(len(part)))
		want = append(want, part...)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("canonical vault binding mismatch:\ngot:  %x\nwant: %x", got, want)
	}

	b1, err := encodeVaultBinding("ab", "c")
	if err != nil {
		t.Fatalf("encodeVaultBinding(ab, c): %v", err)
	}
	b2, err := encodeVaultBinding("a", "bc")
	if err != nil {
		t.Fatalf("encodeVaultBinding(a, bc): %v", err)
	}
	if bytes.Equal(b1, b2) {
		t.Fatal("length-prefixed vault binding must not collide across split boundaries")
	}

	pcr1, err := computeExtendedPCR16(b1)
	if err != nil {
		t.Fatalf("computeExtendedPCR16(b1): %v", err)
	}
	pcr2, err := computeExtendedPCR16(b2)
	if err != nil {
		t.Fatalf("computeExtendedPCR16(b2): %v", err)
	}
	if pcr1 == zeroPCRDigest || pcr1 == pcr2 {
		t.Fatal("expected distinct non-zero SHA-384 PCR16 digests")
	}

	for _, bad := range []string{"", ".", "..", "bad space", "bad\nline", strings.Repeat("a", maxOpaqueIDBytes+1)} {
		if _, err := encodeVaultBinding(bad, vault); err == nil {
			t.Fatalf("expected invalid run %q to be rejected", bad)
		}
		if _, err := encodeVaultBinding(run, bad); err == nil {
			t.Fatalf("expected invalid vault %q to be rejected", bad)
		}
	}
}

func TestNSMCBORPCROperationsWireEncodingAndDecoding(t *testing.T) {
	descReq, err := encodeDescribePCRRequest(pooledPCRIndex)
	if err != nil {
		t.Fatalf("encodeDescribePCRRequest: %v", err)
	}
	var descMap map[string]map[string]any
	if err := cbor.Unmarshal(descReq, &descMap); err != nil {
		t.Fatalf("unmarshal describe req: %v", err)
	}
	if descMap["DescribePCR"]["index"] != uint64(pooledPCRIndex) {
		t.Fatalf("unexpected DescribePCR index: %#v", descMap)
	}
	if _, err := encodeDescribePCRRequest(32); err == nil {
		t.Fatal("expected out-of-range DescribePCR index error")
	}

	payload := []byte("binding-bytes")
	extReq, err := encodeExtendPCRRequest(pooledPCRIndex, payload)
	if err != nil {
		t.Fatalf("encodeExtendPCRRequest: %v", err)
	}
	var extMap map[string]map[string]any
	if err := cbor.Unmarshal(extReq, &extMap); err != nil {
		t.Fatalf("unmarshal extend req: %v", err)
	}
	if extMap["ExtendPCR"]["index"] != uint64(pooledPCRIndex) || !bytes.Equal(extMap["ExtendPCR"]["data"].([]byte), payload) {
		t.Fatalf("unexpected ExtendPCR payload: %#v", extMap)
	}
	if _, err := encodeExtendPCRRequest(pooledPCRIndex, nil); err == nil {
		t.Fatal("expected empty ExtendPCR data error")
	}
	if _, err := encodeExtendPCRRequest(32, payload); err == nil {
		t.Fatal("expected out-of-range ExtendPCR index error")
	}
	if _, err := encodeExtendPCRRequest(pooledPCRIndex, make([]byte, nsmRequestMaxSize)); err == nil {
		t.Fatal("expected oversized ExtendPCR error")
	}

	lockReq, err := encodeLockPCRRequest(pooledPCRIndex)
	if err != nil {
		t.Fatalf("encodeLockPCRRequest: %v", err)
	}
	var lockMap map[string]map[string]any
	if err := cbor.Unmarshal(lockReq, &lockMap); err != nil {
		t.Fatalf("unmarshal lock req: %v", err)
	}
	if lockMap["LockPCR"]["index"] != uint64(pooledPCRIndex) {
		t.Fatalf("unexpected LockPCR index: %#v", lockMap)
	}
	if _, err := encodeLockPCRRequest(32); err == nil {
		t.Fatal("expected out-of-range LockPCR index error")
	}

	samplePCR := bytes.Repeat([]byte{0xAB}, pcrSHA384Bytes)
	descResp, _ := cbor.Marshal(map[string]any{
		"DescribePCR": map[string]any{"lock": false, "data": samplePCR},
	})
	locked, data, err := decodeDescribePCRResponse(descResp)
	if err != nil || locked || !bytes.Equal(data, samplePCR) {
		t.Fatalf("decodeDescribePCRResponse mismatch: locked=%v err=%v", locked, err)
	}

	missingLock, _ := cbor.Marshal(map[string]any{
		"DescribePCR": map[string]any{"data": samplePCR},
	})
	if _, _, err := decodeDescribePCRResponse(missingLock); err == nil {
		t.Fatal("expected missing lock field error")
	}

	shortPCR, _ := cbor.Marshal(map[string]any{
		"DescribePCR": map[string]any{"lock": false, "data": []byte{1, 2, 3}},
	})
	if _, _, err := decodeDescribePCRResponse(shortPCR); err == nil {
		t.Fatal("expected short PCR length error")
	}

	extResp, _ := cbor.Marshal(map[string]any{
		"ExtendPCR": map[string]any{"data": samplePCR},
	})
	gotExt, err := decodeExtendPCRResponse(extResp)
	if err != nil || !bytes.Equal(gotExt, samplePCR) {
		t.Fatalf("decodeExtendPCRResponse mismatch: err=%v", err)
	}

	extErrResp, _ := cbor.Marshal(map[string]any{"Error": "ReadOnlyIndex"})
	if _, err := decodeExtendPCRResponse(extErrResp); err == nil || !strings.Contains(err.Error(), "ReadOnlyIndex") {
		t.Fatalf("expected ReadOnlyIndex error, got %v", err)
	}

	lockOKResp, _ := cbor.Marshal("LockPCR")
	if err := decodeLockPCRResponse(lockOKResp); err != nil {
		t.Fatalf("decodeLockPCRResponse failed on valid unit variant: %v", err)
	}

	lockErrResp, _ := cbor.Marshal(map[string]any{"Error": "InvalidIndex"})
	if err := decodeLockPCRResponse(lockErrResp); err == nil || !strings.Contains(err.Error(), "InvalidIndex") {
		t.Fatalf("expected InvalidIndex error on LockPCR, got %v", err)
	}

	lockWrongStr, _ := cbor.Marshal("OtherVariant")
	if err := decodeLockPCRResponse(lockWrongStr); err == nil {
		t.Fatal("expected error for unexpected string LockPCR response")
	}

	lockTrailing := append(append([]byte(nil), lockOKResp...), 0x00)
	if err := decodeLockPCRResponse(lockTrailing); err == nil {
		t.Fatal("expected trailing bytes error on LockPCR response")
	}

	lockMapResp, _ := cbor.Marshal(map[string]any{"LockPCR": map[string]any{}})
	if err := decodeLockPCRResponse(lockMapResp); err == nil {
		t.Fatal("expected map-encoded LockPCR to be rejected")
	}
}

func TestPooledFullLifecycleSameKeyAndRejectBeforeLock(t *testing.T) {
	priv := mustGenerateRSAKey(t)
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal pub: %v", err)
	}
	wantPubB64 := base64.StdEncoding.EncodeToString(pubDER)

	nsm := &fakePooledNSM{}
	keygenCalls := 0
	svc, err := newPooledRecipientService(nsm, func() (*rsa.PrivateKey, error) {
		keygenCalls++
		return priv, nil
	})
	if err != nil {
		t.Fatalf("newPooledRecipientService: %v", err)
	}

	run := "rzm-a1b2c3d4e5f6"
	vault := "vault-alpha-01"
	nonce1 := []byte("pooled-challenge-nonce-01")
	nonce2 := []byte("pooled-challenge-nonce-02")
	dekSecret := bytes.Repeat([]byte{0xA5}, 32)
	sessionSecret := bytes.Repeat([]byte{0x5A}, 32)
	envDEK := buildSyntheticBEREnvelopedData(t, &priv.PublicKey, dekSecret, true, true, true, true, false)
	envSession := buildSyntheticBEREnvelopedData(t, &priv.PublicKey, sessionSecret, true, false, false, false, true)

	lines := []string{
		// Before prepare: attest, unwrap, and bind must all be rejected without touching NSM.
		mustJSON(t, map[string]string{"nonce": base64.StdEncoding.EncodeToString(nonce1)}),
		mustJSON(t, map[string]string{"envelope": base64.StdEncoding.EncodeToString(envDEK)}),
		mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
		// Prepare generates fresh RSA SPKI.
		mustJSON(t, map[string]string{"op": "prepare"}),
		// After prepare but before bind/lock: attest and unwrap must still be rejected.
		mustJSON(t, map[string]string{"nonce": base64.StdEncoding.EncodeToString(nonce1)}),
		mustJSON(t, map[string]string{"envelope": base64.StdEncoding.EncodeToString(envDEK)}),
		// Invalid bind input rejected without touching NSM.
		mustJSON(t, map[string]string{"op": "bind", "run": "", "vault": vault}),
		// Valid bind asserts zero/unlocked PCR16, extends, locks, and verifies.
		mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
		// Now attest and unwrap work on the exact same key.
		mustJSON(t, map[string]string{"nonce": base64.StdEncoding.EncodeToString(nonce1)}),
		mustJSON(t, map[string]string{"envelope": base64.StdEncoding.EncodeToString(envDEK)}),
		mustJSON(t, map[string]string{"envelope": base64.StdEncoding.EncodeToString(envSession)}),
		mustJSON(t, map[string]string{"nonce": base64.StdEncoding.EncodeToString(nonce2)}),
	}

	var out bytes.Buffer
	if err := serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, svc); err != nil {
		t.Fatalf("serve failed: %v", err)
	}

	gotLines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(gotLines) != len(lines) {
		t.Fatalf("expected %d responses, got %d:\n%s", len(lines), len(gotLines), out.String())
	}

	if keygenCalls != 1 {
		t.Fatalf("expected exactly 1 key generation, got %d", keygenCalls)
	}

	// Calls 0, 1, 2: rejected before prepare.
	for _, idx := range []int{0, 1, 2, 4, 5, 6} {
		var r responseMessage
		mustUnmarshalJSON(t, gotLines[idx], &r)
		if r.Error == "" || r.Ok || r.Document != "" || r.PublicKey != "" || r.Secret != "" {
			t.Fatalf("call %d expected clean rejection, got %s", idx, gotLines[idx])
		}
	}

	// Call 3: prepare => {"ok":true,"public_key":...}
	var rawPrepare map[string]any
	mustUnmarshalJSON(t, gotLines[3], &rawPrepare)
	if len(rawPrepare) != 2 || rawPrepare["ok"] != true || rawPrepare["public_key"] != wantPubB64 {
		t.Fatalf("unexpected prepare wire response: %s", gotLines[3])
	}

	// Call 7: bind => {"ok":true}
	var rawBind map[string]any
	mustUnmarshalJSON(t, gotLines[7], &rawBind)
	if len(rawBind) != 1 || rawBind["ok"] != true {
		t.Fatalf("unexpected bind wire response: %s", gotLines[7])
	}

	// Verify exact NSM sequence: describe -> extend -> lock -> describe -> attest -> attest.
	wantCalls := []string{"describe", "extend", "lock", "describe", "attest", "attest"}
	if !slices.Equal(nsm.calls, wantCalls) {
		t.Fatalf("unexpected NSM call sequence: got %v want %v", nsm.calls, wantCalls)
	}
	if !nsm.locked {
		t.Fatal("expected PCR16 to be locked")
	}
	binding, err := encodeVaultBinding(run, vault)
	if err != nil {
		t.Fatalf("encodeVaultBinding: %v", err)
	}
	wantPCR16, err := computeExtendedPCR16(binding)
	if err != nil {
		t.Fatalf("computeExtendedPCR16: %v", err)
	}
	if nsm.pcr16 != wantPCR16 {
		t.Fatalf("PCR16 digest mismatch: got %x want %x", nsm.pcr16, wantPCR16)
	}

	// Call 8: attest wire format matches v1 (no "ok" field) and uses exact same public_key.
	var rawAttest map[string]any
	mustUnmarshalJSON(t, gotLines[8], &rawAttest)
	if _, hasOk := rawAttest["ok"]; hasOk {
		t.Fatalf("attest response must preserve v1 wire format without ok field: %s", gotLines[8])
	}
	if rawAttest["public_key"] != wantPubB64 {
		t.Fatalf("attest public_key changed from prepare")
	}
	if len(nsm.attestPublicKeys) != 2 || !bytes.Equal(nsm.attestPublicKeys[0], pubDER) || !bytes.Equal(nsm.attestPublicKeys[1], pubDER) {
		t.Fatal("NSM Attest did not receive the exact prepare SPKI public key")
	}

	// Calls 9 & 10: unwrap wire format matches v1 and decrypts both secrets with the same private key.
	var rawUnwrap1, rawUnwrap2 map[string]any
	mustUnmarshalJSON(t, gotLines[9], &rawUnwrap1)
	mustUnmarshalJSON(t, gotLines[10], &rawUnwrap2)
	if _, hasOk := rawUnwrap1["ok"]; hasOk {
		t.Fatalf("unwrap response must preserve v1 wire format without ok field: %s", gotLines[9])
	}
	gotDEK, err := base64.StdEncoding.DecodeString(rawUnwrap1["secret"].(string))
	if err != nil || !bytes.Equal(gotDEK, dekSecret) {
		t.Fatalf("unwrap DEK secret mismatch: err=%v", err)
	}
	gotSession, err := base64.StdEncoding.DecodeString(rawUnwrap2["secret"].(string))
	if err != nil || !bytes.Equal(gotSession, sessionSecret) {
		t.Fatalf("unwrap session secret mismatch: err=%v", err)
	}

	// Call 11: second attest still returns exact same public key.
	var r11 responseMessage
	mustUnmarshalJSON(t, gotLines[11], &r11)
	if r11.Error != "" || r11.PublicKey != wantPubB64 {
		t.Fatalf("second attest failed or changed key: %+v", r11)
	}
}

func TestPooledTerminatesOnDuplicates(t *testing.T) {
	run := "rzm-a1b2c3d4e5f6"
	vault := "vault-alpha-01"
	nonceB64 := base64.StdEncoding.EncodeToString([]byte("trailing-attest-must-not-run"))

	cases := []struct {
		name      string
		lines     []string
		wantLines int
		wantErr   string
		wantCalls []string
	}{
		{
			name: "duplicate_prepare_after_prepare",
			lines: []string{
				mustJSON(t, map[string]string{"op": "prepare"}),
				mustJSON(t, map[string]string{"op": "prepare"}),
				mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
			},
			wantLines: 2,
			wantErr:   "duplicate prepare",
			wantCalls: nil,
		},
		{
			name: "duplicate_prepare_after_bind",
			lines: []string{
				mustJSON(t, map[string]string{"op": "prepare"}),
				mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
				mustJSON(t, map[string]string{"op": "prepare"}),
				mustJSON(t, map[string]string{"nonce": nonceB64}),
			},
			wantLines: 3,
			wantErr:   "duplicate prepare",
			wantCalls: []string{"describe", "extend", "lock", "describe"},
		},
		{
			name: "duplicate_bind_same_vault",
			lines: []string{
				mustJSON(t, map[string]string{"op": "prepare"}),
				mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
				mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
				mustJSON(t, map[string]string{"nonce": nonceB64}),
			},
			wantLines: 3,
			wantErr:   "duplicate bind",
			wantCalls: []string{"describe", "extend", "lock", "describe"},
		},
		{
			name: "duplicate_bind_different_vault",
			lines: []string{
				mustJSON(t, map[string]string{"op": "prepare"}),
				mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
				mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": "vault-beta-02"}),
				mustJSON(t, map[string]string{"nonce": nonceB64}),
			},
			wantLines: 3,
			wantErr:   "duplicate bind",
			wantCalls: []string{"describe", "extend", "lock", "describe"},
		},
		{
			name: "duplicate_bind_invalid_args_still_terminates",
			lines: []string{
				mustJSON(t, map[string]string{"op": "prepare"}),
				mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
				mustJSON(t, map[string]string{"op": "bind", "run": "", "vault": ""}),
				mustJSON(t, map[string]string{"nonce": nonceB64}),
			},
			wantLines: 3,
			wantErr:   "duplicate bind",
			wantCalls: []string{"describe", "extend", "lock", "describe"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nsm := &fakePooledNSM{}
			priv := mustGenerateRSAKey(t)
			svc, err := newPooledRecipientService(nsm, func() (*rsa.PrivateKey, error) { return priv, nil })
			if err != nil {
				t.Fatalf("newPooledRecipientService: %v", err)
			}

			var out bytes.Buffer
			serveErr := serve(strings.NewReader(strings.Join(tc.lines, "\n")+"\n"), &out, svc)
			if serveErr == nil || !strings.Contains(serveErr.Error(), tc.wantErr) {
				t.Fatalf("expected fatal serve error %q, got %v", tc.wantErr, serveErr)
			}

			gotLines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if len(gotLines) != tc.wantLines {
				t.Fatalf("expected %d responses before termination, got %d:\n%s", tc.wantLines, len(gotLines), out.String())
			}
			var last responseMessage
			mustUnmarshalJSON(t, gotLines[len(gotLines)-1], &last)
			if !strings.Contains(last.Error, tc.wantErr) {
				t.Fatalf("expected error %q in final response, got %+v", tc.wantErr, last)
			}
			if !slices.Equal(nsm.calls, tc.wantCalls) {
				t.Fatalf("unexpected NSM calls: got %v want %v", nsm.calls, tc.wantCalls)
			}
			if svc.state != pooledStateFatal || svc.priv != nil {
				t.Fatalf("expected fatal state and cleared private key, got state=%v priv=%v", svc.state, svc.priv != nil)
			}
			// Direct calls after fatal state must stay terminated.
			resp, err := svc.handleLine([]byte(mustJSON(t, map[string]string{"nonce": nonceB64})))
			if err == nil || resp.Error == "" {
				t.Fatalf("expected terminated service to refuse further calls")
			}
		})
	}
}

func TestPooledTerminatesOnPartialAndDirtyPCRErrors(t *testing.T) {
	run := "rzm-a1b2c3d4e5f6"
	vault := "vault-alpha-01"
	nonceB64 := base64.StdEncoding.EncodeToString([]byte("must-not-attest"))
	nonZeroPCR := [pcrSHA384Bytes]byte{0x01}
	wrongDigest := bytes.Repeat([]byte{0xFF}, pcrSHA384Bytes)

	cases := []struct {
		name    string
		setup   func() *fakePooledNSM
		wantErr string
	}{
		{
			name: "describe_before_error",
			setup: func() *fakePooledNSM {
				return &fakePooledNSM{describeBeforeErr: errors.New("nsm error: InvalidOperation")}
			},
			wantErr: "describe pcr16 failed",
		},
		{
			name:    "pcr16_already_locked",
			setup:   func() *fakePooledNSM { return &fakePooledNSM{locked: true} },
			wantErr: "pcr16 is already locked",
		},
		{
			name:    "pcr16_non_zero",
			setup:   func() *fakePooledNSM { return &fakePooledNSM{pcr16: nonZeroPCR} },
			wantErr: "pcr16 is not zero",
		},
		{
			name:    "extend_error",
			setup:   func() *fakePooledNSM { return &fakePooledNSM{extendErr: errors.New("nsm error: ReadOnlyIndex")} },
			wantErr: "extend pcr16 failed",
		},
		{
			name:    "extend_digest_mismatch",
			setup:   func() *fakePooledNSM { return &fakePooledNSM{extendOverride: wrongDigest} },
			wantErr: "extended pcr16 digest mismatch",
		},
		{
			name:    "lock_error_partial",
			setup:   func() *fakePooledNSM { return &fakePooledNSM{lockErr: errors.New("nsm error: InvalidOperation")} },
			wantErr: "lock pcr16 failed",
		},
		{
			name:    "verify_describe_error_partial",
			setup:   func() *fakePooledNSM { return &fakePooledNSM{describeAfterErr: errors.New("nsm ioctl failed")} },
			wantErr: "verify pcr16 failed",
		},
		{
			name:    "verify_not_locked_partial",
			setup:   func() *fakePooledNSM { return &fakePooledNSM{skipActualLock: true} },
			wantErr: "pcr16 failed to lock",
		},
		{
			name:    "verify_digest_mismatch_partial",
			setup:   func() *fakePooledNSM { return &fakePooledNSM{verifyDataOverride: wrongDigest} },
			wantErr: "locked pcr16 digest mismatch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nsm := tc.setup()
			priv := mustGenerateRSAKey(t)
			svc, err := newPooledRecipientService(nsm, func() (*rsa.PrivateKey, error) { return priv, nil })
			if err != nil {
				t.Fatalf("newPooledRecipientService: %v", err)
			}

			lines := []string{
				mustJSON(t, map[string]string{"op": "prepare"}),
				mustJSON(t, map[string]string{"op": "bind", "run": run, "vault": vault}),
				mustJSON(t, map[string]string{"nonce": nonceB64}),
			}
			var out bytes.Buffer
			serveErr := serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, svc)
			if serveErr == nil || !strings.Contains(serveErr.Error(), tc.wantErr) {
				t.Fatalf("expected fatal serve error containing %q, got %v", tc.wantErr, serveErr)
			}

			gotLines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if len(gotLines) != 2 {
				t.Fatalf("expected 2 responses (prepare + fatal bind), got %d:\n%s", len(gotLines), out.String())
			}
			if len(nsm.attestNonces) != 0 {
				t.Fatal("attestation must never run after failed bind")
			}
			if svc.state != pooledStateFatal || svc.priv != nil {
				t.Fatalf("expected fatal state and cleared key after partial bind error")
			}
		})
	}
}

func TestPooledMalformedControlRequestsAndKeygenFailure(t *testing.T) {
	nsm := &fakePooledNSM{}
	priv := mustGenerateRSAKey(t)
	svc, err := newPooledRecipientService(nsm, func() (*rsa.PrivateKey, error) { return priv, nil })
	if err != nil {
		t.Fatalf("newPooledRecipientService: %v", err)
	}

	malformed := []string{
		`{}`,
		`{"op":"unknown"}`,
		`{"op":"prepare","run":"rzm-a1b2c3d4e5f6"}`,
		`{"op":"prepare","nonce":"AA=="}`,
		`{"op":"bind","run":"rzm-a1b2c3d4e5f6"}`,
		`{"op":"bind","vault":"vault-alpha-01"}`,
		`{"op":"bind","run":"rzm-a1b2c3d4e5f6","vault":"vault-alpha-01","envelope":"AA=="}`,
		`{"run":"rzm-a1b2c3d4e5f6","vault":"vault-alpha-01"}`,
		`{"op":"prepare","extra":true}`,
		`{"op":"prepare"}{"op":"prepare"}`,
	}
	var out bytes.Buffer
	if err := serve(strings.NewReader(strings.Join(malformed, "\n")+"\n"), &out, svc); err != nil {
		t.Fatalf("malformed requests should not crash before fatal op: %v", err)
	}
	gotLines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(gotLines) != len(malformed) {
		t.Fatalf("expected %d error lines, got %d", len(malformed), len(gotLines))
	}
	for i, line := range gotLines {
		var r responseMessage
		mustUnmarshalJSON(t, line, &r)
		if r.Error == "" || r.Ok {
			t.Fatalf("line %d expected error, got %s", i, line)
		}
	}
	if svc.state != pooledStateInit || len(nsm.calls) != 0 {
		t.Fatalf("malformed requests mutated state=%v calls=%v", svc.state, nsm.calls)
	}

	// Key generation failure during prepare must terminate fatally.
	failSvc, err := newPooledRecipientService(&fakePooledNSM{}, func() (*rsa.PrivateKey, error) {
		return nil, errors.New("entropy exhausted")
	})
	if err != nil {
		t.Fatalf("newPooledRecipientService: %v", err)
	}
	var failOut bytes.Buffer
	failLines := strings.Join([]string{
		`{"op":"prepare"}`,
		`{"op":"bind","run":"rzm-a1b2c3d4e5f6","vault":"vault-alpha-01"}`,
	}, "\n") + "\n"
	if err := serve(strings.NewReader(failLines), &failOut, failSvc); err == nil || !strings.Contains(err.Error(), "key generation failed") {
		t.Fatalf("expected fatal keygen error, got %v", err)
	}
	if failSvc.state != pooledStateFatal {
		t.Fatalf("expected fatal state after keygen error, got %v", failSvc.state)
	}
	if got := strings.Split(strings.TrimSuffix(failOut.String(), "\n"), "\n"); len(got) != 1 {
		t.Fatalf("expected only 1 response before fatal exit, got %d", len(got))
	}
}

func TestV1RejectsPooledControlOps(t *testing.T) {
	priv := mustGenerateRSAKey(t)
	svc, err := newRecipientService(&fakeAttester{}, priv)
	if err != nil {
		t.Fatalf("newRecipientService: %v", err)
	}
	lines := []string{
		mustJSON(t, map[string]string{"op": "prepare"}),
		mustJSON(t, map[string]string{"op": "bind", "run": "rzm-a1b2c3d4e5f6", "vault": "vault-alpha-01"}),
	}
	var out bytes.Buffer
	if err := serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, svc); err != nil {
		t.Fatalf("v1 serve failed: %v", err)
	}
	for i, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		var r responseMessage
		mustUnmarshalJSON(t, line, &r)
		if r.Error == "" || r.Ok {
			t.Fatalf("v1 call %d expected error on pooled op, got %s", i, line)
		}
	}
}

func TestBinaryPooledCLIArgs(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "recipient")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build recipient: %v\n%s", err, string(out))
	}

	// Extra arguments with --pooled must fail with exit code 2 and empty stdout.
	cmd := exec.Command(bin, "--pooled", "--extra")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("expected exit code 2 for extra args, got err=%v stderr=%s", err, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout, got %q", stdout.String())
	}

	// --pooled alone parses cleanly and proceeds to open /dev/nsm (fails with exit code 1 where absent).
	if _, statErr := os.Stat("/dev/nsm"); statErr != nil {
		cmdPooled := exec.Command(bin, "--pooled")
		var outP, errP bytes.Buffer
		cmdPooled.Stdout = &outP
		cmdPooled.Stderr = &errP
		err := cmdPooled.Run()
		var exitP *exec.ExitError
		if !errors.As(err, &exitP) || exitP.ExitCode() != 1 {
			t.Fatalf("expected exit code 1 opening /dev/nsm in --pooled mode, got err=%v stderr=%s", err, errP.String())
		}
		if outP.Len() != 0 {
			t.Fatalf("expected empty stdout on nsm open failure, got %q", outP.String())
		}
	}
}

type execPooledNSM struct {
	scriptPath string
}

func (a *execPooledNSM) roundTrip(reqCBOR []byte) ([]byte, error) {
	cmd := exec.Command(a.scriptPath)
	cmd.Stdin = bytes.NewReader(reqCBOR)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, errors.New(strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func (a *execPooledNSM) Attest(nonce, publicKey []byte) ([]byte, error) {
	reqCBOR, err := encodeAttestationRequest(nonce, publicKey)
	if err != nil {
		return nil, err
	}
	raw, err := a.roundTrip(reqCBOR)
	if err != nil {
		return nil, err
	}
	return decodeAttestationResponse(raw)
}

func (a *execPooledNSM) DescribePCR(index uint16) (bool, []byte, error) {
	reqCBOR, err := encodeDescribePCRRequest(index)
	if err != nil {
		return false, nil, err
	}
	raw, err := a.roundTrip(reqCBOR)
	if err != nil {
		return false, nil, err
	}
	return decodeDescribePCRResponse(raw)
}

func (a *execPooledNSM) ExtendPCR(index uint16, data []byte) ([]byte, error) {
	reqCBOR, err := encodeExtendPCRRequest(index, data)
	if err != nil {
		return nil, err
	}
	raw, err := a.roundTrip(reqCBOR)
	if err != nil {
		return nil, err
	}
	return decodeExtendPCRResponse(raw)
}

func (a *execPooledNSM) LockPCR(index uint16) error {
	reqCBOR, err := encodeLockPCRRequest(index)
	if err != nil {
		return err
	}
	raw, err := a.roundTrip(reqCBOR)
	if err != nil {
		return err
	}
	return decodeLockPCRResponse(raw)
}

func (a *execPooledNSM) Close() error { return nil }

func TestInteropPooledServePipe(t *testing.T) {
	script := os.Getenv("RECIPIENT_INTEROP_POOLED_NSM")
	if script == "" {
		t.Skip("RECIPIENT_INTEROP_POOLED_NSM not set")
	}
	svc, err := newPooledRecipientService(&execPooledNSM{scriptPath: script}, defaultRSAKeyGenerator)
	if err != nil {
		t.Fatalf("newPooledRecipientService: %v", err)
	}
	if err := serve(os.Stdin, os.Stdout, svc); err != nil {
		t.Fatalf("pooled serve: %v", err)
	}
}
