import assert from "node:assert/strict";
import { webcrypto } from "node:crypto";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";
import { chromium, expect } from "@playwright/test";
import {
  base64ToBytes,
  buildHandshakeTranscript,
  buildManifestTranscript,
  buildRequestAAD,
  buildResponseAAD,
  buildResponseKeyAAD,
  bytesToBase64,
  computeRequestDigest,
  deriveE2ENonce,
  DIR_B2G,
  DIR_G2B,
  DIR_G2B_KEY,
  E2E_B2G_DOMAIN,
  E2E_B2G_IV_DOMAIN,
  E2E_G2B_DOMAIN,
  E2E_G2B_IV_DOMAIN,
  utf8Bytes,
} from "./e2e.mjs";

const subtle = webcrypto.subtle;

const origin = "https://d123456.cloudfront.net";

const vault = { id: "v1", name: "Confidential KB", path: "ao/kb", branch: "main", chat: false };

const noteHandle = "s_" + "a".repeat(32);

const noteBody = "# Top Secret Architecture\n\nSentinel-E2E-Browser-Proof-987654.\n";

async function deriveHKDF(sharedBits, salt, info, lenBytes) {
  const baseKey = await subtle.importKey("raw", sharedBits, "HKDF", false, ["deriveBits"]);

  const bits = await subtle.deriveBits(
    { name: "HKDF", hash: "SHA-256", salt, info: utf8Bytes(info) },
    baseKey,
    lenBytes * 8,
  );

  return new Uint8Array(bits);
}

test("Chromium loads dist bundle and reads note end-to-end encrypted through untrusted router + DeliveryGate", async (t) => {
  const bundleManifest = JSON.parse(
    await readFile(join(import.meta.dirname, "dist", "bundle-manifest.json"), "utf8"),
  );

  assert.match(bundleManifest.bundle_digest, /^sha256:[0-9a-f]{64}$/);

  const manifestKeyPair = await subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, [
    "sign",
    "verify",
  ]);

  const manifestPubRaw = new Uint8Array(await subtle.exportKey("raw", manifestKeyPair.publicKey));

  const vmSignKeyPair = await subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, [
    "sign",
    "verify",
  ]);

  const vmSignPubRaw = new Uint8Array(await subtle.exportKey("raw", vmSignKeyPair.publicKey));

  const lease = "lease-chromium-1";
  const revision = "rev-chromium-1";
  const generation = 1;
  const nowMS = Date.now();

  const unsignedManifest = {
    vault: vault.id,
    revision,
    lease,
    generation,
    bundle_digest: bundleManifest.bundle_digest,
    vm_sign_pub: bytesToBase64(vmSignPubRaw),
    issued_at_ms: nowMS - 1000,
    expires_at_ms: nowMS + 300_000,
  };

  const manifestSig = new Uint8Array(
    await subtle.sign(
      { name: "ECDSA", hash: "SHA-256" },
      manifestKeyPair.privateKey,
      buildManifestTranscript(unsignedManifest),
    ),
  );

  const signedManifest = { ...unsignedManifest, signature: bytesToBase64(manifestSig) };

  const vmSessions = new Map();
  const pendingSealedKeys = new Map();
  const routerObserved = [];
  let deliverCalls = 0;

  const browser = await chromium.launch();
  t.after(() => browser.close());
  const context = await browser.newContext({ viewport: { width: 1200, height: 800 } });

  await context.addCookies([
    {
      name: "__Host-rzm-cloud",
      value: "secret-policy-session-cookie",
      url: origin,
      httpOnly: true,
      secure: true,
      sameSite: "Lax",
    },
  ]);

  const page = await context.newPage();
  page.setDefaultTimeout(5000);

  const pageErrors = [];
  page.on("pageerror", (err) => pageErrors.push(err.message));

  await page.route("**/*", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;

    if (path === "/" || path === "/bundle-manifest.json" || path.startsWith("/assets/")) {
      return route.fulfill({
        path: join(import.meta.dirname, "dist", path === "/" ? "index.html" : path),
      });
    }

    if (path === "/api/me") {
      return route.fulfill({
        json: {
          email: "drew@atomicobject.com",
          login: "dcolthorp",
          linked: true,
          chatAvailable: false,
          e2e: true,
          bundleDigest: bundleManifest.bundle_digest,
          releaseVerifierPubKey: bytesToBase64(manifestPubRaw),
        },
      });
    }

    if (path === "/api/vaults") {
      return route.fulfill({ json: { vaults: [vault] } });
    }

    if (path === `/api/vaults/${vault.id}/status`) {
      return route.fulfill({
        json: { ready: true, generation, revision, manifest: signedManifest },
      });
    }

    if (path === `/api/vaults/${vault.id}/permit`) {
      const body = req.postDataJSON();
      const permitId = `permit-${body.op}-${body.seq}`;

      return route.fulfill({
        json: {
          outerPermit: { permit_id: permitId, op: body.op, seq: body.seq, vault: vault.id },
          innerPermit: {
            vault: vault.id,
            revision,
            lease,
            generation,
            viewer: "drew",
            e2e_session_id: body.e2eSessionId,
            operation: body.op,
            seq: body.seq,
            request_digest: body.requestDigest ?? "",
            request_nonce: body.requestNonce ?? "",
            issued_at_ms: nowMS,
            expires_at_ms: nowMS + 30_000,
            signature: "c2ln",
          },
        },
      });
    }

    if (path === `/api/vaults/${vault.id}/e2e/handshake`) {
      assert.equal(
        req.headers()["cookie"],
        undefined,
        "untrusted router handshake must never receive policy session cookie",
      );

      const body = req.postDataJSON();

      const vmECDH = await subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, true, [
        "deriveBits",
      ]);

      const vmECDHPubRaw = new Uint8Array(await subtle.exportKey("raw", vmECDH.publicKey));
      const vmNonce = webcrypto.getRandomValues(new Uint8Array(32));
      const browserECDHPubRaw = base64ToBytes(body.browserEcdhPub, 65);
      const browserNonce = base64ToBytes(body.browserNonce, 32);

      const transcript = buildHandshakeTranscript({
        vault: vault.id,
        revision,
        lease,
        generation: BigInt(generation),
        bundleDigest: bundleManifest.bundle_digest,
        e2eSessionID: body.e2eSessionId,
        browserNonce,
        vmNonce,
        browserECDHPub: browserECDHPubRaw,
        vmECDHPub: vmECDHPubRaw,
        vmSignPub: vmSignPubRaw,
      });

      const sig = new Uint8Array(
        await subtle.sign({ name: "ECDSA", hash: "SHA-256" }, vmSignKeyPair.privateKey, transcript),
      );

      const browserPubKey = await subtle.importKey(
        "raw",
        browserECDHPubRaw,
        { name: "ECDH", namedCurve: "P-256" },
        false,
        [],
      );

      const shared = await subtle.deriveBits(
        { name: "ECDH", public: browserPubKey },
        vmECDH.privateKey,
        256,
      );

      const salt = new Uint8Array(await subtle.digest("SHA-256", transcript));

      const [b2gKeyRaw, b2gIV, g2bKeyRaw, g2bIV] = await Promise.all([
        deriveHKDF(shared, salt, E2E_B2G_DOMAIN, 32),
        deriveHKDF(shared, salt, E2E_B2G_IV_DOMAIN, 12),
        deriveHKDF(shared, salt, E2E_G2B_DOMAIN, 32),
        deriveHKDF(shared, salt, E2E_G2B_IV_DOMAIN, 12),
      ]);

      vmSessions.set(body.e2eSessionId, {
        b2gKey: await subtle.importKey("raw", b2gKeyRaw, "AES-GCM", false, ["decrypt"]),
        b2gIV,
        g2bKey: await subtle.importKey("raw", g2bKeyRaw, "AES-GCM", false, ["encrypt"]),
        g2bIV,
      });

      return route.fulfill({
        json: {
          ok: true,
          lease,
          session_id: "sess-1",
          e2e_session_id: body.e2eSessionId,
          vm_nonce: bytesToBase64(vmNonce),
          vm_ecdh_pub: bytesToBase64(vmECDHPubRaw),
          vm_sign_pub: bytesToBase64(vmSignPubRaw),
          bundle_digest: bundleManifest.bundle_digest,
          signature: bytesToBase64(sig),
        },
      });
    }

    if (path === `/api/vaults/${vault.id}/e2e/request`) {
      assert.equal(
        req.headers()["cookie"],
        undefined,
        "untrusted router relay must never receive policy session cookie",
      );

      const body = req.postDataJSON();
      routerObserved.push(body.ciphertext);

      const sess = vmSessions.get(body.e2eSessionId);
      assert.ok(sess, "missing VM E2E session");
      const seqBig = BigInt(body.seq);

      const reqAAD = buildRequestAAD({
        vault: vault.id,
        revision,
        lease,
        generation: BigInt(generation),
        e2eSessionID: body.e2eSessionId,
        bundleDigest: bundleManifest.bundle_digest,
        seq: seqBig,
      });

      const plainBuf = await subtle.decrypt(
        {
          name: "AES-GCM",
          iv: deriveE2ENonce(sess.b2gIV, DIR_B2G, seqBig),
          additionalData: reqAAD,
          tagLength: 128,
        },
        sess.b2gKey,
        base64ToBytes(body.ciphertext),
      );

      const inner = JSON.parse(new TextDecoder().decode(new Uint8Array(plainBuf)));
      assert.equal(inner.seal_response, true, "browser must request sealed responses");

      const op = inner.permit.operation;
      const reqNonce = base64ToBytes(inner.permit.request_nonce, 16);
      const reqDigest = await computeRequestDigest(op, inner.value, reqNonce);
      assert.equal(bytesToBase64(reqDigest), inner.permit.request_digest);

      let replyPayload;

      if (op === "browse") {
        const pageBytes = utf8Bytes(
          JSON.stringify({
            results: [
              {
                handle: noteHandle,
                path: "notes/secret.md",
                title: "Top Secret Architecture",
                collection: "Notes",
                links: [],
              },
            ],
            next: 0,
          }),
        );

        replyPayload = { ok: true, revision, body: bytesToBase64(pageBytes), query_ms: 0.2 };
      } else if (op === "read") {
        assert.equal(inner.value, noteHandle);
        replyPayload = {
          ok: true,
          revision,
          body: bytesToBase64(utf8Bytes(noteBody)),
          query_ms: 0.2,
        };
      } else {
        // Return a real per-open n_<32hex>_<32hex> handle matching snapshot.Reader.Search.
        const perOpenHandle = "n_" + "b".repeat(32) + "_" + "a".repeat(32);

        replyPayload = { ok: true, revision, ids: [perOpenHandle], query_ms: 0.2 };
      }

      const respDEKRaw = webcrypto.getRandomValues(new Uint8Array(32));
      const respDEK = await subtle.importKey("raw", respDEKRaw, "AES-GCM", false, ["encrypt"]);

      const aadParams = {
        vault: vault.id,
        revision,
        lease,
        generation: BigInt(generation),
        e2eSessionID: body.e2eSessionId,
        bundleDigest: bundleManifest.bundle_digest,
        seq: seqBig,
        reqDigest,
        reqNonce,
      };

      const respCT = new Uint8Array(
        await subtle.encrypt(
          {
            name: "AES-GCM",
            iv: deriveE2ENonce(sess.g2bIV, DIR_G2B, seqBig),
            additionalData: buildResponseAAD(aadParams),
            tagLength: 128,
          },
          respDEK,
          utf8Bytes(JSON.stringify(replyPayload)),
        ),
      );

      const browserWrappedKey = new Uint8Array(
        await subtle.encrypt(
          {
            name: "AES-GCM",
            iv: deriveE2ENonce(sess.g2bIV, DIR_G2B_KEY, seqBig),
            additionalData: buildResponseKeyAAD(aadParams),
            tagLength: 128,
          },
          sess.g2bKey,
          respDEKRaw,
        ),
      );

      // Simulate outer DeliveryGate seal: router only receives opaque token until /deliver runs.
      const gateToken = `gate-sealed-${body.outerPermit.permit_id}`;
      pendingSealedKeys.set(gateToken, bytesToBase64(browserWrappedKey));
      routerObserved.push(bytesToBase64(respCT));

      return route.fulfill({
        json: {
          ok: true,
          lease,
          session_id: "sess-1",
          e2e_session_id: body.e2eSessionId,
          seq: body.seq,
          ciphertext: bytesToBase64(respCT),
          wrapped_key: gateToken,
        },
      });
    }

    if (path === `/api/vaults/${vault.id}/deliver`) {
      const body = req.postDataJSON();
      deliverCalls++;
      const unwrapped = pendingSealedKeys.get(body.wrappedKey);
      assert.ok(unwrapped, "DeliveryGate did not recognize sealed key token");
      pendingSealedKeys.delete(body.wrappedKey);

      return route.fulfill({ json: { wrappedKey: unwrapped } });
    }

    return route.fulfill({ status: 404, body: "not found" });
  });

  await page.goto(origin + "/");
  await page.getByRole("button", { name: "Confidential KB", exact: true }).click();
  await expect(page.getByText("Top Secret Architecture").first()).toBeVisible();
  await page.getByText("Top Secret Architecture").first().click();
  await expect(page.getByText("Sentinel-E2E-Browser-Proof-987654.")).toBeVisible();

  // Exercise E2E search returning per-open n_<32hex>_<32hex> and verify stable handle normalization.
  await page.keyboard.press("Meta+k");
  await page.getByRole("combobox", { name: "Search notes" }).fill("Sentinel");
  await expect(
    page.getByRole("option", { name: /Top Secret Architecture/i }).first(),
  ).toBeVisible();

  assert.equal(pageErrors.length, 0, `unexpected page errors: ${pageErrors.join("; ")}`);
  assert.ok(
    deliverCalls >= 3,
    `expected at least 3 DeliveryGate unwrap calls (browse, read, search), got ${deliverCalls}`,
  );

  // Confirm ZERO plaintext leaked into any ciphertext relayed by the untrusted router.
  for (const frameB64 of routerObserved) {
    const raw = Buffer.from(frameB64, "base64").toString("utf8");
    assert.ok(
      !raw.includes("Sentinel-E2E-Browser-Proof-987654"),
      "note plaintext leaked to router",
    );
    assert.ok(!raw.includes("notes/secret.md"), "note path leaked to router");
  }
});
