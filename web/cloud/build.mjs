import { createHash } from "node:crypto";
import { readdir, readFile, writeFile } from "node:fs/promises";
import { join, relative, resolve } from "node:path";
import { build } from "vite";
import { validateVerifierPubKey } from "./verifierKey.mjs";

const verifierPubKey = (process.env.RHIZOME_VERIFIER_PUBKEY ?? "").trim();

const requirePinned = process.env.RHIZOME_REQUIRE_VERIFIER_PUBKEY === "1";

if (requirePinned && verifierPubKey === "") {
  throw new Error("RHIZOME_VERIFIER_PUBKEY is required when RHIZOME_REQUIRE_VERIFIER_PUBKEY=1");
}

let verifierPubKeySHA256 = "";

if (verifierPubKey !== "") {
  const validated = await validateVerifierPubKey(verifierPubKey);
  verifierPubKeySHA256 = validated.sha256;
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

// Canonical ASCII/UTF-16 codepoint sort on POSIX relative paths (matches Python sorted()).
const relFiles = (await walk(distDir))
  .map((file) => ({ file, rel: relative(distDir, file).split("\\").join("/") }))
  .sort((a, b) => (a.rel < b.rel ? -1 : a.rel > b.rel ? 1 : 0));

const records = [];

const bundleHash = createHash("sha256");

for (const { file, rel } of relFiles) {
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
