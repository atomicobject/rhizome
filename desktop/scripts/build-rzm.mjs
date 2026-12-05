// Puts the rzm the app bundles at its Tauri sidecar path. The release build
// passes the exact binary GoReleaser archives in RZM_DESKTOP_PREBUILT_RZM and
// bundles rzm alone (tauri.release.conf.json). Development builds always
// embed the workspace web UI and use the configured team server. The local
// gateway remains bundled for explicit local testing.
import { execFileSync } from "node:child_process";
import { chmodSync, copyFileSync, mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { desktopTeamAPIOrigin } from "./team-api-origin.mjs";
const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const rustInfo = execFileSync("rustc", ["-vV"], { encoding: "utf8" });
const host = rustInfo.match(/^host: (.+)$/m)?.[1];
const target = process.env.TAURI_ENV_TARGET_TRIPLE || host;
if (!target || target !== host)
  throw new Error("Build rzm on its target platform; cross compilation is not configured.");
const suffix = process.platform === "win32" ? ".exe" : "";
const output = resolve(root, `desktop/src-tauri/binaries/rzm-${target}${suffix}`);
mkdirSync(dirname(output), { recursive: true });
const prebuilt = process.env.RZM_DESKTOP_PREBUILT_RZM;
if (prebuilt) {
  copyFileSync(prebuilt, output);
  chmodSync(output, 0o755);
  console.log(`Bundled ${prebuilt} for ${target}`);
} else {
  // The Makefile reads $(PWD), which cwd alone does not update.
  const origin = desktopTeamAPIOrigin();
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
  const ldflags = [
    `-X github.com/atomicobject/rhizome/pkg/teamapi/session.DefaultOrigin=${origin}`,
    commit && `-X github.com/atomicobject/rhizome/pkg/vault/version.Commit=${commit}`,
    `-X github.com/atomicobject/rhizome/pkg/vault/version.Dirty=${dirty}`,
    branch && `-X github.com/atomicobject/rhizome/pkg/vault/version.Branch=${branch}`,
  ]
    .filter(Boolean)
    .join(" ");
  execFileSync(
    "make",
    ["build", "BINARY_NAME=rzm-desktop", "NO_WEB=", `BUILD_LDFLAGS=${ldflags}`],
    {
      cwd: root,
      stdio: "inherit",
      env: { ...process.env, PWD: root },
    },
  );
  const goos = execFileSync("go", ["env", "GOOS"], { encoding: "utf8" }).trim();
  copyFileSync(resolve(root, `bin/${goos}/rzm-desktop${suffix}`), output);
  chmodSync(output, 0o755);
  const gateway = resolve(root, `desktop/src-tauri/binaries/team-api-${target}${suffix}`);
  copyFileSync(resolve(root, `bin/${goos}/team-api${suffix}`), gateway);
  chmodSync(gateway, 0o755);
  console.log(`Built rzm and team-api for ${target}`);
}
