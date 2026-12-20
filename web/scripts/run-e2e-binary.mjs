// The rzm binary every E2E server script runs. CI builds it once and passes
// RHIZOME_E2E_BINARY; a local run builds it here with the same tags, so the
// three suites never compile sqlite's CGO twice for differing tag sets.
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

export const E2E_BUILD_TAGS = "fts5 e2efake webui";

function writable(dir) {
  try {
    fs.mkdirSync(dir, { recursive: true });
    fs.rmSync(fs.mkdtempSync(path.join(dir, ".rzm-write-probe-")), { recursive: true });

    return true;
  } catch {
    return false;
  }
}

// Same order as the Makefile: an explicit setting, Go's shared user cache when
// writable (so worktrees reuse compiled CGO), then a repository-local cache.
function cacheDir(name, fallback) {
  if (process.env[name]) return process.env[name];
  const dir = spawnSync("go", ["env", name], { encoding: "utf8" }).stdout?.trim();

  if (dir && writable(dir)) return dir;
  fs.mkdirSync(fallback, { recursive: true });

  return fallback;
}

export function goCacheEnv(repoRoot) {
  const env = {
    GOCACHE: cacheDir("GOCACHE", path.join(repoRoot, ".gocache")),
    GOMODCACHE: cacheDir("GOMODCACHE", path.join(repoRoot, ".gomodcache")),
  };

  if (process.env.GOTMPDIR) env.GOTMPDIR = process.env.GOTMPDIR;
  else if (!writable(os.tmpdir())) {
    env.GOTMPDIR = path.join(repoRoot, ".gotmp");
    fs.mkdirSync(env.GOTMPDIR, { recursive: true });
  }

  return env;
}

/** Returns RHIZOME_E2E_BINARY when set, otherwise builds rzm to `output`. */
export function e2eBinary(repoRoot, output) {
  const prebuilt = process.env.RHIZOME_E2E_BINARY;

  if (prebuilt) {
    const binary = path.resolve(prebuilt);

    try {
      fs.accessSync(binary, fs.constants.X_OK);
    } catch {
      throw new Error(`RHIZOME_E2E_BINARY is not an executable file: ${binary}`);
    }

    return binary;
  }

  const result = spawnSync(
    "go",
    ["build", "-mod=vendor", "-tags", E2E_BUILD_TAGS, "-o", output, "."],
    {
      cwd: repoRoot,
      env: { ...process.env, ...goCacheEnv(repoRoot), RZM_SKIP_REPO_DELEGATE: "1" },
      stdio: "inherit",
    },
  );

  if (result.error) throw result.error;

  if (result.status !== 0) process.exit(result.status ?? 1);

  return output;
}
