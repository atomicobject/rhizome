import { createHash } from "node:crypto";
import { readdir, readFile, writeFile } from "node:fs/promises";
import { join, relative, resolve } from "node:path";
import { build } from "vite";

const verifierPubKey = (process.env.RHIZOME_VERIFIER_PUBKEY ?? "").trim();

await build({
  root: import.meta.dirname,
  configFile: false,
  publicDir: false,
  define: {
    __RHIZOME_VERIFIER_PUBKEY__: JSON.stringify(verifierPubKey),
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
  files: records,
};

await writeFile(join(distDir, "bundle-manifest.json"), JSON.stringify(manifest, null, 2) + "\n");
