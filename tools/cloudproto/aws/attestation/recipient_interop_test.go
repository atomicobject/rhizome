package attestation

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
)

type nsmHelperConfig struct {
	Mode        string   `json:"mode"`
	StateFile   string   `json:"state_file,omitempty"`
	LeafKeyPEM  string   `json:"leaf_key_pem"`
	LeafCertB64 string   `json:"leaf_cert_b64"`
	CABundleB64 []string `json:"cabundle_b64"`
	PCR0Hex     string   `json:"pcr0_hex"`
	TimestampMs int64    `json:"timestamp_ms"`
}

type nsmPooledState struct {
	PCR16  string `json:"pcr16"`
	Locked bool   `json:"locked"`
}

// TestInteropNSMHelper acts as a pure-Go fake NSM device subprocess invoked by
// tools/cloudproto/aws/recipient's TestInteropServePipe and TestInteropPooledServePipe.
func TestInteropNSMHelper(t *testing.T) {
	cfgPath := os.Getenv("ATTESTATION_NSM_HELPER_CONFIG")
	if cfgPath == "" {
		return
	}
	if err := runNSMHelperProcess(cfgPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func runNSMHelperProcess(cfgPath string) error {
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("read helper config: %w", err)
	}
	var cfg nsmHelperConfig
	if err := json.Unmarshal(rawCfg, &cfg); err != nil {
		return fmt.Errorf("decode helper config: %w", err)
	}
	reqBytes, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fmt.Errorf("read stdin CBOR: %w", err)
	}
	var req map[string]map[string]any
	if err := cbor.Unmarshal(reqBytes, &req); err != nil {
		return fmt.Errorf("unmarshal NSM CBOR request: %w", err)
	}

	signDoc := func(att map[string]any, pcrs map[int][]byte, moduleID string) ([]byte, error) {
		if att["user_data"] != nil {
			return nil, errors.New("expected nil user_data in NSM attestation request")
		}
		block, _ := pem.Decode([]byte(cfg.LeafKeyPEM))
		if block == nil {
			return nil, errors.New("decode leaf key PEM")
		}
		keyAny, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		leafKey := keyAny.(*ecdsa.PrivateKey)
		leafDER, err := base64.StdEncoding.DecodeString(cfg.LeafCertB64)
		if err != nil {
			return nil, err
		}
		cabundle := make([][]byte, len(cfg.CABundleB64))
		for i, b64 := range cfg.CABundleB64 {
			d, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				return nil, err
			}
			cabundle[i] = d
		}
		payload := map[string]any{
			"module_id":   moduleID,
			"digest":      "SHA384",
			"timestamp":   cfg.TimestampMs,
			"pcrs":        pcrs,
			"certificate": leafDER,
			"cabundle":    cabundle,
			"public_key":  att["public_key"].([]byte),
			"user_data":   nil,
			"nonce":       att["nonce"].([]byte),
		}
		protected, err := cbor.Marshal(map[int]int{1: -35})
		if err != nil {
			return nil, err
		}
		payloadBytes, err := cbor.Marshal(payload)
		if err != nil {
			return nil, err
		}
		sigStruct, err := cbor.Marshal([]any{"Signature1", protected, []byte{}, payloadBytes})
		if err != nil {
			return nil, err
		}
		digest := sha512.Sum384(sigStruct)
		r, s, err := ecdsa.Sign(rand.Reader, leafKey, digest[:])
		if err != nil {
			return nil, err
		}
		rawSig := make([]byte, 96)
		r.FillBytes(rawSig[:48])
		s.FillBytes(rawSig[48:])
		return cbor.Marshal([]any{protected, map[any]any{}, payloadBytes, rawSig})
	}

	pcr0, err := hex.DecodeString(cfg.PCR0Hex)
	if err != nil {
		return err
	}

	var resp any
	if cfg.Mode == "legacy" {
		att, ok := req["Attestation"]
		if !ok {
			resp = map[string]any{"Error": "InvalidOperation"}
		} else {
			doc, err := signDoc(att, map[int][]byte{0: pcr0}, "i-roundtrip-enc01")
			if err != nil {
				return err
			}
			resp = map[string]any{"Attestation": map[string]any{"document": doc}}
		}
	} else {
		rawState, err := os.ReadFile(cfg.StateFile)
		if err != nil {
			return err
		}
		var state nsmPooledState
		if err := json.Unmarshal(rawState, &state); err != nil {
			return err
		}
		saveState := func() error {
			b, err := json.Marshal(state)
			if err != nil {
				return err
			}
			return os.WriteFile(cfg.StateFile, b, 0o600)
		}

		switch {
		case req["DescribePCR"] != nil:
			idx, _ := asStrictInt64(req["DescribePCR"]["index"])
			if idx != PooledPCRIndex {
				return fmt.Errorf("unexpected DescribePCR index %d", idx)
			}
			data, err := hex.DecodeString(state.PCR16)
			if err != nil {
				return err
			}
			resp = map[string]any{"DescribePCR": map[string]any{"lock": state.Locked, "data": data}}

		case req["ExtendPCR"] != nil:
			idx, _ := asStrictInt64(req["ExtendPCR"]["index"])
			if idx != PooledPCRIndex {
				return fmt.Errorf("unexpected ExtendPCR index %d", idx)
			}
			if state.Locked {
				resp = map[string]any{"Error": "ReadOnlyIndex"}
			} else {
				cur, err := hex.DecodeString(state.PCR16)
				if err != nil {
					return err
				}
				h := sha512.New384()
				h.Write(cur)
				h.Write(req["ExtendPCR"]["data"].([]byte))
				newPCR := h.Sum(nil)
				state.PCR16 = hex.EncodeToString(newPCR)
				if err := saveState(); err != nil {
					return err
				}
				resp = map[string]any{"ExtendPCR": map[string]any{"data": newPCR}}
			}

		case req["LockPCR"] != nil:
			idx, _ := asStrictInt64(req["LockPCR"]["index"])
			if idx != PooledPCRIndex {
				return fmt.Errorf("unexpected LockPCR index %d", idx)
			}
			state.Locked = true
			if err := saveState(); err != nil {
				return err
			}
			resp = "LockPCR"

		case req["Attestation"] != nil:
			pcr16, err := hex.DecodeString(state.PCR16)
			if err != nil {
				return err
			}
			doc, err := signDoc(req["Attestation"], map[int][]byte{0: pcr0, 16: pcr16}, "i-pooled-roundtrip-enc01")
			if err != nil {
				return err
			}
			resp = map[string]any{"Attestation": map[string]any{"document": doc}}

		default:
			resp = map[string]any{"Error": "InvalidOperation"}
		}
	}

	out, err := cbor.Marshal(resp)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(out)
	return err
}

func buildRecipientTestBinary(t *testing.T) (string, string) {
	t.Helper()
	recipientDir, err := filepath.Abs(filepath.Join("..", "recipient"))
	if err != nil {
		t.Fatalf("resolve recipient dir: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "recipient.test")
	cmd := exec.Command("go", "test", "-c", "-o", bin, ".")
	cmd.Dir = recipientDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile recipient test binary: %v\n%s", err, string(out))
	}
	return recipientDir, bin
}

func writeNSMHelperShim(t *testing.T, pki *fakePKI, mode, stateFile string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	keyDER, err := x509.MarshalPKCS8PrivateKey(pki.leafKey)
	if err != nil {
		t.Fatalf("marshal leaf key: %v", err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	bundle := pki.cabundleDER()
	bundleB64 := make([]string, len(bundle))
	for i, d := range bundle {
		bundleB64[i] = base64.StdEncoding.EncodeToString(d)
	}

	cfg := nsmHelperConfig{
		Mode:        mode,
		StateFile:   stateFile,
		LeafKeyPEM:  keyPEM,
		LeafCertB64: base64.StdEncoding.EncodeToString(pki.leafDER()),
		CABundleB64: bundleB64,
		PCR0Hex:     testPCR0Hex,
		TimestampMs: testBaseTime.UnixMilli(),
	}
	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal helper config: %v", err)
	}
	cfgPath := filepath.Join(dir, "nsm_helper_config.json")
	if err := os.WriteFile(cfgPath, cfgBytes, 0o600); err != nil {
		t.Fatalf("write helper config: %v", err)
	}

	testBinAbs, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatalf("abs os.Args[0]: %v", err)
	}
	shimPath := filepath.Join(dir, "nsm_helper.sh")
	shimBody := "#!/bin/sh\nexec \"$ATTESTATION_HELPER_BIN\" -test.run=^TestInteropNSMHelper$\n"
	if err := os.WriteFile(shimPath, []byte(shimBody), 0o700); err != nil {
		t.Fatalf("write helper shim: %v", err)
	}
	return shimPath, cfgPath, testBinAbs
}

func TestInteropLegacyRecipientRoundtrip(t *testing.T) {
	ctx := context.Background()
	pki := buildTestPKI(t, nil)
	recipientDir, recipientBin := buildRecipientTestBinary(t)
	shimPath, cfgPath, helperBin := writeNSMHelperShim(t, pki, "legacy", "")

	cmd := exec.Command(recipientBin, "-test.run", "^TestInteropServePipe$")
	cmd.Dir = recipientDir
	cmd.Env = append(os.Environ(),
		"RECIPIENT_INTEROP_SIGNER="+shimPath,
		"ATTESTATION_NSM_HELPER_CONFIG="+cfgPath,
		"ATTESTATION_HELPER_BIN="+helperBin,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start recipient: %v", err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	reader := bufio.NewReader(stdout)
	sendRecv := func(msg map[string]any) map[string]any {
		t.Helper()
		b, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("marshal msg: %v", err)
		}
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			t.Fatalf("write stdin: %v", err)
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read stdout: %v (stderr=%s)", err, stderr.String())
		}
		var resp map[string]any
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("unmarshal response %q: %v", line, err)
		}
		return resp
	}

	nonce := randomBytes(t, 32)
	attResp := sendRecv(map[string]any{"nonce": base64.StdEncoding.EncodeToString(nonce)})
	if _, hasErr := attResp["error"]; hasErr {
		t.Fatalf("recipient attest error: %+v", attResp)
	}
	document, err := base64.StdEncoding.DecodeString(attResp["document"].(string))
	if err != nil {
		t.Fatalf("decode document: %v", err)
	}
	publicKey, err := base64.StdEncoding.DecodeString(attResp["public_key"].(string))
	if err != nil {
		t.Fatalf("decode public_key: %v", err)
	}

	backend := newMockAWSBackend(t)
	vk, err := NewVaultKey(VaultKeyConfig{
		Clients:      backend.clientsFor(testAdminARN),
		Run:          testRunID,
		Vault:        testVaultID,
		Revision:     testRevisionID,
		Measurements: map[string]string{"pcr0": testPCR0Hex},
		RoleARN:      testIssuerRoleARN,
	})
	if err != nil {
		t.Fatalf("NewVaultKey: %v", err)
	}
	vaultSecret := randomBytes(t, 32)
	sessionSecret := randomBytes(t, 32)
	if _, err := vk.Create(ctx, vaultSecret); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rp, _ := vk.IssuerRolePolicy("")
	pb, _ := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
	backend.registerIssuerRole(testIssuerRoleARN, rp, pb)

	issuer, err := NewVaultKeyIssuer(vk, &IssuerOptions{
		RootCert: pki.rootCert,
		Now:      func() time.Time { return testBaseTime },
	})
	if err != nil {
		t.Fatalf("NewVaultKeyIssuer: %v", err)
	}
	if err := issuer.Attest(ctx, nonce, document, publicKey); err != nil {
		t.Fatalf("issuer.Attest: %v", err)
	}

	envSession, err := issuer.Wrap(ctx, document, sessionSecret)
	if err != nil {
		t.Fatalf("issuer.Wrap(session): %v", err)
	}
	sessResp := sendRecv(map[string]any{"envelope": base64.StdEncoding.EncodeToString(envSession)})
	if _, hasErr := sessResp["error"]; hasErr {
		t.Fatalf("recipient unwrap session error: %+v", sessResp)
	}
	gotSession, _ := base64.StdEncoding.DecodeString(sessResp["secret"].(string))
	if !bytes.Equal(gotSession, sessionSecret) {
		t.Fatal("unwrapped session secret mismatch")
	}

	envVault, err := issuer.Wrap(ctx, document, nil)
	if err != nil {
		t.Fatalf("issuer.Wrap(nil): %v", err)
	}
	vaultResp := sendRecv(map[string]any{"envelope": base64.StdEncoding.EncodeToString(envVault)})
	if _, hasErr := vaultResp["error"]; hasErr {
		t.Fatalf("recipient unwrap vault error: %+v", vaultResp)
	}
	gotVault, _ := base64.StdEncoding.DecodeString(vaultResp["secret"].(string))
	if !bytes.Equal(gotVault, vaultSecret) {
		t.Fatal("unwrapped vault secret mismatch")
	}

	closeRep, err := vk.Close(ctx)
	if err != nil || closeRep.Status != "pending_deletion" {
		t.Fatalf("Close: err=%v rep=%+v", err, closeRep)
	}

	_ = stdin.Close()
	rest, _ := io.ReadAll(reader)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("recipient process failed: %v\nstdout=%s\nstderr=%s", err, string(rest), stderr.String())
	}
}

func TestInteropPooledRecipientRoundtrip(t *testing.T) {
	ctx := context.Background()
	pki := buildTestPKI(t, nil)
	recipientDir, recipientBin := buildRecipientTestBinary(t)

	stateFile := filepath.Join(t.TempDir(), "nsm_state.json")
	initState, _ := json.Marshal(nsmPooledState{PCR16: testDebugZeroPCRHex, Locked: false})
	if err := os.WriteFile(stateFile, initState, 0o600); err != nil {
		t.Fatalf("write state file: %v", err)
	}
	shimPath, cfgPath, helperBin := writeNSMHelperShim(t, pki, "pooled", stateFile)

	cmd := exec.Command(recipientBin, "-test.run", "^TestInteropPooledServePipe$")
	cmd.Dir = recipientDir
	cmd.Env = append(os.Environ(),
		"RECIPIENT_INTEROP_POOLED_NSM="+shimPath,
		"ATTESTATION_NSM_HELPER_CONFIG="+cfgPath,
		"ATTESTATION_HELPER_BIN="+helperBin,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start pooled recipient: %v", err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	reader := bufio.NewReader(stdout)
	sendRecv := func(msg map[string]any) map[string]any {
		t.Helper()
		b, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("marshal msg: %v", err)
		}
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			t.Fatalf("write stdin: %v", err)
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read stdout: %v (stderr=%s)", err, stderr.String())
		}
		var resp map[string]any
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("unmarshal response %q: %v", line, err)
		}
		return resp
	}

	nonce := randomBytes(t, 32)
	nonceB64 := base64.StdEncoding.EncodeToString(nonce)

	if preErr := sendRecv(map[string]any{"nonce": nonceB64}); preErr["error"] == nil {
		t.Fatalf("expected error before prepare, got %+v", preErr)
	}

	prep := sendRecv(map[string]any{"op": "prepare"})
	if prep["ok"] != true || prep["error"] != nil {
		t.Fatalf("prepare failed: %+v", prep)
	}
	preparedPubB64 := prep["public_key"].(string)
	preparedPubDER, err := base64.StdEncoding.DecodeString(preparedPubB64)
	if err != nil {
		t.Fatalf("decode prepared public_key: %v", err)
	}

	if unlockedErr := sendRecv(map[string]any{"nonce": nonceB64}); unlockedErr["error"] == nil {
		t.Fatalf("expected error before bind, got %+v", unlockedErr)
	}

	bound := sendRecv(map[string]any{"op": "bind", "run": testRunID, "vault": testVaultID})
	if bound["ok"] != true || len(bound) != 1 {
		t.Fatalf("bind failed: %+v", bound)
	}
	var nsmState nsmPooledState
	rawState, _ := os.ReadFile(stateFile)
	if err := json.Unmarshal(rawState, &nsmState); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	wantPCR16, _ := ExpectedPCR16(testRunID, testVaultID)
	if !nsmState.Locked || nsmState.PCR16 != wantPCR16 {
		t.Fatalf("unexpected locked PCR16 state: %+v want=%s", nsmState, wantPCR16)
	}

	attResp := sendRecv(map[string]any{"nonce": nonceB64})
	if attResp["error"] != nil || attResp["ok"] != nil || attResp["public_key"] != preparedPubB64 {
		t.Fatalf("unexpected attest response: %+v", attResp)
	}
	document, err := base64.StdEncoding.DecodeString(attResp["document"].(string))
	if err != nil {
		t.Fatalf("decode pooled document: %v", err)
	}

	verifyOpts := &VerifyOptions{RootCert: pki.rootCert, Now: testBaseTime}
	if _, err := VerifyPooled(nonce, document, preparedPubDER, testRunID, testVaultID, testPCR0Hex, nil, verifyOpts); err != nil {
		t.Fatalf("VerifyPooled failed: %v", err)
	}
	if _, err := VerifyPooled(nonce, document, preparedPubDER, testRunID, testOtherVaultID, testPCR0Hex, nil, verifyOpts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "pcr16") {
		t.Fatalf("expected wrong-vault pcr16 error, got %v", err)
	}

	backend := newMockAWSBackend(t)
	vk, err := NewPooledVaultKey(PooledVaultKeyConfig{
		Clients: backend.clientsFor(testAdminARN), Run: testRunID, Vault: testVaultID, PCR0: testPCR0Hex, RoleARN: testIssuerRoleARN,
	})
	if err != nil {
		t.Fatalf("NewPooledVaultKey: %v", err)
	}
	if _, err := vk.Create(ctx); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rp, _ := vk.IssuerRolePolicy("", "")
	pb, _ := IssuerPermissionsBoundary(testAccountID, testRegion, testRunID, "")
	backend.registerIssuerRole(testIssuerRoleARN, rp, pb)

	dek1Secret := randomBytes(t, 32)
	sessionSecret := randomBytes(t, 32)
	dek1, err := vk.EncryptRevisionDEK(ctx, testRev1, dek1Secret)
	if err != nil {
		t.Fatalf("EncryptRevisionDEK rev1: %v", err)
	}
	if _, err := vk.EncryptRevisionDEK(ctx, testRev2, randomBytes(t, 32)); err != nil {
		t.Fatalf("EncryptRevisionDEK rev2: %v", err)
	}

	issuer, err := NewPooledRevisionIssuer(vk, testRev1, dek1, &IssuerOptions{
		RootCert: pki.rootCert,
		Now:      func() time.Time { return testBaseTime },
	})
	if err != nil {
		t.Fatalf("NewPooledRevisionIssuer: %v", err)
	}
	if err := issuer.Attest(ctx, nonce, document, preparedPubDER); err != nil {
		t.Fatalf("issuer.Attest: %v", err)
	}
	envSession, err := issuer.Wrap(ctx, document, sessionSecret)
	if err != nil {
		t.Fatalf("issuer.Wrap(session): %v", err)
	}
	envDEK, err := issuer.Wrap(ctx, document, nil)
	if err != nil {
		t.Fatalf("issuer.Wrap(nil): %v", err)
	}

	dekResp := sendRecv(map[string]any{"envelope": base64.StdEncoding.EncodeToString(envDEK)})
	if dekResp["error"] != nil || dekResp["ok"] != nil {
		t.Fatalf("unwrap DEK error: %+v", dekResp)
	}
	gotDEK, _ := base64.StdEncoding.DecodeString(dekResp["secret"].(string))
	if !bytes.Equal(gotDEK, dek1Secret) {
		t.Fatal("pooled unwrapped DEK mismatch")
	}

	sessResp := sendRecv(map[string]any{"envelope": base64.StdEncoding.EncodeToString(envSession)})
	if sessResp["error"] != nil || sessResp["ok"] != nil {
		t.Fatalf("unwrap session error: %+v", sessResp)
	}
	gotSess, _ := base64.StdEncoding.DecodeString(sessResp["secret"].(string))
	if !bytes.Equal(gotSess, sessionSecret) {
		t.Fatal("pooled unwrapped session secret mismatch")
	}

	dupLines, _ := json.Marshal(map[string]any{"op": "bind", "run": testRunID, "vault": testOtherVaultID})
	trailLine, _ := json.Marshal(map[string]any{"nonce": nonceB64})
	if _, err := stdin.Write(append(append(append(dupLines, '\n'), trailLine...), '\n')); err != nil {
		t.Fatalf("write duplicate bind: %v", err)
	}
	dupLine, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read duplicate bind response: %v", err)
	}
	var dupResp map[string]any
	if err := json.Unmarshal([]byte(dupLine), &dupResp); err != nil {
		t.Fatalf("unmarshal dup response: %v", err)
	}
	if !strings.Contains(fmt.Sprint(dupResp["error"]), "duplicate bind") {
		t.Fatalf("expected duplicate bind error, got %+v", dupResp)
	}

	_ = stdin.Close()
	rest, _ := io.ReadAll(reader)
	waitErr := cmd.Wait()
	if waitErr == nil {
		t.Fatal("expected non-zero exit after duplicate bind")
	}
	combinedOut := string(rest) + "\n" + stderr.String()
	if !strings.Contains(combinedOut, "duplicate bind") {
		t.Fatalf("expected duplicate bind diagnostic on exit, got %s", combinedOut)
	}
	if strings.Contains(string(rest), `"document"`) || strings.Contains(string(rest), `"secret"`) {
		t.Fatalf("recipient processed trailing request after duplicate bind: %s", string(rest))
	}
	if rep, err := vk.Close(ctx); err != nil || rep.Status != "pending_deletion" {
		t.Fatalf("Close pooled key: err=%v rep=%+v", err, rep)
	}
}
