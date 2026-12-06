// Puts the rzm the app bundles at its Tauri sidecar path. The release build
// passes the exact binary GoReleaser archives in RZM_DESKTOP_PREBUILT_RZM and
// bundles rzm alone (tauri.release.conf.json). Development builds always
// embed the workspace web UI and use the configured team server. The local
// gateway remains bundled for explicit local testing.
import { execFileSync, spawn } from "node:child_process";
import {
  chmodSync,
  closeSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  openSync,
  readSync,
  statSync,
} from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { runWebBuild } from "../../scripts/build/web_build.mjs";
import { desktopTeamAPIOriginAsync } from "./team-api-origin.mjs";

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "../..");

export function resolveTargetTriple() {
  const rustInfo = execFileSync("rustc", ["-vV"], { encoding: "utf8" });
  const host = rustInfo.match(/^host: (.+)$/m)?.[1];
  const target = process.env.TAURI_ENV_TARGET_TRIPLE || host;
  if (!target || target !== host) {
    throw new Error("Build rzm on its target platform; cross compilation is not configured.");
  }
  return target;
}

function filesIdentical(src, dest) {
  if (!existsSync(dest)) return false;
  const s1 = statSync(src);
  const s2 = statSync(dest);
  if (s1.size !== s2.size) return false;
  const chunkSize = 1024 * 1024;
  const buf1 = Buffer.allocUnsafe(chunkSize);
  const buf2 = Buffer.allocUnsafe(chunkSize);
  const fd1 = openSync(src, "r");
  const fd2 = openSync(dest, "r");
  try {
    let offset = 0;
    while (offset < s1.size) {
      const len = Math.min(chunkSize, s1.size - offset);
      const n1 = readSync(fd1, buf1, 0, len, offset);
      const n2 = readSync(fd2, buf2, 0, len, offset);
      if (n1 !== n2 || buf1.subarray(0, n1).compare(buf2.subarray(0, n2)) !== 0) {
        return false;
      }
      offset += n1;
    }
    return true;
  } finally {
    closeSync(fd1);
    closeSync(fd2);
  }
}

// Copies src to dest only when bytes differ so unchanged sidecars keep their
// mtimes and avoid triggering redundant Cargo rebuilds.
export function copyFileIfChanged(src, dest, mode = 0o755) {
  mkdirSync(dirname(dest), { recursive: true });
  if (filesIdentical(src, dest)) {
    if (process.platform !== "win32" && (statSync(dest).mode & 0o777) !== mode) {
      chmodSync(dest, mode);
    }
    return false;
  }
  copyFileSync(src, dest);
  chmodSync(dest, mode);
  return true;
}

export function desktopBuildLdflags(root, origin) {
  const git = (args) => {
    try {
      return execFileSync("git", args, { cwd: root, encoding: "utf8" }).trim();
    } catch {
      return "";
    }
  };
  const branch = git(["branch", "--show-current"]);
  const commit = git(["rev-parse", "--short=9", "HEAD"]);
  const dirty = git(["status", "--porcelain"]) ? "true" : "false";
  return [
    `-X github.com/atomicobject/rhizome/pkg/teamapi/session.DefaultOrigin=${origin}`,
    commit && `-X github.com/atomicobject/rhizome/pkg/vault/version.Commit=${commit}`,
    `-X github.com/atomicobject/rhizome/pkg/vault/version.Dirty=${dirty}`,
    branch && `-X github.com/atomicobject/rhizome/pkg/vault/version.Branch=${branch}`,
  ]
    .filter(Boolean)
    .join(" ");
}

function runMake(root, args) {
  return new Promise((resolvePromise, reject) => {
    // The Makefile reads $(PWD), which cwd alone does not update.
    const child = spawn("make", args, {
      cwd: root,
      stdio: "inherit",
      env: { ...process.env, PWD: root },
    });
    child.on("error", reject);
    child.on("close", (code, signal) => {
      if (code === 0) resolvePromise();
      else reject(new Error(`make ${args.join(" ")} failed (${signal || `exit ${code}`})`));
    });
  });
}

async function main() {
  const target = resolveTargetTriple();
  const suffix = process.platform === "win32" ? ".exe" : "";
  const output = resolve(ROOT, `desktop/src-tauri/binaries/rzm-${target}${suffix}`);
  const prebuilt = process.env.RZM_DESKTOP_PREBUILT_RZM;
  if (prebuilt) {
    copyFileIfChanged(prebuilt, output, 0o755);
    console.log(`Bundled ${prebuilt} for ${target}`);
    return;
  }
  const [origin] = await Promise.all([desktopTeamAPIOriginAsync(), runWebBuild(ROOT)]);
  const ldflags = desktopBuildLdflags(ROOT, origin);
  await runMake(ROOT, [
    "build",
    "-o",
    "web-build",
    "BINARY_NAME=rzm-desktop",
    "NO_WEB=",
    `BUILD_LDFLAGS=${ldflags}`,
  ]);
  const goos = execFileSync("go", ["env", "GOOS"], { encoding: "utf8" }).trim();
  copyFileIfChanged(resolve(ROOT, `bin/${goos}/rzm-desktop${suffix}`), output, 0o755);
  const gateway = resolve(ROOT, `desktop/src-tauri/binaries/team-api-${target}${suffix}`);
  copyFileIfChanged(resolve(ROOT, `bin/${goos}/team-api${suffix}`), gateway, 0o755);
  console.log(`Built rzm and team-api for ${target}`);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((error) => {
    console.error(error?.message || error);
    process.exit(1);
  });
}
