#!/usr/bin/env node
// Incremental, content-hashed runner for Rhizome's web build steps:
//   --step deps      Ensure web/node_modules matches package.json & package-lock.json
//   --step licenses  Verify third-party license notices when inputs/outputs change
//   --step api       Regenerate web/src/api/generated.ts when openapi.yaml changes
//   --step assets    Build web UI + custom view kit in parallel when inputs change
//   (no --step)      Run all four steps in dependency order
//
// `make clean-web` removes pkg/app/web/assets/dist/.web-build, which forces
// the assets step to rebuild. Set RZM_FORCE_WEB_BUILD=1 (or pass --force) to
// bypass all step caches.
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import {
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const DEFAULT_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "../..");

const LICENSE_SKILL_FILES = [
  ".agents/skills/impeccable/LICENSE",
  ".agents/skills/impeccable/NOTICE",
  ".claude/skills/impeccable/LICENSE",
  ".claude/skills/impeccable/NOTICE",
  ".github/skills/impeccable/LICENSE",
  ".github/skills/impeccable/NOTICE",
  ".agents/skills/check-pr/LICENSE",
  ".claude/skills/check-pr/LICENSE",
  ".agents/skills/greploop/LICENSE",
  ".claude/skills/greploop/LICENSE",
];

function toPosix(relPath) {
  return relPath.split("\\").join("/");
}

function walkFiles(root, targetPath, filter, out) {
  let stats;
  try {
    stats = statSync(targetPath);
  } catch {
    out.push({ rel: toPosix(relative(root, targetPath)), missing: true });
    return;
  }
  if (stats.isFile()) {
    const rel = toPosix(relative(root, targetPath));
    if (!filter || filter(rel, false)) out.push({ rel, full: targetPath });
    return;
  }
  if (!stats.isDirectory()) return;
  const entries = readdirSync(targetPath, { withFileTypes: true }).sort((a, b) =>
    a.name < b.name ? -1 : a.name > b.name ? 1 : 0,
  );
  for (const entry of entries) {
    const full = join(targetPath, entry.name);
    const rel = toPosix(relative(root, full));
    const isDir = entry.isDirectory();
    if (filter && !filter(rel, isDir)) continue;
    if (isDir) {
      walkFiles(root, full, filter, out);
    } else if (entry.isFile() || entry.isSymbolicLink()) {
      walkFiles(root, full, filter, out);
    }
  }
}

export function hashPaths(root, entries) {
  const hash = createHash("sha256");
  const files = [];
  for (const entry of entries) {
    const spec = typeof entry === "string" ? { path: entry } : entry;
    walkFiles(root, resolve(root, spec.path), spec.filter, files);
  }
  files.sort((a, b) => (a.rel < b.rel ? -1 : a.rel > b.rel ? 1 : 0));
  for (const item of files) {
    hash.update(item.rel);
    hash.update("\0");
    if (item.missing) {
      hash.update("MISSING\0");
    } else {
      hash.update(readFileSync(item.full));
      hash.update("\0");
    }
  }
  return hash.digest("hex");
}

export function hashFile(filePath) {
  if (!existsSync(filePath)) return null;
  return createHash("sha256").update(readFileSync(filePath)).digest("hex");
}

function readCache(cacheFile) {
  try {
    return JSON.parse(readFileSync(cacheFile, "utf8"));
  } catch {
    return null;
  }
}

function writeCache(cacheFile, data) {
  mkdirSync(dirname(cacheFile), { recursive: true });
  writeFileSync(cacheFile, `${JSON.stringify(data)}\n`);
}

function localBin(pkgDir, name) {
  const ext = process.platform === "win32" ? ".cmd" : "";
  return join(pkgDir, "node_modules", ".bin", `${name}${ext}`);
}

function npmCommand() {
  return process.platform === "win32" ? "npm.cmd" : "npm";
}

function runCommand(command, args, { cwd, env = process.env } = {}) {
  return new Promise((resolvePromise, reject) => {
    const child = spawn(command, args, {
      cwd,
      env,
      stdio: "inherit",
      shell: process.platform === "win32" && command.endsWith(".cmd"),
    });
    child.on("error", reject);
    child.on("close", (code, signal) => {
      if (code === 0) {
        resolvePromise();
      } else {
        reject(
          new Error(
            `${command} ${args.join(" ")} failed (${signal ? `signal ${signal}` : `exit ${code}`})`,
          ),
        );
      }
    });
  });
}

function starterViewDirs(root) {
  const startersRoot = join(root, "pkg/app/cli/init/templates/starters");
  if (!existsSync(startersRoot)) return [];
  const dirs = [];
  for (const entry of readdirSync(startersRoot, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue;
    const viewsDir = join(startersRoot, entry.name, "module/views");
    if (existsSync(viewsDir)) {
      dirs.push(toPosix(relative(root, viewsDir)));
    }
  }
  return dirs.sort();
}

function isNonTestWebFile(rel, isDir) {
  if (isDir) {
    const base = rel.slice(rel.lastIndexOf("/") + 1);
    return base !== "__fixtures__" && base !== "fixtures";
  }
  return !/\.(?:test|spec)\.[^/]+$/.test(rel);
}

export async function ensureDeps(root, { force = false, runner = runCommand } = {}) {
  const webDir = join(root, "web");
  const cacheFile = join(webDir, "node_modules/.cache/rzm-build/deps.json");
  const inputHash = hashPaths(root, ["web/package.json", "web/package-lock.json"]);
  const installed = existsSync(join(webDir, "node_modules/.package-lock.json"));
  const cached = !force && installed ? readCache(cacheFile) : null;
  if (cached?.inputHash === inputHash) {
    return false;
  }
  await runner(npmCommand(), ["install"], { cwd: webDir });
  const finalHash = hashPaths(root, ["web/package.json", "web/package-lock.json"]);
  writeCache(cacheFile, { inputHash: finalHash });
  return true;
}

export async function checkLicenses(root, { force = false, runner = runCommand } = {}) {
  const webDir = join(root, "web");
  const cacheFile = join(webDir, "node_modules/.cache/rzm-build/licenses.json");
  const inputHash = hashPaths(root, [
    "scripts/licenses/generate.py",
    "vendor/modules.txt",
    "web/package-lock.json",
    "THIRD_PARTY_LICENSES.md",
    "web/public/third-party-licenses.txt",
    "licenses",
    ...LICENSE_SKILL_FILES,
  ]);
  const cached = !force ? readCache(cacheFile) : null;
  if (cached?.inputHash === inputHash) {
    return false;
  }
  await runner("python3", ["scripts/licenses/generate.py", "--check"], { cwd: root });
  writeCache(cacheFile, { inputHash });
  return true;
}

export async function generateApi(root, { force = false, runner = runCommand } = {}) {
  const webDir = join(root, "web");
  const cacheFile = join(webDir, "node_modules/.cache/rzm-build/api.json");
  const generatedPath = join(webDir, "src/api/generated.ts");
  const inputHash = hashPaths(root, [
    "pkg/app/web/openapi.yaml",
    "web/.oxfmtrc.json",
    "web/package-lock.json",
  ]);
  const currentOutputHash = hashFile(generatedPath);
  const cached = !force && currentOutputHash ? readCache(cacheFile) : null;
  if (cached?.inputHash === inputHash && cached?.outputHash === currentOutputHash) {
    return false;
  }
  const tmpPath = join(webDir, "src/api/.generated.tmp.ts");
  mkdirSync(dirname(tmpPath), { recursive: true });
  try {
    await runner(
      localBin(webDir, "openapi-typescript"),
      ["../pkg/app/web/openapi.yaml", "-o", tmpPath],
      { cwd: webDir },
    );
    await runner(localBin(webDir, "oxfmt"), [tmpPath], { cwd: webDir });
    const nextBytes = readFileSync(tmpPath);
    const nextHash = createHash("sha256").update(nextBytes).digest("hex");
    if (nextHash !== currentOutputHash) {
      writeFileSync(generatedPath, nextBytes);
    }
    writeCache(cacheFile, { inputHash, outputHash: nextHash });
  } finally {
    try {
      unlinkSync(tmpPath);
    } catch {}
  }
  return true;
}

export async function buildAssets(root, { force = false, runner = runCommand } = {}) {
  const webDir = join(root, "web");
  const distDir = join(root, "pkg/app/web/assets/dist");
  const stampPath = join(distDir, ".web-build");
  const cacheFile = join(webDir, "node_modules/.cache/rzm-build/assets.json");
  const inputHash = hashPaths(root, [
    "web/index.html",
    "web/package.json",
    "web/package-lock.json",
    "web/tsconfig.json",
    "web/vite.config.ts",
    "web/vite.kit.config.ts",
    "web/kitStylesheet.ts",
    "web/themeBootstrap.ts",
    { path: "web/src", filter: isNonTestWebFile },
    { path: "web/kit", filter: isNonTestWebFile },
    { path: "web/bundled-views", filter: isNonTestWebFile },
    "web/public",
    "pkg/viewscript/importmap.json",
    ...starterViewDirs(root),
  ]);
  const indexPath = join(distDir, "index.html");
  const bootPath = join(distDir, "kit/v1/boot.js");
  const bundledViewsDir = join(distDir, "bundled-views");
  const outputsReady =
    existsSync(stampPath) &&
    existsSync(indexPath) &&
    existsSync(bootPath) &&
    existsSync(bundledViewsDir);
  const cached = !force && outputsReady ? readCache(cacheFile) : null;
  if (
    cached?.inputHash === inputHash &&
    cached?.indexHash === hashFile(indexPath) &&
    cached?.bootHash === hashFile(bootPath)
  ) {
    return false;
  }

  rmSync(distDir, { recursive: true, force: true });
  mkdirSync(distDir, { recursive: true });

  const vite = localBin(webDir, "vite");
  await Promise.all([
    runner(vite, ["build", "--emptyOutDir=false"], { cwd: webDir }),
    runner(vite, ["build", "-c", "vite.kit.config.ts"], { cwd: webDir }),
  ]);

  writeFileSync(stampPath, "");
  writeCache(cacheFile, {
    inputHash,
    indexHash: hashFile(indexPath),
    bootHash: hashFile(bootPath),
  });
  return true;
}

export async function runWebBuild(root, { step = "all", force = false, runner = runCommand } = {}) {
  if (step === "deps") return { deps: await ensureDeps(root, { force, runner }) };
  if (step === "licenses") return { licenses: await checkLicenses(root, { force, runner }) };
  if (step === "api") return { api: await generateApi(root, { force, runner }) };
  if (step === "assets") return { assets: await buildAssets(root, { force, runner }) };
  if (step !== "all") throw new Error(`unknown --step: ${step}`);

  const deps = await ensureDeps(root, { force, runner });
  const [licenses, api] = await Promise.all([
    checkLicenses(root, { force, runner }),
    generateApi(root, { force, runner }),
  ]);
  const assets = await buildAssets(root, { force, runner });
  return { deps, licenses, api, assets };
}

function parseArgs(argv) {
  let step = "all";
  let force = process.env.RZM_FORCE_WEB_BUILD === "1";
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "--step") {
      step = argv[++i] ?? "";
    } else if (arg === "--force") {
      force = true;
    } else {
      throw new Error(`unexpected argument: ${arg}`);
    }
  }
  return { step, force };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const options = parseArgs(process.argv.slice(2));
  runWebBuild(DEFAULT_ROOT, options).catch((error) => {
    console.error(error?.message || error);
    process.exit(1);
  });
}
