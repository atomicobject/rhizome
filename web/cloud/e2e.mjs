// Browser/Node WebCrypto end-to-end encryption client for Rhizome Cloud confidential VMs.
// Uses only standard WebCrypto (`globalThis.crypto.subtle`) with zero external dependencies.

export const E2E_HANDSHAKE_DOMAIN = "rhizome-e2e-handshake-v1";

export const E2E_VM_IDENTITY_DOMAIN = "rhizome-e2e-vm-identity-v1";

export const E2E_B2G_DOMAIN = "rhizome-e2e-b2g-key-v1";

export const E2E_B2G_IV_DOMAIN = "rhizome-e2e-b2g-iv-v1";

export const E2E_G2B_DOMAIN = "rhizome-e2e-g2b-key-v1";

export const E2E_G2B_IV_DOMAIN = "rhizome-e2e-g2b-iv-v1";

export const E2E_REQ_AAD_DOMAIN = "rhizome-e2e-req-aad-v1";

export const E2E_RESP_AAD_DOMAIN = "rhizome-e2e-resp-aad-v1";

export const E2E_RESP_WRAP_AAD_DOMAIN = "rhizome-e2e-resp-key-aad-v1";

export const E2E_PERMIT_DOMAIN = "rhizome-e2e-permit-v1";

export const E2E_REQ_DIGEST_DOMAIN = "rhizome-e2e-req-digest-v1";

export const E2E_MANIFEST_DOMAIN = "rhizome-e2e-manifest-v1";

export const DIR_B2G = 0x01;

export const DIR_G2B = 0x02;

export const DIR_G2B_KEY = 0x03;

const P256_RAW_PUBKEY_BYTES = 65;

const P256_RAW_SIG_BYTES = 64;

const NONCE_BYTES = 32;

const REQ_NONCE_BYTES = 16;

const textEncoder = new TextEncoder();

const textDecoder = new TextDecoder("utf-8", { fatal: true });

/* oxlint-disable anti-slop/no-runtime-typeof -- Plain ESM (.mjs) cannot declare TS type-predicate return types; these boundary guards centralize input validation. */
function isString(value) {
  return typeof value === "string";
}

function isObject(value) {
  return value !== null && typeof value === "object";
}

function isNumber(value) {
  return typeof value === "number";
}

function isBigInt(value) {
  return typeof value === "bigint";
}
/* oxlint-enable anti-slop/no-runtime-typeof */

function getSubtle() {
  const subtle = globalThis.crypto?.subtle;

  if (!subtle) {
    throw new Error("WebCrypto crypto.subtle is unavailable");
  }

  return subtle;
}

export function utf8Bytes(str) {
  if (!isString(str)) {
    throw new TypeError("expected string");
  }

  return textEncoder.encode(str);
}

export function bytesToBase64(bytes) {
  const u8 = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);

  if (typeof Buffer !== "undefined") {
    return Buffer.from(u8.buffer, u8.byteOffset, u8.byteLength).toString("base64");
  }

  let binary = "";
  const chunkSize = 0x8000;

  for (let i = 0; i < u8.length; i += chunkSize) {
    binary += String.fromCharCode(...u8.subarray(i, i + chunkSize));
  }

  return btoa(binary);
}

export function base64ToBytes(b64, expectedLength = null) {
  if (!isString(b64) || b64.length === 0 || /[^A-Za-z0-9+/=]/.test(b64)) {
    throw new Error("invalid base64 encoding");
  }

  if (b64.length % 4 !== 0) {
    throw new Error("invalid base64 padding");
  }

  let u8;

  if (typeof Buffer !== "undefined") {
    u8 = new Uint8Array(Buffer.from(b64, "base64"));
  } else {
    const binary = atob(b64);
    u8 = new Uint8Array(binary.length);

    for (let i = 0; i < binary.length; i++) {
      u8[i] = binary.charCodeAt(i);
    }
  }

  // Reject non-canonical base64 strings.
  if (bytesToBase64(u8) !== b64) {
    throw new Error("non-canonical base64 encoding");
  }

  if (expectedLength !== null && u8.length !== expectedLength) {
    throw new Error(`expected ${expectedLength} bytes, got ${u8.length}`);
  }

  return u8;
}

export function bytesToHex(bytes) {
  const u8 = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let out = "";

  for (let i = 0; i < u8.length; i++) {
    out += u8[i].toString(16).padStart(2, "0");
  }

  return out;
}

export function hexToBytes(hex, expectedLength = null) {
  if (!isString(hex) || hex.length % 2 !== 0 || /[^0-9a-f]/.test(hex)) {
    throw new Error("invalid lowercase hex string");
  }

  const out = new Uint8Array(hex.length / 2);

  for (let i = 0; i < out.length; i++) {
    out[i] = parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  }

  if (expectedLength !== null && out.length !== expectedLength) {
    throw new Error(`expected ${expectedLength} hex bytes, got ${out.length}`);
  }

  return out;
}

function toBytes(input, expectedLength = null, encoding = "base64") {
  if (input instanceof Uint8Array) {
    if (expectedLength !== null && input.length !== expectedLength) {
      throw new Error(`expected ${expectedLength} bytes, got ${input.length}`);
    }

    return input;
  }

  if (input instanceof ArrayBuffer) {
    const u8 = new Uint8Array(input);

    if (expectedLength !== null && u8.length !== expectedLength) {
      throw new Error(`expected ${expectedLength} bytes, got ${u8.length}`);
    }

    return u8;
  }

  if (isString(input)) {
    return encoding === "hex"
      ? hexToBytes(input, expectedLength)
      : base64ToBytes(input, expectedLength);
  }

  throw new TypeError("expected Uint8Array, ArrayBuffer, or encoded string");
}

export function constantTimeEqual(a, b) {
  if (a.length !== b.length) {
    return false;
  }

  let diff = 0;

  for (let i = 0; i < a.length; i++) {
    diff |= a[i] ^ b[i];
  }

  return diff === 0;
}

export function concatBytes(...parts) {
  let total = 0;

  for (const p of parts) {
    total += p.length;
  }

  const out = new Uint8Array(total);
  let offset = 0;

  for (const p of parts) {
    out.set(p, offset);
    offset += p.length;
  }

  return out;
}

export function encodeLP(bytes) {
  const u8 = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  const out = new Uint8Array(4 + u8.length);
  new DataView(out.buffer).setUint32(0, u8.length, false);
  out.set(u8, 4);

  return out;
}

export function encodeLPString(str) {
  return encodeLP(utf8Bytes(str));
}

export function encodeBE64(value) {
  const big = isBigInt(value) ? value : BigInt(value);

  if (big < 0n || big > 0xffffffffffffffffn) {
    throw new RangeError("BE64 value out of range");
  }

  const out = new Uint8Array(8);
  new DataView(out.buffer).setBigUint64(0, big, false);

  return out;
}

export function deriveE2ENonce(iv, dir, seq) {
  if (!(iv instanceof Uint8Array) || iv.length !== 12) {
    throw new Error("IV must be 12 bytes");
  }

  const mask = new Uint8Array(12);
  mask[3] = dir & 0xff;
  new DataView(mask.buffer).setBigUint64(4, BigInt(seq), false);
  const out = new Uint8Array(12);

  for (let i = 0; i < 12; i++) {
    out[i] = iv[i] ^ mask[i];
  }

  return out;
}

export function buildHandshakeTranscript({
  vault,
  revision,
  lease,
  generation,
  bundleDigest,
  e2eSessionID,
  browserNonce,
  vmNonce,
  browserECDHPub,
  vmECDHPub,
  vmSignPub,
}) {
  return concatBytes(
    encodeLPString(E2E_HANDSHAKE_DOMAIN),
    encodeLPString(vault),
    encodeLPString(revision),
    encodeLPString(lease),
    encodeBE64(generation),
    encodeLPString(bundleDigest),
    encodeLPString(e2eSessionID),
    encodeLP(toBytes(browserNonce, NONCE_BYTES)),
    encodeLP(toBytes(vmNonce, NONCE_BYTES)),
    encodeLP(toBytes(browserECDHPub, P256_RAW_PUBKEY_BYTES)),
    encodeLP(toBytes(vmECDHPub, P256_RAW_PUBKEY_BYTES)),
    encodeLP(toBytes(vmSignPub, P256_RAW_PUBKEY_BYTES)),
  );
}

export async function buildAttestCommitment(assignTranscript, vmSignPub, bundleDigest) {
  const payload = concatBytes(
    encodeLPString(E2E_VM_IDENTITY_DOMAIN),
    encodeLP(toBytes(assignTranscript)),
    encodeLP(toBytes(vmSignPub, P256_RAW_PUBKEY_BYTES)),
    encodeLPString(bundleDigest),
  );

  return new Uint8Array(await getSubtle().digest("SHA-256", payload));
}

function toReqNonceBytes(reqNonce) {
  if (reqNonce === null || reqNonce === undefined) {
    throw new Error("reqNonce is required");
  }

  return toBytes(reqNonce, REQ_NONCE_BYTES);
}

export async function computeRequestDigest(operation, value, reqNonce) {
  const reqNonceBytes = toReqNonceBytes(reqNonce);

  const payload = concatBytes(
    encodeLPString(E2E_REQ_DIGEST_DOMAIN),
    encodeLPString(operation),
    encodeLPString(value),
    encodeLP(reqNonceBytes),
  );

  return new Uint8Array(await getSubtle().digest("SHA-256", payload));
}

export function buildRequestAAD({
  vault,
  revision,
  lease,
  generation,
  e2eSessionID,
  bundleDigest,
  seq,
}) {
  return concatBytes(
    encodeLPString(E2E_REQ_AAD_DOMAIN),
    encodeLPString(vault),
    encodeLPString(revision),
    encodeLPString(lease),
    encodeBE64(generation),
    encodeLPString(e2eSessionID),
    encodeLPString(bundleDigest),
    encodeBE64(seq),
  );
}

function buildResponseAADWithDomain(
  domain,
  { vault, revision, lease, generation, e2eSessionID, bundleDigest, seq, reqDigest, reqNonce },
) {
  return concatBytes(
    encodeLPString(domain),
    encodeLPString(vault),
    encodeLPString(revision),
    encodeLPString(lease),
    encodeBE64(generation),
    encodeLPString(e2eSessionID),
    encodeLPString(bundleDigest),
    encodeBE64(seq),
    encodeLP(toBytes(reqDigest, 32, "hex")),
    encodeLP(toBytes(reqNonce, REQ_NONCE_BYTES, "base64")),
  );
}

export function buildResponseAAD(params) {
  return buildResponseAADWithDomain(E2E_RESP_AAD_DOMAIN, params);
}

export function buildResponseKeyAAD(params) {
  return buildResponseAADWithDomain(E2E_RESP_WRAP_AAD_DOMAIN, params);
}

function normalizeManifest(manifest) {
  if (!isObject(manifest)) {
    throw new Error("expectedManifest is required");
  }

  const vault = manifest.vault;
  const revision = manifest.revision;
  const lease = manifest.lease;
  const generation = manifest.generation;
  const bundleDigest = manifest.bundle_digest ?? manifest.bundleDigest;
  const vmSignPubRaw = manifest.vm_sign_pub ?? manifest.vmSignPub;
  const issuedAtMS = manifest.issued_at_ms ?? manifest.issuedAtMS ?? 0;
  const expiresAtMS = manifest.expires_at_ms ?? manifest.expiresAtMS ?? 0;
  const signature = manifest.signature ?? null;

  if (
    !isString(vault) ||
    vault.length === 0 ||
    !isString(revision) ||
    revision.length === 0 ||
    !isString(lease) ||
    lease.length === 0 ||
    (!isNumber(generation) && !isBigInt(generation)) ||
    !isString(bundleDigest) ||
    bundleDigest.length === 0
  ) {
    throw new Error("expectedManifest is missing required assignment fields");
  }

  const vmSignPub = toBytes(vmSignPubRaw, P256_RAW_PUBKEY_BYTES);

  if (vmSignPub[0] !== 0x04) {
    throw new Error("expectedManifest vm_sign_pub must be uncompressed P-256");
  }

  return {
    vault,
    revision,
    lease,
    generation: BigInt(generation),
    bundleDigest,
    vmSignPub,
    issuedAtMS: BigInt(issuedAtMS),
    expiresAtMS: BigInt(expiresAtMS),
    signature,
  };
}

export function buildManifestTranscript(manifest) {
  const m = normalizeManifest(manifest);

  return concatBytes(
    encodeLPString(E2E_MANIFEST_DOMAIN),
    encodeLPString(m.vault),
    encodeLPString(m.revision),
    encodeLPString(m.lease),
    encodeBE64(m.generation),
    encodeLPString(m.bundleDigest),
    encodeLP(m.vmSignPub),
    encodeBE64(m.issuedAtMS),
    encodeBE64(m.expiresAtMS),
  );
}

async function importP256VerifyKey(rawOrKey) {
  const subtle = getSubtle();

  if (typeof CryptoKey !== "undefined" && rawOrKey instanceof CryptoKey) {
    return rawOrKey;
  }

  const raw = toBytes(rawOrKey, P256_RAW_PUBKEY_BYTES);

  if (raw[0] !== 0x04) {
    throw new Error("P-256 public key must be uncompressed (0x04 prefix)");
  }

  return subtle.importKey("raw", raw, { name: "ECDSA", namedCurve: "P-256" }, false, ["verify"]);
}

export async function verifyReleaseManifest(
  manifest,
  manifestSignerPub,
  { nowMS = Date.now() } = {},
) {
  if (!manifestSignerPub) {
    throw new Error("manifestSignerPub is required to verify release manifest");
  }

  const normalized = normalizeManifest(manifest);

  if (normalized.expiresAtMS <= 0n) {
    throw new Error("release manifest requires positive expires_at_ms");
  }

  const resolvedNowMS = nowMS ?? Date.now();

  if (BigInt(resolvedNowMS) > normalized.expiresAtMS) {
    throw new Error("release manifest has expired");
  }

  if (!normalized.signature) {
    throw new Error("release manifest is missing required signature");
  }

  const verifyKey = await importP256VerifyKey(manifestSignerPub);
  const sigBytes = toBytes(normalized.signature, P256_RAW_SIG_BYTES);
  const transcript = buildManifestTranscript(manifest);

  const ok = await getSubtle().verify(
    { name: "ECDSA", hash: "SHA-256" },
    verifyKey,
    sigBytes,
    transcript,
  );

  if (!ok) {
    throw new Error("release manifest signature verification failed");
  }

  return normalized;
}

/**
 * Generates an ephemeral browser ECDH P-256 keypair, 32-byte fresh nonce, and
 * session identifier to initiate `OpE2EHandshake`.
 */
export async function createHandshakeInit({ e2eSessionID = null, browserNonce = null } = {}) {
  const subtle = getSubtle();

  const browserECDHKeyPair = await subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, true, [
    "deriveBits",
  ]);

  const browserECDHPub = new Uint8Array(
    await subtle.exportKey("raw", browserECDHKeyPair.publicKey),
  );

  const nonceBytes = browserNonce
    ? toBytes(browserNonce, NONCE_BYTES)
    : globalThis.crypto.getRandomValues(new Uint8Array(NONCE_BYTES));

  const sessionID =
    e2eSessionID ?? `e2e-${bytesToHex(globalThis.crypto.getRandomValues(new Uint8Array(16)))}`;

  return {
    e2eSessionID: sessionID,
    browserNonce: nonceBytes,
    browserECDHKeyPair,
    browserECDHPub,
    request: {
      e2e_session_id: sessionID,
      browser_nonce: bytesToBase64(nonceBytes),
      browser_ecdh_pub: bytesToBase64(browserECDHPub),
    },
  };
}

/**
 * Verifies the VM's E2E handshake response against an independently approved
 * release manifest, checks the VM's ECDSA P-256 transcript signature, and
 * derives directional AES-256-GCM traffic keys via HKDF-SHA256.
 */
export async function verifyHandshakeAndEstablishSession({
  expectedManifest,
  manifestSignerPub,
  browserNonce,
  browserECDHKeyPair = null,
  browserECDHPub = null,
  e2eSessionID = null,
  handshakeResponse,
  nowMS = Date.now(),
}) {
  const subtle = getSubtle();
  const manifest = await verifyReleaseManifest(expectedManifest, manifestSignerPub, { nowMS });

  if (!isObject(handshakeResponse)) {
    throw new Error("handshakeResponse is required");
  }

  if (handshakeResponse.ok === false) {
    throw new Error(`VM rejected E2E handshake: ${handshakeResponse.code ?? "unknown"}`);
  }

  let keyPair = browserECDHKeyPair;

  if (!keyPair) {
    keyPair = await subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, true, ["deriveBits"]);
  }

  const browserPubBytes = browserECDHPub
    ? toBytes(browserECDHPub, P256_RAW_PUBKEY_BYTES)
    : new Uint8Array(await subtle.exportKey("raw", keyPair.publicKey));

  if (browserPubBytes[0] !== 0x04) {
    throw new Error("browserECDHPub must be uncompressed P-256");
  }

  const browserNonceBytes = toBytes(browserNonce, NONCE_BYTES);
  const respSessionID = handshakeResponse.e2e_session_id ?? handshakeResponse.e2eSessionID;
  const resolvedSessionID = e2eSessionID ?? respSessionID;

  if (!isString(resolvedSessionID) || resolvedSessionID.length === 0) {
    throw new Error("e2e_session_id is required");
  }

  if (respSessionID !== resolvedSessionID) {
    throw new Error("handshake response e2e_session_id mismatch");
  }

  const respLease = handshakeResponse.lease;

  if (respLease !== undefined && respLease !== manifest.lease) {
    throw new Error("handshake response lease does not match expected manifest");
  }

  if (handshakeResponse.vault !== undefined && handshakeResponse.vault !== manifest.vault) {
    throw new Error("handshake response vault does not match expected manifest");
  }

  if (
    handshakeResponse.revision !== undefined &&
    handshakeResponse.revision !== manifest.revision
  ) {
    throw new Error("handshake response revision does not match expected manifest");
  }

  if (
    handshakeResponse.generation !== undefined &&
    BigInt(handshakeResponse.generation) !== manifest.generation
  ) {
    throw new Error("handshake response generation does not match expected manifest");
  }

  const respBundleDigest = handshakeResponse.bundle_digest ?? handshakeResponse.bundleDigest;

  if (respBundleDigest !== manifest.bundleDigest) {
    throw new Error(
      `bundle digest mismatch: expected ${manifest.bundleDigest}, got ${respBundleDigest}`,
    );
  }

  const vmNonceBytes = toBytes(
    handshakeResponse.vm_nonce ?? handshakeResponse.vmNonce,
    NONCE_BYTES,
  );

  const vmECDHPubBytes = toBytes(
    handshakeResponse.vm_ecdh_pub ?? handshakeResponse.vmECDHPub,
    P256_RAW_PUBKEY_BYTES,
  );

  if (vmECDHPubBytes[0] !== 0x04) {
    throw new Error("vm_ecdh_pub must be uncompressed P-256");
  }

  const vmSignPubBytes = toBytes(
    handshakeResponse.vm_sign_pub ?? handshakeResponse.vmSignPub,
    P256_RAW_PUBKEY_BYTES,
  );

  if (vmSignPubBytes[0] !== 0x04) {
    throw new Error("vm_sign_pub must be uncompressed P-256");
  }

  if (!constantTimeEqual(vmSignPubBytes, manifest.vmSignPub)) {
    throw new Error("VM identity public key does not match expected manifest");
  }

  const sigBytes = toBytes(handshakeResponse.signature, P256_RAW_SIG_BYTES);

  const transcript = buildHandshakeTranscript({
    vault: manifest.vault,
    revision: manifest.revision,
    lease: manifest.lease,
    generation: manifest.generation,
    bundleDigest: manifest.bundleDigest,
    e2eSessionID: resolvedSessionID,
    browserNonce: browserNonceBytes,
    vmNonce: vmNonceBytes,
    browserECDHPub: browserPubBytes,
    vmECDHPub: vmECDHPubBytes,
    vmSignPub: vmSignPubBytes,
  });

  const vmVerifyKey = await importP256VerifyKey(vmSignPubBytes);

  const validSig = await subtle.verify(
    { name: "ECDSA", hash: "SHA-256" },
    vmVerifyKey,
    sigBytes,
    transcript,
  );

  if (!validSig) {
    throw new Error("VM handshake signature verification failed");
  }

  const vmECDHPubKey = await subtle.importKey(
    "raw",
    vmECDHPubBytes,
    { name: "ECDH", namedCurve: "P-256" },
    false,
    [],
  );

  const sharedBits = await subtle.deriveBits(
    { name: "ECDH", public: vmECDHPubKey },
    keyPair.privateKey,
    256,
  );

  const hkdfKey = await subtle.importKey("raw", sharedBits, "HKDF", false, ["deriveBits"]);
  const transcriptHash = new Uint8Array(await subtle.digest("SHA-256", transcript));

  const derive = async (domain, byteLen) =>
    new Uint8Array(
      await subtle.deriveBits(
        { name: "HKDF", hash: "SHA-256", salt: transcriptHash, info: utf8Bytes(domain) },
        hkdfKey,
        byteLen * 8,
      ),
    );

  const [b2gKeyRaw, b2gIV, g2bKeyRaw, g2bIV] = await Promise.all([
    derive(E2E_B2G_DOMAIN, 32),
    derive(E2E_B2G_IV_DOMAIN, 12),
    derive(E2E_G2B_DOMAIN, 32),
    derive(E2E_G2B_IV_DOMAIN, 12),
  ]);

  const [b2gKey, g2bKey] = await Promise.all([
    subtle.importKey("raw", b2gKeyRaw, { name: "AES-GCM" }, false, ["encrypt"]),
    subtle.importKey("raw", g2bKeyRaw, { name: "AES-GCM" }, false, ["decrypt"]),
  ]);

  b2gKeyRaw.fill(0);
  g2bKeyRaw.fill(0);

  return {
    vault: manifest.vault,
    revision: manifest.revision,
    lease: manifest.lease,
    generation: manifest.generation,
    bundleDigest: manifest.bundleDigest,
    e2eSessionID: resolvedSessionID,
    vmSignPub: vmSignPubBytes,
    b2gKey,
    b2gIV,
    g2bKey,
    g2bIV,
    transcriptHash,
  };
}

// Tracks consumed request sequence numbers per derived B2G CryptoKey so
// encryptRequest can never reuse an AES-256-GCM (key, nonce) pair across
// retries or shallow-cloned session objects.
const b2gKeyUsedSeqs = new WeakMap();

/**
 * Encrypts a browser-to-VM request payload (`{ permit, value }`) using AES-256-GCM
 * with directional B2G nonce and canonical E2ERequestAAD.
 *
 * Each `seq` is single-use per session key: retries must resend the original
 * ciphertext or allocate a fresh sequence number.
 */
export async function encryptRequest(session, { seq, permit, value, sealResponse = false }) {
  if (!session?.b2gKey || !session?.b2gIV) {
    throw new Error("invalid E2E session");
  }

  const seqBig = BigInt(seq);

  if (seqBig <= 0n) {
    throw new RangeError("seq must be positive");
  }

  if (!isObject(permit)) {
    throw new Error("permit object is required");
  }

  if (!isString(value)) {
    throw new TypeError("value must be a string");
  }

  let usedSeqs = b2gKeyUsedSeqs.get(session.b2gKey);

  if (!usedSeqs) {
    usedSeqs = new Set();
    b2gKeyUsedSeqs.set(session.b2gKey, usedSeqs);
  }

  if (usedSeqs.has(seqBig)) {
    throw new RangeError("request sequence already used for this E2E session");
  }

  usedSeqs.add(seqBig);

  const inner = sealResponse ? { permit, value, seal_response: true } : { permit, value };
  const plaintext = utf8Bytes(JSON.stringify(inner));
  const nonce = deriveE2ENonce(session.b2gIV, DIR_B2G, seqBig);

  const aad = buildRequestAAD({
    vault: session.vault,
    revision: session.revision,
    lease: session.lease,
    generation: session.generation,
    e2eSessionID: session.e2eSessionID,
    bundleDigest: session.bundleDigest,
    seq: seqBig,
  });

  const ct = new Uint8Array(
    await getSubtle().encrypt(
      { name: "AES-GCM", iv: nonce, additionalData: aad, tagLength: 128 },
      session.b2gKey,
      plaintext,
    ),
  );

  return {
    e2e_session_id: session.e2eSessionID,
    seq: isBigInt(seq) ? Number(seq) : seq,
    ciphertext: bytesToBase64(ct),
  };
}

/**
 * Decrypts and authenticates a VM-to-browser response frame, verifying
 * E2EResponseAAD (binding vault, revision, lease, generation, e2eSessionID,
 * bundleDigest, seq, reqDigest, and reqNonce). Supports both direct and
 * sealed-envelope (`wrapped_key`) delivery modes.
 */
export async function decryptResponse(
  session,
  { seq, reqDigest, reqNonce, ciphertext, wrappedKey = null, wrapped_key = null },
) {
  if (!session?.g2bKey || !session?.g2bIV) {
    throw new Error("invalid E2E session");
  }

  const subtle = getSubtle();
  const seqBig = BigInt(seq);

  if (seqBig <= 0n) {
    throw new RangeError("seq must be positive");
  }

  const ctBytes = toBytes(ciphertext);

  const aadParams = {
    vault: session.vault,
    revision: session.revision,
    lease: session.lease,
    generation: session.generation,
    e2eSessionID: session.e2eSessionID,
    bundleDigest: session.bundleDigest,
    seq: seqBig,
    reqDigest,
    reqNonce,
  };

  const respAAD = buildResponseAAD(aadParams);

  let bodyKey = session.g2bKey;
  const rawWrapped = wrappedKey ?? wrapped_key;

  if (rawWrapped !== null && rawWrapped !== undefined && rawWrapped !== "") {
    const wrappedBytes = toBytes(rawWrapped);
    const keyNonce = deriveE2ENonce(session.g2bIV, DIR_G2B_KEY, seqBig);
    const keyAAD = buildResponseKeyAAD(aadParams);

    const dekBuf = await subtle.decrypt(
      { name: "AES-GCM", iv: keyNonce, additionalData: keyAAD, tagLength: 128 },
      session.g2bKey,
      wrappedBytes,
    );

    const dekBytes = new Uint8Array(dekBuf);

    if (dekBytes.length !== 32) {
      throw new Error("unwrapped response DEK has invalid length");
    }

    bodyKey = await subtle.importKey("raw", dekBytes, { name: "AES-GCM" }, false, ["decrypt"]);
    dekBytes.fill(0);
  }

  const bodyNonce = deriveE2ENonce(session.g2bIV, DIR_G2B, seqBig);

  const plainBuf = await subtle.decrypt(
    { name: "AES-GCM", iv: bodyNonce, additionalData: respAAD, tagLength: 128 },
    bodyKey,
    ctBytes,
  );

  return JSON.parse(textDecoder.decode(new Uint8Array(plainBuf)));
}
