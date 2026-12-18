export type ReleaseManifest = {
  vault: string;
  revision: string;
  lease: string;
  generation: number;
  bundle_digest: string;
  vm_sign_pub: string;
  issued_at_ms: number;
  expires_at_ms: number;
  signature: string;
};

export type OuterPermit = {
  permit_id: string;
  vault: string;
  revision: string;
  lease: string;
  generation: number;
  e2e_session_id: string;
  op: string;
  seq: number;
  issued_at_ms: number;
  expires_at_ms: number;
  signature: string;
};

export type InnerPermit = {
  vault: string;
  revision: string;
  lease: string;
  generation: number;
  viewer: string;
  e2e_session_id: string;
  operation: string;
  request_digest: string;
  seq: number;
  request_nonce: string;
  issued_at_ms: number;
  expires_at_ms: number;
  signature: string;
};

export type HandshakeResponse = {
  ok: boolean;
  lease: string;
  session_id?: string;
  e2e_session_id: string;
  vm_nonce: string;
  vm_ecdh_pub: string;
  vm_sign_pub: string;
  bundle_digest: string;
  signature: string;
};

export type DecryptedReply = {
  ok?: boolean;
  code?: string;
  revision?: string;
  body?: string;
  ids?: string[];
  query_ms?: number;
};

export type HandshakeInit = {
  e2eSessionID: string;
  browserNonce: Uint8Array;
  browserECDHKeyPair: CryptoKeyPair;
  browserECDHPub: Uint8Array;
  request: {
    e2e_session_id: string;
    browser_nonce: string;
    browser_ecdh_pub: string;
  };
};

export type E2ESession = {
  vault: string;
  revision: string;
  lease: string;
  generation: bigint;
  bundleDigest: string;
  e2eSessionID: string;
  b2gKey: CryptoKey;
  b2gIV: Uint8Array;
  g2bKey: CryptoKey;
  g2bIV: Uint8Array;
  transcriptHash: Uint8Array;
};

export function bytesToBase64(bytes: Uint8Array): string;
export function base64ToBytes(b64: string, expectedLength?: number | null): Uint8Array;
export function computeRequestDigest(
  operation: string,
  value: string,
  reqNonce: Uint8Array,
): Promise<Uint8Array>;
export function createHandshakeInit(opts?: {
  e2eSessionID?: string | null;
  browserNonce?: Uint8Array | null;
}): Promise<HandshakeInit>;
export function verifyHandshakeAndEstablishSession(opts: {
  expectedManifest: ReleaseManifest;
  manifestSignerPub: string | Uint8Array | CryptoKey;
  browserNonce: Uint8Array;
  browserECDHKeyPair: CryptoKeyPair;
  browserECDHPub: Uint8Array;
  e2eSessionID: string;
  handshakeResponse: HandshakeResponse;
  nowMS?: number;
}): Promise<E2ESession>;
export function encryptRequest(
  session: E2ESession,
  opts: {
    seq: number;
    permit: InnerPermit;
    value: string;
    sealResponse?: boolean;
  },
): Promise<{
  e2e_session_id: string;
  seq: number;
  ciphertext: string;
}>;
export function decryptResponse(
  session: E2ESession,
  opts: {
    seq: number;
    reqDigest: Uint8Array;
    reqNonce: Uint8Array;
    ciphertext: string;
    wrappedKey?: string | null;
    wrapped_key?: string | null;
  },
): Promise<DecryptedReply>;
