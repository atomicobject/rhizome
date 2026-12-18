import test from "node:test";
import assert from "node:assert/strict";
import { validateVerifierPubKey } from "./verifierKey.mjs";

import {
  DIR_B2G,
  DIR_G2B,
  DIR_G2B_KEY,
  E2E_B2G_DOMAIN,
  E2E_B2G_IV_DOMAIN,
  E2E_G2B_DOMAIN,
  E2E_G2B_IV_DOMAIN,
  base64ToBytes,
  buildHandshakeTranscript,
  buildManifestTranscript,
  buildRequestAAD,
  buildResponseAAD,
  buildResponseKeyAAD,
  bytesToBase64,
  bytesToHex,
  computeRequestDigest,
  createHandshakeInit,
  decryptResponse,
  deriveE2ENonce,
  encryptRequest,
  utf8Bytes,
  verifyHandshakeAndEstablishSession,
  verifyReleaseManifest,
} from "./e2e.mjs";

const subtle = globalThis.crypto.subtle;

async function generateSignKeyPair() {
  const kp = await subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, [
    "sign",
    "verify",
  ]);

  const rawPub = new Uint8Array(await subtle.exportKey("raw", kp.publicKey));

  return { ...kp, rawPub };
}

async function signManifest(authorityPriv, manifest) {
  const transcript = buildManifestTranscript(manifest);

  const sig = new Uint8Array(
    await subtle.sign({ name: "ECDSA", hash: "SHA-256" }, authorityPriv, transcript),
  );

  return { ...manifest, signature: bytesToBase64(sig) };
}

// Simulates the confidential VM side of the handshake and request/response processing using WebCrypto.
async function simulateVMHandshake({
  vmSignKP,
  vault,
  revision,
  lease,
  generation,
  bundleDigest,
  initReq,
}) {
  const vmECDH = await subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, true, [
    "deriveBits",
  ]);

  const vmECDHPubRaw = new Uint8Array(await subtle.exportKey("raw", vmECDH.publicKey));
  const vmNonce = globalThis.crypto.getRandomValues(new Uint8Array(32));
  const browserECDHPubRaw = base64ToBytes(initReq.browser_ecdh_pub, 65);
  const browserNonce = base64ToBytes(initReq.browser_nonce, 32);

  const transcript = buildHandshakeTranscript({
    vault,
    revision,
    lease,
    generation,
    bundleDigest,
    e2eSessionID: initReq.e2e_session_id,
    browserNonce,
    vmNonce,
    browserECDHPub: browserECDHPubRaw,
    vmECDHPub: vmECDHPubRaw,
    vmSignPub: vmSignKP.rawPub,
  });

  const sig = new Uint8Array(
    await subtle.sign({ name: "ECDSA", hash: "SHA-256" }, vmSignKP.privateKey, transcript),
  );

  const browserPubKey = await subtle.importKey(
    "raw",
    browserECDHPubRaw,
    { name: "ECDH", namedCurve: "P-256" },
    false,
    [],
  );

  const sharedBits = await subtle.deriveBits(
    { name: "ECDH", public: browserPubKey },
    vmECDH.privateKey,
    256,
  );

  const hkdfKey = await subtle.importKey("raw", sharedBits, "HKDF", false, ["deriveBits"]);
  const salt = new Uint8Array(await subtle.digest("SHA-256", transcript));

  const derive = async (info, len) =>
    new Uint8Array(
      await subtle.deriveBits(
        { name: "HKDF", hash: "SHA-256", salt, info: utf8Bytes(info) },
        hkdfKey,
        len * 8,
      ),
    );

  const [b2gKeyRaw, b2gIV, g2bKeyRaw, g2bIV] = await Promise.all([
    derive(E2E_B2G_DOMAIN, 32),
    derive(E2E_B2G_IV_DOMAIN, 12),
    derive(E2E_G2B_DOMAIN, 32),
    derive(E2E_G2B_IV_DOMAIN, 12),
  ]);

  const b2gKey = await subtle.importKey("raw", b2gKeyRaw, { name: "AES-GCM" }, false, ["decrypt"]);

  const g2bKey = await subtle.importKey("raw", g2bKeyRaw, { name: "AES-GCM" }, false, ["encrypt"]);

  return {
    response: {
      v: 2,
      op: "e2e-handshake",
      ok: true,
      lease,
      session_id: "router-sess-1",
      e2e_session_id: initReq.e2e_session_id,
      vm_nonce: bytesToBase64(vmNonce),
      vm_ecdh_pub: bytesToBase64(vmECDHPubRaw),
      vm_sign_pub: bytesToBase64(vmSignKP.rawPub),
      bundle_digest: bundleDigest,
      signature: bytesToBase64(sig),
    },
    vmState: {
      vault,
      revision,
      lease,
      generation,
      bundleDigest,
      e2eSessionID: initReq.e2e_session_id,
      b2gKey,
      b2gIV,
      g2bKey,
      g2bIV,
    },
  };
}

async function vmHandleRequest(vmState, frame, replyObj, { sealResponse = false } = {}) {
  const aad = buildRequestAAD({
    vault: vmState.vault,
    revision: vmState.revision,
    lease: vmState.lease,
    generation: vmState.generation,
    e2eSessionID: vmState.e2eSessionID,
    bundleDigest: vmState.bundleDigest,
    seq: frame.seq,
  });

  const plainBuf = await subtle.decrypt(
    {
      name: "AES-GCM",
      iv: deriveE2ENonce(vmState.b2gIV, DIR_B2G, frame.seq),
      additionalData: aad,
      tagLength: 128,
    },
    vmState.b2gKey,
    base64ToBytes(frame.ciphertext),
  );

  const inner = JSON.parse(new TextDecoder().decode(plainBuf));
  const reqNonce = base64ToBytes(inner.permit.request_nonce, 16);
  const reqDigest = await computeRequestDigest(inner.permit.operation, inner.value, reqNonce);

  const respAADParams = {
    vault: vmState.vault,
    revision: vmState.revision,
    lease: vmState.lease,
    generation: vmState.generation,
    e2eSessionID: vmState.e2eSessionID,
    bundleDigest: vmState.bundleDigest,
    seq: frame.seq,
    reqDigest,
    reqNonce,
  };

  const respAAD = buildResponseAAD(respAADParams);
  const replyBytes = utf8Bytes(JSON.stringify(replyObj));

  if (!sealResponse) {
    const ct = new Uint8Array(
      await subtle.encrypt(
        {
          name: "AES-GCM",
          iv: deriveE2ENonce(vmState.g2bIV, DIR_G2B, frame.seq),
          additionalData: respAAD,
          tagLength: 128,
        },
        vmState.g2bKey,
        replyBytes,
      ),
    );

    return { inner, ciphertext: bytesToBase64(ct), reqDigest, reqNonce };
  }

  const dekRaw = globalThis.crypto.getRandomValues(new Uint8Array(32));
  const dekKey = await subtle.importKey("raw", dekRaw, { name: "AES-GCM" }, false, ["encrypt"]);

  const ct = new Uint8Array(
    await subtle.encrypt(
      {
        name: "AES-GCM",
        iv: deriveE2ENonce(vmState.g2bIV, DIR_G2B, frame.seq),
        additionalData: respAAD,
        tagLength: 128,
      },
      dekKey,
      replyBytes,
    ),
  );

  const wrappedKey = new Uint8Array(
    await subtle.encrypt(
      {
        name: "AES-GCM",
        iv: deriveE2ENonce(vmState.g2bIV, DIR_G2B_KEY, frame.seq),
        additionalData: buildResponseKeyAAD(respAADParams),
        tagLength: 128,
      },
      vmState.g2bKey,
      dekRaw,
    ),
  );

  return {
    inner,
    ciphertext: bytesToBase64(ct),
    wrapped_key: bytesToBase64(wrappedKey),
    reqDigest,
    reqNonce,
  };
}

test("handshake verification, manifest auth, and encrypt/decrypt roundtrip (direct + sealed)", async () => {
  const authorityKP = await generateSignKeyPair();
  const vmSignKP = await generateSignKeyPair();
  const now = Date.now();

  const expectedManifest = await signManifest(authorityKP.privateKey, {
    vault: "client-b",
    revision: "rev-42",
    lease: "lease-b-1",
    generation: 5,
    bundle_digest: "sha256:approved-bundle-b",
    vm_sign_pub: bytesToBase64(vmSignKP.rawPub),
    issued_at_ms: now - 1000,
    expires_at_ms: now + 60_000,
  });

  const init = await createHandshakeInit();

  const { response, vmState } = await simulateVMHandshake({
    vmSignKP,
    vault: expectedManifest.vault,
    revision: expectedManifest.revision,
    lease: expectedManifest.lease,
    generation: expectedManifest.generation,
    bundleDigest: expectedManifest.bundle_digest,
    initReq: init.request,
  });

  const session = await verifyHandshakeAndEstablishSession({
    expectedManifest,
    manifestSignerPub: authorityKP.rawPub,
    browserNonce: init.browserNonce,
    browserECDHKeyPair: init.browserECDHKeyPair,
    e2eSessionID: init.e2eSessionID,
    handshakeResponse: response,
    nowMS: now,
  });

  // Direct mode roundtrip.
  const reqNonce1 = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const reqDigest1 = await computeRequestDigest("search", "confidential-board-deck", reqNonce1);

  const permit1 = {
    operation: "search",
    request_digest: bytesToHex(reqDigest1),
    request_nonce: bytesToBase64(reqNonce1),
    seq: 1,
  };

  const enc1 = await encryptRequest(session, {
    seq: 1,
    permit: permit1,
    value: "confidential-board-deck",
  });

  assert.equal(enc1.ciphertext.includes("confidential-board-deck"), false);

  const vmOut1 = await vmHandleRequest(vmState, enc1, {
    ok: true,
    revision: "rev-42",
    ids: ["n_0001"],
  });

  assert.equal(vmOut1.inner.value, "confidential-board-deck");

  const dec1 = await decryptResponse(session, {
    seq: 1,
    reqDigest: bytesToHex(reqDigest1),
    reqNonce: bytesToBase64(reqNonce1),
    ciphertext: vmOut1.ciphertext,
  });

  assert.deepEqual(dec1, { ok: true, revision: "rev-42", ids: ["n_0001"] });

  // Sealed-envelope mode (wrapped_key withheld on revocation).
  const reqNonce2 = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const reqDigest2 = await computeRequestDigest("read", "n_0001", reqNonce2);

  const permit2 = {
    operation: "read",
    request_digest: bytesToHex(reqDigest2),
    request_nonce: bytesToBase64(reqNonce2),
    seq: 2,
  };

  const enc2 = await encryptRequest(session, {
    seq: 2,
    permit: permit2,
    value: "n_0001",
    sealResponse: true,
  });

  const vmOut2 = await vmHandleRequest(
    vmState,
    enc2,
    { ok: true, revision: "rev-42", body: bytesToBase64(utf8Bytes("TOP SECRET REPORT")) },
    { sealResponse: true },
  );

  // Without wrapped_key (simulating DeliveryGate withholding key after revocation), decrypt must fail!
  await assert.rejects(() =>
    decryptResponse(session, {
      seq: 2,
      reqDigest: reqDigest2,
      reqNonce: reqNonce2,
      ciphertext: vmOut2.ciphertext,
    }),
  );

  // With wrapped_key released, decrypt succeeds!
  const dec2 = await decryptResponse(session, {
    seq: 2,
    reqDigest: reqDigest2,
    reqNonce: reqNonce2,
    ciphertext: vmOut2.ciphertext,
    wrapped_key: vmOut2.wrapped_key,
  });

  assert.equal(new TextDecoder().decode(base64ToBytes(dec2.body)), "TOP SECRET REPORT");
});

test("impostor VM and wrong bundle digest are rejected during handshake", async () => {
  const authorityKP = await generateSignKeyPair();
  const realVMKP = await generateSignKeyPair();
  const impostorVMKP = await generateSignKeyPair();
  const now = Date.now();

  const expectedManifest = await signManifest(authorityKP.privateKey, {
    vault: "client-b",
    revision: "rev-42",
    lease: "lease-b-1",
    generation: 1,
    bundle_digest: "sha256:approved-bundle-b",
    vm_sign_pub: bytesToBase64(realVMKP.rawPub),
    issued_at_ms: now - 1000,
    expires_at_ms: now + 60_000,
  });

  const init = await createHandshakeInit();

  // Case 1: Router substitutes Impostor VM with its own identity key.
  const impostor = await simulateVMHandshake({
    vmSignKP: impostorVMKP,
    vault: expectedManifest.vault,
    revision: expectedManifest.revision,
    lease: expectedManifest.lease,
    generation: expectedManifest.generation,
    bundleDigest: expectedManifest.bundle_digest,
    initReq: init.request,
  });

  await assert.rejects(
    () =>
      verifyHandshakeAndEstablishSession({
        expectedManifest,
        manifestSignerPub: authorityKP.rawPub,
        browserNonce: init.browserNonce,
        browserECDHKeyPair: init.browserECDHKeyPair,
        e2eSessionID: init.e2eSessionID,
        handshakeResponse: impostor.response,
      }),
    /VM identity public key does not match/,
  );

  // Case 2: Impostor lies about vm_sign_pub (claims realVMKP.rawPub) but signs with impostor key.
  const spoofedResp = {
    ...impostor.response,
    vm_sign_pub: bytesToBase64(realVMKP.rawPub),
  };

  await assert.rejects(
    () =>
      verifyHandshakeAndEstablishSession({
        expectedManifest,
        manifestSignerPub: authorityKP.rawPub,
        browserNonce: init.browserNonce,
        browserECDHKeyPair: init.browserECDHKeyPair,
        e2eSessionID: init.e2eSessionID,
        handshakeResponse: spoofedResp,
      }),
    /VM handshake signature verification failed/,
  );

  // Case 3: Real VM signs wrong bundle digest (e.g., downgrade or wrong app build).
  const wrongBundle = await simulateVMHandshake({
    vmSignKP: realVMKP,
    vault: expectedManifest.vault,
    revision: expectedManifest.revision,
    lease: expectedManifest.lease,
    generation: expectedManifest.generation,
    bundleDigest: "sha256:malicious-bundle-a",
    initReq: init.request,
  });

  await assert.rejects(
    () =>
      verifyHandshakeAndEstablishSession({
        expectedManifest,
        manifestSignerPub: authorityKP.rawPub,
        browserNonce: init.browserNonce,
        browserECDHKeyPair: init.browserECDHKeyPair,
        e2eSessionID: init.e2eSessionID,
        handshakeResponse: wrongBundle.response,
      }),
    /bundle digest mismatch/,
  );

  // Case 4: Forged release manifest signed by compromised router (not authorityKP).
  const forgedManifest = await signManifest(impostorVMKP.privateKey, {
    ...expectedManifest,
    vm_sign_pub: bytesToBase64(impostorVMKP.rawPub),
  });

  await assert.rejects(
    () =>
      verifyHandshakeAndEstablishSession({
        expectedManifest: forgedManifest,
        manifestSignerPub: authorityKP.rawPub,
        browserNonce: init.browserNonce,
        browserECDHKeyPair: init.browserECDHKeyPair,
        e2eSessionID: init.e2eSessionID,
        handshakeResponse: impostor.response,
      }),
    /release manifest signature verification failed/,
  );
});

test("ciphertext tampering, cross-request splicing, and wrong-assignment splicing fail", async () => {
  const authorityKP = await generateSignKeyPair();
  const vmSignKP = await generateSignKeyPair();
  const now = Date.now();

  const manifest = await signManifest(authorityKP.privateKey, {
    vault: "client-b",
    revision: "rev-42",
    lease: "lease-b-1",
    generation: 2,
    bundle_digest: "sha256:approved-bundle-b",
    vm_sign_pub: bytesToBase64(vmSignKP.rawPub),
    issued_at_ms: now - 1000,
    expires_at_ms: now + 60_000,
  });

  const init = await createHandshakeInit();

  const { response, vmState } = await simulateVMHandshake({
    vmSignKP,
    vault: manifest.vault,
    revision: manifest.revision,
    lease: manifest.lease,
    generation: manifest.generation,
    bundleDigest: manifest.bundle_digest,
    initReq: init.request,
  });

  const session = await verifyHandshakeAndEstablishSession({
    expectedManifest: manifest,
    manifestSignerPub: authorityKP.rawPub,
    browserNonce: init.browserNonce,
    browserECDHKeyPair: init.browserECDHKeyPair,
    e2eSessionID: init.e2eSessionID,
    handshakeResponse: response,
    nowMS: now,
  });

  const nonce1 = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const digest1 = await computeRequestDigest("search", "q1", nonce1);

  const enc1 = await encryptRequest(session, {
    seq: 1,
    permit: {
      operation: "search",
      request_digest: bytesToHex(digest1),
      request_nonce: bytesToBase64(nonce1),
      seq: 1,
    },
    value: "q1",
  });

  const vmOut1 = await vmHandleRequest(vmState, enc1, { ok: true, ids: ["h1"] });

  // Tampered ciphertext byte must fail.
  const tamperedBytes = base64ToBytes(vmOut1.ciphertext);
  tamperedBytes[0] ^= 0xff;
  await assert.rejects(() =>
    decryptResponse(session, {
      seq: 1,
      reqDigest: digest1,
      reqNonce: nonce1,
      ciphertext: bytesToBase64(tamperedBytes),
    }),
  );

  // Cross-request splice: decrypt seq=1 response under seq=2 must fail.
  await assert.rejects(() =>
    decryptResponse(session, {
      seq: 2,
      reqDigest: digest1,
      reqNonce: nonce1,
      ciphertext: vmOut1.ciphertext,
    }),
  );

  // Cross-request splice: decrypt with different reqDigest must fail.
  const digest2 = await computeRequestDigest("search", "q2", nonce1);
  await assert.rejects(() =>
    decryptResponse(session, {
      seq: 1,
      reqDigest: digest2,
      reqNonce: nonce1,
      ciphertext: vmOut1.ciphertext,
    }),
  );

  // Cross-request splice: decrypt with different reqNonce must fail.
  const nonce2 = globalThis.crypto.getRandomValues(new Uint8Array(16));
  await assert.rejects(() =>
    decryptResponse(session, {
      seq: 1,
      reqDigest: digest1,
      reqNonce: nonce2,
      ciphertext: vmOut1.ciphertext,
    }),
  );

  // Wrong-assignment splice: decrypt under a different generation / lease must fail.
  const wrongGenSession = { ...session, generation: 3n };
  await assert.rejects(() =>
    decryptResponse(wrongGenSession, {
      seq: 1,
      reqDigest: digest1,
      reqNonce: nonce1,
      ciphertext: vmOut1.ciphertext,
    }),
  );
});

test("verifyReleaseManifest fails closed on missing signer, missing/zero expires_at_ms, and expiry", async () => {
  const authorityKP = await generateSignKeyPair();
  const vmSignKP = await generateSignKeyPair();
  const now = Date.now();

  const base = {
    vault: "client-b",
    revision: "rev-42",
    lease: "lease-b-1",
    generation: 1,
    bundle_digest: "sha256:approved-bundle-b",
    vm_sign_pub: bytesToBase64(vmSignKP.rawPub),
    issued_at_ms: now - 1000,
    expires_at_ms: now + 60_000,
  };

  const valid = await signManifest(authorityKP.privateKey, base);

  // Missing / falsy manifestSignerPub must throw.
  await assert.rejects(
    () => verifyReleaseManifest(valid, null, { nowMS: now }),
    /manifestSignerPub is required/,
  );
  await assert.rejects(
    () => verifyReleaseManifest(valid, undefined, { nowMS: now }),
    /manifestSignerPub is required/,
  );

  // Missing expires_at_ms must throw.
  const noExpiry = await signManifest(authorityKP.privateKey, {
    vault: base.vault,
    revision: base.revision,
    lease: base.lease,
    generation: base.generation,
    bundle_digest: base.bundle_digest,
    vm_sign_pub: base.vm_sign_pub,
    issued_at_ms: base.issued_at_ms,
  });

  await assert.rejects(
    () => verifyReleaseManifest(noExpiry, authorityKP.rawPub, { nowMS: now }),
    /release manifest requires positive expires_at_ms/,
  );

  // Zero expires_at_ms must throw.
  const zeroExpiry = await signManifest(authorityKP.privateKey, {
    ...base,
    expires_at_ms: 0,
  });

  await assert.rejects(
    () => verifyReleaseManifest(zeroExpiry, authorityKP.rawPub, { nowMS: now }),
    /release manifest requires positive expires_at_ms/,
  );

  // Expired manifest must throw with default Date.now() AND with explicit nowMS.
  const expired = await signManifest(authorityKP.privateKey, {
    ...base,
    issued_at_ms: now - 60_000,
    expires_at_ms: now - 1000,
  });

  await assert.rejects(
    () => verifyReleaseManifest(expired, authorityKP.rawPub),
    /release manifest has expired/,
  );
  await assert.rejects(
    () => verifyReleaseManifest(valid, authorityKP.rawPub, { nowMS: now + 120_000 }),
    /release manifest has expired/,
  );

  // Valid future manifest succeeds with default Date.now().
  const normalized = await verifyReleaseManifest(valid, authorityKP.rawPub);
  assert.equal(normalized.vault, "client-b");
});

test("computeRequestDigest salts queries with reqNonce so identical queries are unlinkable", async () => {
  const nonceA = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const nonceB = globalThis.crypto.getRandomValues(new Uint8Array(16));

  const dA = await computeRequestDigest("search", "board-meeting-notes", nonceA);
  const dB = await computeRequestDigest("search", "board-meeting-notes", nonceB);

  assert.notEqual(bytesToHex(dA), bytesToHex(dB));

  // Uint8Array and canonical base64 representations of the same nonce match identically.
  const dAB64 = await computeRequestDigest("search", "board-meeting-notes", bytesToBase64(nonceA));

  assert.equal(bytesToHex(dAB64), bytesToHex(dA));

  // Missing, hex-encoded, or wrong-size reqNonce must throw (single string encoding: base64).
  await assert.rejects(() => computeRequestDigest("search", "board-meeting-notes"));
  await assert.rejects(() =>
    computeRequestDigest("search", "board-meeting-notes", bytesToHex(nonceA)),
  );
  await assert.rejects(() =>
    computeRequestDigest("search", "board-meeting-notes", new Uint8Array(8)),
  );
});

test("encryptRequest rejects reusing a request sequence to prevent AES-GCM nonce reuse", async () => {
  const vmSignKP = await generateSignKeyPair();
  const authorityKP = await generateSignKeyPair();
  const now = Date.now();

  const manifest = await signManifest(authorityKP.privateKey, {
    vault: "client-nonce",
    revision: "rev-1",
    lease: "lease-nonce-1",
    generation: 1,
    bundle_digest: "sha256:bundle-nonce",
    vm_sign_pub: bytesToBase64(vmSignKP.rawPub),
    issued_at_ms: now - 1000,
    expires_at_ms: now + 60_000,
  });

  const init = await createHandshakeInit();

  const { response } = await simulateVMHandshake({
    vmSignKP,
    vault: manifest.vault,
    revision: manifest.revision,
    lease: manifest.lease,
    generation: manifest.generation,
    bundleDigest: manifest.bundle_digest,
    initReq: init.request,
  });

  const session = await verifyHandshakeAndEstablishSession({
    expectedManifest: manifest,
    manifestSignerPub: authorityKP.rawPub,
    browserNonce: init.browserNonce,
    browserECDHKeyPair: init.browserECDHKeyPair,
    e2eSessionID: init.e2eSessionID,
    handshakeResponse: response,
    nowMS: now,
  });

  const permit = { sig: "test-permit" };
  const first = await encryptRequest(session, { seq: 1, permit, value: "query-a" });
  assert.equal(first.seq, 1);

  // Re-encrypting the same seq (number, bigint, or shallow-cloned session) MUST throw!
  await assert.rejects(
    () => encryptRequest(session, { seq: 1, permit, value: "query-b" }),
    /request sequence already used/,
  );
  await assert.rejects(
    () => encryptRequest(session, { seq: 1n, permit, value: "query-c" }),
    /request sequence already used/,
  );
  await assert.rejects(
    () => encryptRequest({ ...session }, { seq: 1, permit, value: "query-d" }),
    /request sequence already used/,
  );

  // Fresh sequence numbers continue to work cleanly.
  const second = await encryptRequest(session, { seq: 2, permit, value: "query-b" });
  assert.equal(second.seq, 2);
});

test("S16: build-time verifier key validator rejects off-curve P-256 points (0x04 + zeros)", async () => {
  const offCurve = Buffer.concat([Buffer.from([0x04]), Buffer.alloc(64, 0)]).toString("base64");
  await assert.rejects(() => validateVerifierPubKey(offCurve), /valid P-256 curve point/);

  const validKP = await generateSignKeyPair();
  const res = await validateVerifierPubKey(bytesToBase64(validKP.rawPub));
  assert.equal(res.raw.length, 65);
  assert.match(res.sha256, /^[0-9a-f]{64}$/);
});
