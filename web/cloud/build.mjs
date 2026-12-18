import { createHash } from "node:crypto";
import { readdir, readFile, writeFile } from "node:fs/promises";
import { join, relative, resolve } from "node:path";
import { build } from "vite";

const verifierPubKey = (process.env.RHIZOME_VERIFIER_PUBKEY ?? "").trim();

const requirePinned = process.env.RHIZOME_REQUIRE_VERIFIER_PUBKEY === "1";

if (requirePinned && verifierPubKey === "") {
  throw new Error("RHIZOME_VERIFIER_PUBKEY is required when RHIZOME_REQUIRE_VERIFIER_PUBKEY=1");
}

let verifierPubKeySHA256 = "";

if (verifierPubKey !== "") {
  const raw = Buffer.from(verifierPubKey, "base64");

  if (raw.length !== 65 || raw[0] !== 0x04) {
    throw new Error("RHIZOME_VERIFIER_PUBKEY must be a base64 65-byte uncompressed P-256 key");
  }

  verifierPubKeySHA256 = createHash("sha256").update(raw).digest("hex");
}

await build({
  root: import.meta.dirname,
  configFile: false,
  publicDir: false,
  define: {
    __RHIZOME_VERIFIER_PUBKEY__: JSON.stringify(verifierPubKey),
    __RHIZOME_REQUIRE_VERIFIER_PUBKEY__: JSON.stringify(requirePinned),
  },
  resolve: { alias: { "/fonts": resolve(import.meta.dirname, "../public/fonts") } },
  build: { assetsInlineLimit: 0 },
});

const distDir = resolve(import.meta.dirname, "dist");

async function walk(dir) {
  const out = [];
  const entries = await readdir(dir, { withFileTypes: true });

  entries.sort((a, b) => a.name.localeCompare(b.name));

  for (const entry of entries) {
    const full = join(dir, entry.name);

    if (entry.isDirectory()) {
      out.push(...(await walk(full)));
    } else if (entry.isFile() && entry.name !== "bundle-manifest.json") {
      out.push(full);
    }
  }

  return out;
}

const files = await walk(distDir);

const records = [];

const bundleHash = createHash("sha256");

for (const file of files) {
  const rel = relative(distDir, file).split("\\").join("/");
  const bytes = await readFile(file);
  const sha = createHash("sha256").update(bytes).digest("hex");

  records.push({ path: rel, sha256: sha, bytes: bytes.length });
  bundleHash.update(rel);
  bundleHash.update("\0");
  bundleHash.update(sha);
  bundleHash.update("\n");
}

const manifest = {
  bundle_digest: "sha256:" + bundleHash.digest("hex"),
  verifier_pubkey_pinned: verifierPubKey !== "",
  verifier_pubkey_sha256: verifierPubKeySHA256,
  files: records,
};

await writeFile(join(distDir, "bundle-manifest.json"), JSON.stringify(manifest, null, 2) + "\n");
