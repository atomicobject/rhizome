import { isFiniteNumber, isPlainObject, isString } from "../src/api/parse";
import { apiJSON, Failure, stableHandle, vaultPath, type Note } from "./api";
import type { Entry, Page } from "./Browse";
import {
  base64ToBytes,
  bytesToBase64,
  computeRequestDigest,
  createHandshakeInit,
  decryptResponse,
  encryptRequest,
  verifyHandshakeAndEstablishSession,
  type DecryptedReply,
  type E2ESession,
  type HandshakeResponse,
  type InnerPermit,
  type OuterPermit,
  type ReleaseManifest,
} from "./e2e.mjs";

declare const __RHIZOME_VERIFIER_PUBKEY__: string;

declare const __RHIZOME_REQUIRE_VERIFIER_PUBKEY__: boolean;

type CachedSession = {
  key: string;
  session: E2ESession;
  nextSeq: number;
};

const sessions = new Map<string, CachedSession>();

const pendingHandshakes = new Map<string, Promise<CachedSession>>();

const utf8Decoder = new TextDecoder("utf-8", { fatal: true });

let staticBundleDigestPromise: Promise<string> | null = null;

function pinnedVerifierPubKey(fallback?: string): string {
  const compiled = __RHIZOME_VERIFIER_PUBKEY__.trim();

  if (compiled) return compiled;

  if (__RHIZOME_REQUIRE_VERIFIER_PUBKEY__) throw new Failure(403);

  if (fallback && fallback.trim()) return fallback.trim();

  throw new Failure(403);
}

async function loadStaticBundleDigest(signal?: AbortSignal): Promise<string> {
  if (!staticBundleDigestPromise) {
    staticBundleDigestPromise = (async () => {
      const resp = await fetch("/bundle-manifest.json", {
        method: "GET",
        cache: "no-store",
        credentials: "omit",
        mode: "same-origin",
        redirect: "error",
        signal,
      });

      if (!resp.ok) throw new Failure(403);

      const parsed: unknown = await resp.json();

      if (
        !isPlainObject(parsed) ||
        !isString(parsed.bundle_digest) ||
        !/^sha256:[0-9a-f]{64}$/.test(parsed.bundle_digest)
      ) {
        throw new Failure(403);
      }

      return parsed.bundle_digest;
    })().catch((err) => {
      staticBundleDigestPromise = null;

      throw err;
    });
  }

  return staticBundleDigestPromise;
}

export function clearE2ESession(vaultId?: string): void {
  if (vaultId) {
    sessions.delete(vaultId);
    pendingHandshakes.delete(vaultId);
  } else {
    sessions.clear();
    pendingHandshakes.clear();
  }
}

async function ensureSession(
  vaultId: string,
  manifest: ReleaseManifest,
  verifierFallback: string | undefined,
  signal?: AbortSignal,
): Promise<CachedSession> {
  const cacheKey = `${manifest.vault}|${manifest.revision}|${manifest.lease}|${manifest.generation}`;
  const existing = sessions.get(vaultId);

  if (existing && existing.key === cacheKey) return existing;

  const inflight = pendingHandshakes.get(vaultId);

  if (inflight) {
    const settled = await inflight;

    if (settled.key === cacheKey) return settled;
  }

  const establish = (async (): Promise<CachedSession> => {
    const manifestSignerPub = pinnedVerifierPubKey(verifierFallback);
    const deployedDigest = await loadStaticBundleDigest(signal);

    if (manifest.bundle_digest !== deployedDigest) throw new Failure(403);

    const init = await createHandshakeInit();

    const permitResp = await apiJSON<{ outerPermit: OuterPermit }>(
      vaultPath(vaultId) + "/permit",
      {
        generation: manifest.generation,
        e2eSessionId: init.e2eSessionID,
        op: "handshake",
        seq: 0,
      },
      signal,
    );

    const hsResp = await apiJSON<HandshakeResponse>(
      vaultPath(vaultId) + "/e2e/handshake",
      {
        outerPermit: permitResp.outerPermit,
        e2eSessionId: init.e2eSessionID,
        browserNonce: init.request.browser_nonce,
        browserEcdhPub: init.request.browser_ecdh_pub,
      },
      signal,
      "omit",
    );

    const session = await verifyHandshakeAndEstablishSession({
      expectedManifest: manifest,
      manifestSignerPub,
      browserNonce: init.browserNonce,
      browserECDHKeyPair: init.browserECDHKeyPair,
      browserECDHPub: init.browserECDHPub,
      e2eSessionID: init.e2eSessionID,
      handshakeResponse: hsResp,
    });

    const entry: CachedSession = { key: cacheKey, session, nextSeq: 1 };

    sessions.set(vaultId, entry);

    return entry;
  })();

  pendingHandshakes.set(vaultId, establish);

  try {
    return await establish;
  } finally {
    if (pendingHandshakes.get(vaultId) === establish) pendingHandshakes.delete(vaultId);
  }
}

async function runE2EOp(
  vaultId: string,
  manifest: ReleaseManifest,
  verifierFallback: string | undefined,
  action: "browse" | "search" | "read",
  value: string,
  signal?: AbortSignal,
): Promise<DecryptedReply> {
  let entry: CachedSession;

  try {
    entry = await ensureSession(vaultId, manifest, verifierFallback, signal);
  } catch (err) {
    clearE2ESession(vaultId);

    if (err instanceof Failure) throw err;

    throw new Failure(403);
  }

  const seq = entry.nextSeq++;
  const reqNonce = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const reqDigest = await computeRequestDigest(action, value, reqNonce);
  const reqDigestB64 = bytesToBase64(reqDigest);
  const reqNonceB64 = bytesToBase64(reqNonce);

  try {
    const permits = await apiJSON<{
      outerPermit: OuterPermit;
      innerPermit: InnerPermit;
    }>(
      vaultPath(vaultId) + "/permit",
      {
        generation: manifest.generation,
        e2eSessionId: entry.session.e2eSessionID,
        op: action,
        seq,
        requestDigest: reqDigestB64,
        requestNonce: reqNonceB64,
      },
      signal,
    );

    const sealedReq = await encryptRequest(entry.session, {
      seq,
      permit: permits.innerPermit,
      value,
      sealResponse: true,
    });

    const relayResp = await apiJSON<{
      ciphertext: string;
      wrapped_key: string;
    }>(
      vaultPath(vaultId) + "/e2e/request",
      {
        outerPermit: permits.outerPermit,
        e2eSessionId: entry.session.e2eSessionID,
        seq,
        ciphertext: sealedReq.ciphertext,
      },
      signal,
      "omit",
    );

    const delivered = await apiJSON<{ wrappedKey: string }>(
      vaultPath(vaultId) + "/deliver",
      {
        permitId: permits.outerPermit.permit_id,
        generation: manifest.generation,
        e2eSessionId: entry.session.e2eSessionID,
        seq,
        requestDigest: reqDigestB64,
        requestNonce: reqNonceB64,
        wrappedKey: relayResp.wrapped_key,
      },
      signal,
    );

    const reply = await decryptResponse(entry.session, {
      seq,
      reqDigest,
      reqNonce,
      ciphertext: relayResp.ciphertext,
      wrappedKey: delivered.wrappedKey,
    });

    if (reply.ok === false) {
      if (reply.code === "stale_handle") throw new Failure(404);

      throw new Failure(409);
    }

    return reply;
  } catch (err) {
    if (err instanceof Failure) {
      if (err.status === 401 || err.status === 403 || err.status === 409) {
        clearE2ESession(vaultId);
      }

      throw err;
    }

    clearE2ESession(vaultId);

    throw new Failure(403);
  }
}

function parseBrowsePage(raw: string): Page {
  const parsed: unknown = JSON.parse(raw);

  if (!isPlainObject(parsed) || !Array.isArray(parsed.results) || !isFiniteNumber(parsed.next)) {
    throw new Failure(503);
  }

  const results: Entry[] = [];

  for (const item of parsed.results) {
    if (
      !isPlainObject(item) ||
      !isString(item.handle) ||
      !isString(item.path) ||
      !isString(item.title) ||
      !isString(item.collection)
    ) {
      throw new Failure(503);
    }

    const links = Array.isArray(item.links) ? item.links.filter(isString) : [];
    const aliases = Array.isArray(item.aliases) ? item.aliases.filter(isString) : undefined;

    results.push({
      handle: item.handle,
      path: item.path,
      title: item.title,
      collection: item.collection,
      links,
      aliases,
    });
  }

  return { results, next: parsed.next };
}

export async function e2eBrowse(
  vaultId: string,
  manifest: ReleaseManifest,
  verifierFallback: string | undefined,
  offset: number,
  signal?: AbortSignal,
): Promise<Page & { generation: number }> {
  const reply = await runE2EOp(
    vaultId,
    manifest,
    verifierFallback,
    "browse",
    String(offset),
    signal,
  );

  const pageRaw = utf8Decoder.decode(base64ToBytes(reply.body ?? ""));
  const page = parseBrowsePage(pageRaw);

  return { generation: manifest.generation, results: page.results, next: page.next };
}

export async function e2eSearch(
  vaultId: string,
  manifest: ReleaseManifest,
  verifierFallback: string | undefined,
  query: string,
  signal?: AbortSignal,
): Promise<{ generation: number; results: Note[] }> {
  const reply = await runE2EOp(vaultId, manifest, verifierFallback, "search", query, signal);
  const ids = Array.isArray(reply.ids) ? reply.ids.filter(isString) : [];

  return {
    generation: manifest.generation,
    results: ids.map((raw) => ({ handle: stableHandle(raw), path: "" })),
  };
}

export async function e2eRead(
  vaultId: string,
  manifest: ReleaseManifest,
  verifierFallback: string | undefined,
  handle: string,
  signal?: AbortSignal,
): Promise<{ generation: number; content: string; path?: string }> {
  const reply = await runE2EOp(vaultId, manifest, verifierFallback, "read", handle, signal);
  const content = utf8Decoder.decode(base64ToBytes(reply.body ?? ""));

  return { generation: manifest.generation, content };
}
