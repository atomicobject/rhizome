package conformance_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controlplane"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
)

// TestConformance_E2EBrowserToVM_CompromisedRouterSeesZeroPlaintextAndCannotMITM
// integrates controlplane (PolicyService + DeliveryGate + Router with RouterLimits),
// confidential.PooledGuest (with independent PolicySigner), readerclient.Client,
// and the real Node WebCrypto browser client (web/cloud/e2e.mjs).
func TestConformance_E2EBrowserToVM_CompromisedRouterSeesZeroPlaintextAndCannotMITM(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	repoRoot, err := testcli.FindRepoRoot()
	if err != nil {
		t.Fatalf("FindRepoRoot: %v", err)
	}
	e2eModulePath := filepath.Join(repoRoot, "web", "cloud", "e2e.mjs")
	if _, err := os.Stat(e2eModulePath); err != nil {
		t.Fatalf("missing web/cloud/e2e.mjs at %s: %v", e2eModulePath, err)
	}

	ctx := context.Background()

	// Completely separate cryptographic authorities:
	//  1. ReleaseAuthority (Ed25519) — signs ReleaseTuples
	//  2. PolicyService (Ed25519)    — signs outer AccessPermits + inner E2EPermits
	//  3. Router v2 channel key (Ed25519) — only for host-to-guest framing, CANNOT forge E2EPermits
	//  4. Manifest authority (ECDSA P-256) — signs E2EReleaseManifest verified by browser
	releaseAuth, err := controlplane.NewReleaseAuthority("owner-e2e")
	if err != nil {
		t.Fatalf("NewReleaseAuthority: %v", err)
	}
	policyPub, policyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("policy keygen: %v", err)
	}
	_, routerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("router keygen: %v", err)
	}
	// DeliveryGate P-256 private key held ONLY by DeliveryGate — NEVER by Router, Client, or browser!
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gate keygen: %v", err)
	}
	manifestAuthorityPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("manifest authority keygen: %v", err)
	}
	manifestAuthorityPubRaw, err := readerwire.MarshalP256PublicKeyRaw(&manifestAuthorityPriv.PublicKey)
	if err != nil {
		t.Fatalf("MarshalP256PublicKeyRaw: %v", err)
	}
	impostorVMKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("impostor keygen: %v", err)
	}
	impostorVMPubRaw, err := readerwire.MarshalP256PublicKeyRaw(&impostorVMKey.PublicKey)
	if err != nil {
		t.Fatalf("MarshalP256PublicKeyRaw(impostor): %v", err)
	}

	policy, err := controlplane.NewPolicyService(
		releaseAuth.PublicKey(),
		controlplane.WithPolicySignerKey(policyPriv),
	)
	if err != nil {
		t.Fatalf("NewPolicyService: %v", err)
	}
	gate := policy.NewDeliveryGate()

	const (
		particleID   = controlplane.ParticleID("alpha")
		bundleDigest = "sha256:particle-alpha-conformance-2026"
		viewerID     = controlplane.ViewerID("alice@example.com")
	)

	binding := controlplane.ParticleBinding{
		ParticleID:    particleID,
		KeyARN:        "arn:aws:kms:us-east-1:555555555555:key/alpha",
		DBBinding:     "s3://state/alpha",
		BrowserOrigin: "https://alpha.particles.example",
	}
	approval, err := releaseAuth.SignRelease(controlplane.ReleaseTuple{
		ParticleID:    particleID,
		BundleDigest:  bundleDigest,
		Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
		KeyARN:        binding.KeyARN,
		DBBinding:     binding.DBBinding,
		BrowserOrigin: binding.BrowserOrigin,
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("SignRelease: %v", err)
	}
	if err := policy.RegisterParticle(binding, approval, []controlplane.Capability{controlplane.CapReadDB}, []controlplane.ViewerID{viewerID}, "lease-e2e-1"); err != nil {
		t.Fatalf("RegisterParticle: %v", err)
	}

	cli := testcli.Resolve(t)
	vaultKey, snapshotCT, probes := buildTestSnapshot(t, cli, "alpha", "r1", 4)
	target := probes[2]

	guestClient, tap := startRealPooledGuestWithGate(t, routerPriv, policyPub, gatePriv.PublicKey(), bundleDigest, nil)
	if err := guestClient.Open(ctx, makeHostedAssignment("e2e-conf-run", "alpha", "r1", "lease-e2e-1", 1, vaultKey, snapshotCT), noopAuthorize); err != nil {
		t.Fatalf("guestClient.Open: %v", err)
	}

	vmBinding := guestClient.Binding()
	nowMS := time.Now().UnixMilli()
	signedManifest, err := readerwire.SignE2EReleaseManifest(manifestAuthorityPriv, readerwire.E2EReleaseManifest{
		Vault:        vmBinding.Vault,
		Revision:     vmBinding.Revision,
		Lease:        vmBinding.Lease,
		Generation:   vmBinding.Generation,
		BundleDigest: guestClient.BundleDigest(),
		VMSignPub:    base64.StdEncoding.EncodeToString(guestClient.E2EPublicKey()),
		IssuedAtMS:   nowMS - 1000,
		ExpiresAtMS:  nowMS + 120_000,
	})
	if err != nil {
		t.Fatalf("SignE2EReleaseManifest: %v", err)
	}

	router, err := controlplane.NewRouter(
		policy.PublicKey(),
		policy,
		forwarderFunc(func(fCtx context.Context, assign controlplane.Assignment, env controlplane.EncryptedEnvelope) (controlplane.EncryptedReply, error) {
			var relayReq readerclient.E2ERelayRequest
			if err := json.Unmarshal(env.Ciphertext, &relayReq); err != nil {
				return controlplane.EncryptedReply{}, err
			}
			relayResp, err := guestClient.E2ERelay(fCtx, relayReq, noopAuthorize)
			if err != nil {
				return controlplane.EncryptedReply{}, err
			}
			rawResp, err := json.Marshal(relayResp)
			if err != nil {
				return controlplane.EncryptedReply{}, err
			}
			return controlplane.EncryptedReply{
				ParticleID:   assign.ParticleID,
				AssignmentID: assign.AssignmentID,
				Generation:   assign.Generation,
				Ciphertext:   rawResp,
			}, nil
		}),
		controlplane.RouterLimits{
			MaxConcurrentPerParticle:        8,
			MaxCiphertextBytes:              256 << 10,
			MaxBytesPerSecPerParticle:       2 << 20,
			MaxRequestsPerWindowPerParticle: 64,
			RateWindow:                      time.Second,
		},
		controlplane.WithObservePayloads(true),
	)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// Track whether the test is simulating a compromised router attack on handshake or permit.
	var revokeBeforeNextDelivery atomic.Bool
	// PolicyService/DeliveryGate remembers the respKeyAAD bound to each issued permit
	// so DeliveryGate can unwrap gate_wrapped_key ONLY when live authorization succeeds.
	var permitAADMu sync.Mutex
	permitKeyAADs := make(map[string][]byte)

	mux := http.NewServeMux()
	// Normal opaque router handshake endpoint.
	mux.HandleFunc("/handshake", func(w http.ResponseWriter, r *http.Request) {
		var req readerclient.E2EHandshakeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resp, err := guestClient.E2EHandshake(r.Context(), req, noopAuthorize)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		switch r.URL.Query().Get("attack") {
		case "impostor_key":
			// Compromised router substitutes its own impostor VM signing key!
			resp.VMSignPub = base64.StdEncoding.EncodeToString(impostorVMPubRaw)
		case "wrong_bundle":
			// Compromised router alters bundle_digest!
			resp.BundleDigest = "sha256:tampered-rogue-bundle"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	// Independent PolicyService permit endpoint (issues BOTH outer AccessPermit + inner E2EPermit).
	// When ?forged=1 is set, simulates a compromised router trying to forge an E2EPermit with routerPriv!
	mux.HandleFunc("/permit", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Viewer        string `json:"viewer"`
			E2ESessionID  string `json:"e2e_session_id"`
			Operation     string `json:"operation"`
			RequestDigest string `json:"request_digest"`
			Seq           uint64 `json:"seq"`
			RequestNonce  string `json:"request_nonce"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		digest, err := readerwire.DecodeHex32(req.RequestDigest)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		nonceSlice, err := readerwire.DecodeBase64Exact(req.RequestNonce, readerwire.E2ERequestNonceSize)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var nonce [readerwire.E2ERequestNonceSize]byte
		copy(nonce[:], nonceSlice)

		outerPermit, err := policy.IssuePermit(r.Context(), controlplane.PermitRequest{
			Viewer:        controlplane.ViewerID(req.Viewer),
			ParticleID:    particleID,
			SessionID:     req.E2ESessionID,
			Operation:     req.Operation,
			RequestDigest: req.RequestDigest,
			Seq:           req.Seq,
			TTL:           25 * time.Second,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}

		signer := policyPriv
		if r.URL.Query().Get("forged") == "1" {
			// Compromised router does NOT hold policyPriv; tries signing with its own routerPriv!
			signer = routerPriv
		}
		now := time.Now().UnixMilli()
		innerPermit := readerwire.SignE2EPermit(signer, readerwire.E2EPermitParams{
			Vault:         vmBinding.Vault,
			Revision:      vmBinding.Revision,
			Lease:         vmBinding.Lease,
			Generation:    vmBinding.Generation,
			Viewer:        req.Viewer,
			E2ESessionID:  req.E2ESessionID,
			Operation:     req.Operation,
			RequestDigest: digest,
			Seq:           req.Seq,
			RequestNonce:  nonce,
			IssuedAtMS:    now - 1000,
			ExpiresAtMS:   now + 25_000,
		})
		keyAAD := readerwire.E2EResponseKeyAAD(
			vmBinding.Vault,
			vmBinding.Revision,
			vmBinding.Lease,
			vmBinding.Generation,
			req.E2ESessionID,
			bundleDigest,
			req.Seq,
			digest,
			nonce,
		)
		permitAADMu.Lock()
		permitKeyAADs[outerPermit.PermitID] = keyAAD
		permitAADMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"outer_permit": outerPermit,
			"inner_permit": innerPermit,
		})
	})

	// Opaque Router + DeliveryGate relay endpoint.
	mux.HandleFunc("/relay", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OuterPermit controlplane.AccessPermit    `json:"outer_permit"`
			Relay       readerclient.E2ERelayRequest `json:"relay"`
			Sealed      bool                         `json:"sealed"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		wireReq, err := json.Marshal(body.Relay)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		replyEnv, err := router.Route(r.Context(), controlplane.EncryptedEnvelope{
			Permit:     body.OuterPermit,
			Ciphertext: wireReq,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		var relayResp readerclient.E2ERelayResponse
		if err := json.Unmarshal(replyEnv.Ciphertext, &relayResp); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		// Optionally revoke viewer right before DeliveryGate runs!
		if revokeBeforeNextDelivery.Swap(false) {
			_ = policy.RevokeViewer(particleID, body.OuterPermit.Viewer)
		}

		if body.Sealed {
			// Capture the FULL raw wire response {ciphertext, gate_wrapped_key} observed by
			// an untrusted/hostile relay BEFORE DeliveryGate runs.
			capturedRawResp := relayResp
			gateWrappedRaw, decErr := readerwire.DecodeBase64Strict(relayResp.WrappedKey, 1024)
			if decErr != nil {
				http.Error(w, decErr.Error(), http.StatusInternalServerError)
				return
			}
			permitAADMu.Lock()
			keyAAD := permitKeyAADs[body.OuterPermit.PermitID]
			permitAADMu.Unlock()

			releasedWK, gateErr := gate.ReleaseDecryptionKey(
				body.OuterPermit.Viewer,
				particleID,
				replyEnv.AssignmentID,
				replyEnv.Generation,
				body.OuterPermit,
				gateWrappedRaw,
				func(wrapped []byte) ([]byte, error) {
					return readerwire.OpenForDeliveryGate(gatePriv, keyAAD, wrapped)
				},
			)
			if gateErr != nil {
				// Withhold wrapped_key in normal reply, AND return hostile_relay_captured
				// (the full raw {ciphertext, gate_wrapped_key} seen by the relay before
				// DeliveryGate) so the Node browser proves it CANNOT decrypt even if a
				// hostile relay bypasses DeliveryGate and forwards the entire wire frame!
				relayResp.WrappedKey = ""
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"revoked":                true,
					"error":                  gateErr.Error(),
					"reply":                  relayResp,
					"hostile_relay_captured": capturedRawResp,
				})
				return
			}
			relayResp.WrappedKey = base64.StdEncoding.EncodeToString(releasedWK)
		} else {
			if gateErr := gate.Deliver(
				body.OuterPermit.Viewer,
				particleID,
				replyEnv.AssignmentID,
				replyEnv.Generation,
				body.OuterPermit,
				func() error { return nil },
			); gateErr != nil {
				http.Error(w, gateErr.Error(), http.StatusForbidden)
				return
			}
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"revoked": false,
			"reply":   relayResp,
		})
	})

	mux.HandleFunc("/arm-revoke", func(w http.ResponseWriter, r *http.Request) {
		revokeBeforeNextDelivery.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	manifestJSON, err := json.Marshal(signedManifest)
	if err != nil {
		t.Fatalf("marshal signedManifest: %v", err)
	}

	nodeScript := fmt.Sprintf(`
import { pathToFileURL } from "node:url";
const {
  bytesToBase64,
  bytesToHex,
  computeRequestDigest,
  createHandshakeInit,
  decryptResponse,
  encryptRequest,
  verifyHandshakeAndEstablishSession,
} = await import(pathToFileURL(%q).href);

const baseURL = %q;
const expectedManifest = %s;
const manifestSignerPub = %q;
const searchQuery = %q;
const viewer = %q;

async function postJSON(path, body) {
  const res = await fetch(baseURL + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const text = await res.text();
  return { status: res.status, ok: res.ok, text, json: res.ok && text ? JSON.parse(text) : null };
}

// 1. Compromised router MITM attacks on handshake MUST be rejected by browser verification:
// 1a. Impostor VM signing key
{
  const initBad = await createHandshakeInit();
  const hsBad = await postJSON("/handshake?attack=impostor_key", initBad.request);
  if (!hsBad.ok) throw new Error("impostor handshake transport failed: " + hsBad.text);
  let rejected = false;
  try {
    await verifyHandshakeAndEstablishSession({
      expectedManifest,
      manifestSignerPub,
      browserNonce: initBad.browserNonce,
      browserECDHKeyPair: initBad.browserECDHKeyPair,
      e2eSessionID: initBad.e2eSessionID,
      handshakeResponse: hsBad.json,
      nowMS: Date.now(),
    });
  } catch (e) {
    rejected = true;
  }
  if (!rejected) throw new Error("browser accepted impostor VM signing key!");
}

// 1b. Wrong bundle digest
{
  const initBad = await createHandshakeInit();
  const hsBad = await postJSON("/handshake?attack=wrong_bundle", initBad.request);
  if (!hsBad.ok) throw new Error("wrong_bundle handshake transport failed: " + hsBad.text);
  let rejected = false;
  try {
    await verifyHandshakeAndEstablishSession({
      expectedManifest,
      manifestSignerPub,
      browserNonce: initBad.browserNonce,
      browserECDHKeyPair: initBad.browserECDHKeyPair,
      e2eSessionID: initBad.e2eSessionID,
      handshakeResponse: hsBad.json,
      nowMS: Date.now(),
    });
  } catch (e) {
    rejected = true;
  }
  if (!rejected) throw new Error("browser accepted wrong bundle digest!");
}

// 2. Genuine handshake against signed E2EReleaseManifest succeeds.
const init = await createHandshakeInit();
const hsResp = await postJSON("/handshake", init.request);
if (!hsResp.ok) throw new Error("genuine handshake failed: " + hsResp.text);
const session = await verifyHandshakeAndEstablishSession({
  expectedManifest,
  manifestSignerPub,
  browserNonce: init.browserNonce,
  browserECDHKeyPair: init.browserECDHKeyPair,
  e2eSessionID: init.e2eSessionID,
  handshakeResponse: hsResp.json,
  nowMS: Date.now(),
});

// 3. Search through opaque Router + DeliveryGate.
const nonce1 = globalThis.crypto.getRandomValues(new Uint8Array(16));
const digest1 = await computeRequestDigest("search", searchQuery, nonce1);
const p1 = await postJSON("/permit", {
  viewer,
  e2e_session_id: session.e2eSessionID,
  operation: "search",
  request_digest: bytesToHex(digest1),
  seq: 1,
  request_nonce: bytesToBase64(nonce1),
});
if (!p1.ok) throw new Error("permit 1 failed: " + p1.text);
const enc1 = await encryptRequest(session, { seq: 1, permit: p1.json.inner_permit, value: searchQuery, sealResponse: true });
const relay1 = await postJSON("/relay", { outer_permit: p1.json.outer_permit, relay: enc1, sealed: true });
if (!relay1.ok || relay1.json.revoked || !relay1.json.reply.wrapped_key) throw new Error("relay 1 failed: " + relay1.text);
const searchReply = await decryptResponse(session, {
  seq: 1,
  reqDigest: digest1,
  reqNonce: nonce1,
  ciphertext: relay1.json.reply.ciphertext,
  wrapped_key: relay1.json.reply.wrapped_key,
});
if (!searchReply.ok || !Array.isArray(searchReply.ids) || searchReply.ids.length !== 1) {
  throw new Error("unexpected search reply: " + JSON.stringify(searchReply));
}
const handle = searchReply.ids[0];

// 4. Sealed-envelope Read through opaque Router + DeliveryGate.
const nonce2 = globalThis.crypto.getRandomValues(new Uint8Array(16));
const digest2 = await computeRequestDigest("read", handle, nonce2);
const p2 = await postJSON("/permit", {
  viewer,
  e2e_session_id: session.e2eSessionID,
  operation: "read",
  request_digest: bytesToHex(digest2),
  seq: 2,
  request_nonce: bytesToBase64(nonce2),
});
if (!p2.ok) throw new Error("permit 2 failed: " + p2.text);
const enc2 = await encryptRequest(session, {
  seq: 2,
  permit: p2.json.inner_permit,
  value: handle,
  sealResponse: true,
});
const relay2 = await postJSON("/relay", { outer_permit: p2.json.outer_permit, relay: enc2, sealed: true });
if (!relay2.ok || relay2.json.revoked || !relay2.json.reply.wrapped_key) {
  throw new Error("sealed read relay failed: " + relay2.text);
}
const readReply = await decryptResponse(session, {
  seq: 2,
  reqDigest: digest2,
  reqNonce: nonce2,
  ciphertext: relay2.json.reply.ciphertext,
  wrapped_key: relay2.json.reply.wrapped_key,
});
if (!readReply.ok || typeof readReply.body !== "string") {
  throw new Error("unexpected read reply: " + JSON.stringify(readReply));
}

// 5. Compromised router minting its own E2EPermit with rogue key is REJECTED inside PooledGuest!
const nonce3 = globalThis.crypto.getRandomValues(new Uint8Array(16));
const digest3 = await computeRequestDigest("read", handle, nonce3);
const p3Forged = await postJSON("/permit?forged=1", {
  viewer,
  e2e_session_id: session.e2eSessionID,
  operation: "read",
  request_digest: bytesToHex(digest3),
  seq: 3,
  request_nonce: bytesToBase64(nonce3),
});
if (!p3Forged.ok) throw new Error("forged permit helper failed: " + p3Forged.text);
const enc3 = await encryptRequest(session, {
  seq: 3,
  permit: p3Forged.json.inner_permit,
  value: handle,
  sealResponse: true,
});
const relay3 = await postJSON("/relay", { outer_permit: p3Forged.json.outer_permit, relay: enc3, sealed: true });
if (relay3.ok || relay3.status !== 403 || !relay3.text.includes("guest rejected authorization")) {
  throw new Error("expected PooledGuest authorization rejection for forged router E2EPermit, got status=" + relay3.status + " body=" + relay3.text);
}

// 6. Revoking viewer at DeliveryGate withholds wrapped_key, leaving browser unable to decrypt!
await postJSON("/arm-revoke", {});
const nonce4 = globalThis.crypto.getRandomValues(new Uint8Array(16));
const digest4 = await computeRequestDigest("read", handle, nonce4);
const p4 = await postJSON("/permit", {
  viewer,
  e2e_session_id: session.e2eSessionID,
  operation: "read",
  request_digest: bytesToHex(digest4),
  seq: 4,
  request_nonce: bytesToBase64(nonce4),
});
if (!p4.ok) throw new Error("permit 4 failed: " + p4.text);
const enc4 = await encryptRequest(session, {
  seq: 4,
  permit: p4.json.inner_permit,
  value: handle,
  sealResponse: true,
});
const relay4 = await postJSON("/relay", { outer_permit: p4.json.outer_permit, relay: enc4, sealed: true });
if (!relay4.ok || !relay4.json.revoked || relay4.json.reply.wrapped_key) {
  throw new Error("expected DeliveryGate revocation withholding wrapped_key: " + relay4.text);
}
let decryptWithheldFailed = false;
try {
  await decryptResponse(session, {
    seq: 4,
    reqDigest: digest4,
    reqNonce: nonce4,
    ciphertext: relay4.json.reply.ciphertext,
  });
} catch (e) {
  decryptWithheldFailed = true;
}
if (!decryptWithheldFailed) {
  throw new Error("browser decrypted sealed response after DeliveryGate withheld wrapped_key!");
}

// 6b. CRITICAL HOSTILE RELAY REGRESSION TEST: hostile relay captured the FULL raw wire
//     response {ciphertext, wrapped_key} (containing gate_wrapped_key) BEFORE DeliveryGate
//     ran and forwards THAT FULL CAPTURED RESPONSE directly to the revoked browser!
//     Browser MUST fail cryptographically because it lacks DeliveryGate's private key!
const hostileCaptured = relay4.json.hostile_relay_captured;
if (!hostileCaptured || !hostileCaptured.ciphertext || !hostileCaptured.wrapped_key) {
  throw new Error("expected hostile_relay_captured with both ciphertext and gate_wrapped_key: " + relay4.text);
}
let hostileBypassFailed = false;
try {
  await decryptResponse(session, {
    seq: 4,
    reqDigest: digest4,
    reqNonce: nonce4,
    ciphertext: hostileCaptured.ciphertext,
    wrapped_key: hostileCaptured.wrapped_key,
  });
} catch (e) {
  hostileBypassFailed = true;
}
if (!hostileBypassFailed) {
  throw new Error("revoked browser decrypted hostile-relay captured {ciphertext, gate_wrapped_key} bypassing DeliveryGate!");
}

process.stdout.write(JSON.stringify({ handle, body_b64: readReply.body }));
`, e2eModulePath, srv.URL, string(manifestJSON), base64.StdEncoding.EncodeToString(manifestAuthorityPubRaw), target.query, string(viewerID))

	cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, nodeBin, "--input-type=module", "-e", nodeScript)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node browser conformance script failed: %v\nstderr:\n%s\nstdout:\n%s", err, stderr.String(), stdout.String())
	}

	var result struct {
		Handle  string `json:"handle"`
		BodyB64 string `json:"body_b64"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode node output %q: %v", stdout.String(), err)
	}
	gotBody, err := base64.StdEncoding.DecodeString(result.BodyB64)
	if err != nil {
		t.Fatalf("decode body_b64: %v", err)
	}
	if !bytes.Equal(gotBody, target.body) {
		t.Fatalf("decrypted note mismatch:\ngot:  %q\nwant: %q", string(gotBody), string(target.body))
	}

	// Verify ZERO plaintext leakage in BOTH Router.InspectObservedPayloads() AND raw guest wire tap!
	observed := router.InspectObservedPayloads()
	if len(observed) < 4 {
		t.Fatalf("expected >=4 observed router payloads (req+reply pairs), got %d", len(observed))
	}
	secrets := [][]byte{
		[]byte(target.query),
		[]byte(result.Handle),
		target.body,
		[]byte(result.BodyB64),
		[]byte("Synthetic Note"),
	}
	for i, obs := range observed {
		for _, secret := range secrets {
			if len(secret) > 0 && bytes.Contains(obs.Ciphertext, secret) {
				t.Fatalf("router observed payload #%d (%s) leaked secret %q!", i, obs.Direction, string(secret))
			}
		}
	}
	rxWire, txWire := tap.Snapshot()
	for _, secret := range secrets {
		if len(secret) > 0 && (bytes.Contains(rxWire, secret) || bytes.Contains(txWire, secret)) {
			t.Fatalf("host-to-guest wire tap leaked secret %q!", string(secret))
		}
	}

	// Verify PolicyService viewer revocation persisted (subsequent permit issuance fails).
	if _, err := policy.IssuePermit(ctx, controlplane.PermitRequest{
		Viewer:        viewerID,
		ParticleID:    particleID,
		SessionID:     "post-revoke",
		Operation:     "read",
		RequestDigest: "d-post",
		Seq:           5,
	}); !errors.Is(err, controlplane.ErrUnauthorized) {
		t.Fatalf("post-revoke IssuePermit: got %v, want ErrUnauthorized", err)
	}
}
