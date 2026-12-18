import { createHash, webcrypto } from "node:crypto";

/**
 * Validates that pubKeyB64 is a base64-encoded 65-byte uncompressed P-256
 * public key that actually lies on the P-256 curve (via WebCrypto importKey),
 * returning its raw bytes and hex SHA-256 digest.
 */
export async function validateVerifierPubKey(pubKeyB64) {
  const trimmed = (pubKeyB64 ?? "").trim();
  const raw = Buffer.from(trimmed, "base64");

  if (raw.length !== 65 || raw[0] !== 0x04 || raw.toString("base64") !== trimmed) {
    throw new Error(
      "RHIZOME_VERIFIER_PUBKEY must be canonical base64 of a 65-byte uncompressed P-256 key",
    );
  }

  try {
    await webcrypto.subtle.importKey("raw", raw, { name: "ECDSA", namedCurve: "P-256" }, false, [
      "verify",
    ]);
  } catch (err) {
    throw new Error(
      `RHIZOME_VERIFIER_PUBKEY is not a valid P-256 curve point: ${err?.message ?? err}`,
      {
        cause: err,
      },
    );
  }

  return {
    raw,
    sha256: createHash("sha256").update(raw).digest("hex"),
  };
}
