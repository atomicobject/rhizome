// Incremental build for the desktop shell frontend. Skips tsc and vite when
// desktop inputs and dist outputs already match their cached hashes, and runs
// incremental typechecking in parallel with Vite when rebuilding. Only changed
// files in desktop/dist are overwritten so Tauri/Cargo does not recompile the
// native binary on test-only or no-op edits.
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { hashPaths, localBin, readCache, runCommand } from "../../scripts/build/web_build.mjs";

const DESKTOP_DIR = resolve(dirname(fileURLToPath(import.meta.url)), "..");

function filesEqual(a, b) {
  const sa = statSync(a);
  const sb = statSync(b);
  if (sa.size !== sb.size) return false;
  return readFileSync(a).equals(readFileSync(b));
}

export function syncDirIfChanged(stageDir, targetDir) {
  mkdirSync(targetDir, { recursive: true });
  const stageEntries = new Map(
    readdirSync(stageDir, { withFileTypes: true }).map((entry) => [entry.name, entry]),
  );
  for (const existing of readdirSync(targetDir, { withFileTypes: true })) {
    const next = stageEntries.get(existing.name);
    if (!next || next.isDirectory() !== existing.isDirectory()) {
      rmSync(join(targetDir, existing.name), { recursive: true, force: true });
    }
  }
  for (const [name, entry] of stageEntries) {
    const src = join(stageDir, name);
    const dst = join(targetDir, name);
    if (entry.isDirectory()) {
      syncDirIfChanged(src, dst);
    } else if (entry.isFile()) {
      if (!existsSync(dst) || !filesEqual(src, dst)) {
        copyFileSync(src, dst);
      }
    }
  }
}

export async function buildDesktopFrontend(
  desktopDir = DESKTOP_DIR,
  { force = process.env.RZM_FORCE_DESKTOP_FRONTEND === "1", runner = runCommand } = {},
) {
  const cacheDir = join(desktopDir, "node_modules/.cache/rzm-build");
  const cacheFile = join(cacheDir, "frontend.json");
  const distDir = join(desktopDir, "dist");
  const stageDir = join(cacheDir, "dist-stage");
  const tsBuildInfo = join(desktopDir, "node_modules/.cache/tsc.tsbuildinfo");

  const inputHash = hashPaths(desktopDir, [
    "index.html",
    "package.json",
    "package-lock.json",
    "tsconfig.json",
    "vite.config.ts",
    "src",
    "public",
    "../web/src/tokens.css",
    "../web/src/markdown.css",
    "../web/src/lib/desktopTheme.ts",
    "../web/src/lib/themes.ts",
  ]);
  const indexExists = existsSync(join(distDir, "index.html"));
  const currentDistHash = indexExists ? hashPaths(desktopDir, ["dist"]) : null;
  const cached = !force && currentDistHash ? readCache(cacheFile) : null;
  if (cached?.inputHash === inputHash && cached?.distHash === currentDistHash) {
    return false;
  }

  rmSync(stageDir, { recursive: true, force: true });
  mkdirSync(cacheDir, { recursive: true });
  try {
    const results = await Promise.allSettled([
      runner(
        localBin(desktopDir, "tsc"),
        ["--noEmit", "--incremental", "--tsBuildInfoFile", tsBuildInfo],
        { cwd: desktopDir },
      ),
      runner(localBin(desktopDir, "vite"), ["build", "--outDir", stageDir, "--emptyOutDir"], {
        cwd: desktopDir,
      }),
    ]);
    const failed = results.find((result) => result.status === "rejected");
    if (failed) throw failed.reason;
    syncDirIfChanged(stageDir, distDir);
  } finally {
    rmSync(stageDir, { recursive: true, force: true });
  }

  const nextDistHash = hashPaths(desktopDir, ["dist"]);
  writeFileSync(cacheFile, `${JSON.stringify({ inputHash, distHash: nextDistHash })}\n`);
  return true;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const force = process.argv.includes("--force") || process.env.RZM_FORCE_DESKTOP_FRONTEND === "1";
  buildDesktopFrontend(DESKTOP_DIR, { force }).catch((error) => {
    console.error(error?.message || error);
    process.exit(1);
  });
}
