// Prepares every build artifact for `make desktop-install-dev` in parallel:
// - Track 1: web assets -> standalone `bin/<goos>/rzm` and desktop `bin/<goos>/rzm-desktop`
//   (with TEAM_API_ORIGIN discovered concurrently from t=0)
// - Track 2: `bin/<goos>/team-api`
// - Track 3: desktop shell frontend -> `rhizome-desktop` native binary via
//   `tauri build --no-bundle` with `bundle.externalBin = []` and incremental
//   release compilation so Go/web edits never trigger a Rust recompile.
// Sidecars are staged afterwards for `tauri bundle` (macOS) or direct install (Linux).
import { execFileSync } from "node:child_process";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { localBin, runCommand, runWebBuild } from "../../scripts/build/web_build.mjs";
import { buildDesktopFrontend } from "./build-frontend.mjs";
import { copyFileIfChanged, desktopBuildLdflags, resolveTargetTriple } from "./build-rzm.mjs";
import { desktopTeamAPIOriginAsync } from "./team-api-origin.mjs";

const DESKTOP_DIR = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const ROOT = resolve(DESKTOP_DIR, "..");

const NOTARIZATION_VARS = [
  "APPLE_ID",
  "APPLE_PASSWORD",
  "APPLE_TEAM_ID",
  "APPLE_API_KEY",
  "APPLE_API_ISSUER",
  "APPLE_API_KEY_PATH",
];

function runMake(args) {
  // The Makefile reads $(PWD), which cwd alone does not update.
  return runCommand("make", args, {
    cwd: ROOT,
    env: { ...process.env, PWD: ROOT },
  });
}

function tauriBuildEnv() {
  const env = { ...process.env };
  for (const key of NOTARIZATION_VARS) delete env[key];
  if (!env.CARGO_PROFILE_RELEASE_INCREMENTAL) {
    env.CARGO_PROFILE_RELEASE_INCREMENTAL = "true";
  }
  return env;
}

async function buildGoAndWeb() {
  const originPromise = desktopTeamAPIOriginAsync();
  // Prevent unhandled rejection if web build fails before origin is awaited.
  originPromise.catch(() => {});
  await runWebBuild(ROOT);

  const rzmPromise = runMake([
    "build",
    "-o",
    "web-build",
    "SKIP_TEAM_API=1",
    "NO_WEB=",
    "BINARY_NAME=rzm",
  ]);
  const rzmDesktopPromise = originPromise.then((origin) => {
    const ldflags = desktopBuildLdflags(ROOT, origin);
    return runMake([
      "build",
      "-o",
      "web-build",
      "SKIP_TEAM_API=1",
      "NO_WEB=",
      "BINARY_NAME=rzm-desktop",
      `BUILD_LDFLAGS=${ldflags}`,
    ]);
  });

  const results = await Promise.allSettled([rzmPromise, rzmDesktopPromise]);
  const failed = results.find((result) => result.status === "rejected");
  if (failed) throw failed.reason;
}

async function buildDesktopNative() {
  await buildDesktopFrontend(DESKTOP_DIR);
  await runCommand(
    localBin(DESKTOP_DIR, "tauri"),
    [
      "build",
      "--no-bundle",
      "--config",
      "src-tauri/tauri.dev.conf.json",
      "--config",
      JSON.stringify({ build: { beforeBuildCommand: "" }, bundle: { externalBin: [] } }),
    ],
    { cwd: DESKTOP_DIR, env: tauriBuildEnv() },
  );
}

async function main() {
  const target = resolveTargetTriple();
  const goos = execFileSync("go", ["env", "GOOS"], { encoding: "utf8" }).trim();
  const suffix = process.platform === "win32" ? ".exe" : "";

  const results = await Promise.allSettled([
    buildGoAndWeb(),
    runMake(["team-api-build"]),
    buildDesktopNative(),
  ]);
  const failed = results.find((result) => result.status === "rejected");
  if (failed) throw failed.reason;

  const rzmBuilt = resolve(ROOT, `bin/${goos}/rzm-desktop${suffix}`);
  const gatewayBuilt = resolve(ROOT, `bin/${goos}/team-api${suffix}`);

  if (process.platform === "linux") {
    const releaseDir = resolve(ROOT, "desktop/src-tauri/target/release");
    copyFileIfChanged(rzmBuilt, join(releaseDir, `rzm${suffix}`), 0o755);
    copyFileIfChanged(gatewayBuilt, join(releaseDir, `team-api${suffix}`), 0o755);
  } else {
    const rzmSidecar = resolve(ROOT, `desktop/src-tauri/binaries/rzm-${target}${suffix}`);
    const gatewaySidecar = resolve(ROOT, `desktop/src-tauri/binaries/team-api-${target}${suffix}`);
    copyFileIfChanged(rzmBuilt, rzmSidecar, 0o755);
    copyFileIfChanged(gatewayBuilt, gatewaySidecar, 0o755);
  }
}

main().catch((error) => {
  console.error(error?.message || error);
  process.exit(1);
});
