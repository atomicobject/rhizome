import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { createReadStream, readFileSync, realpathSync, statSync } from "node:fs";
import { createRequire } from "node:module";
import { homedir, userInfo } from "node:os";
import { basename, dirname, isAbsolute, join, resolve } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { promisify } from "node:util";

const run = promisify(execFile);
const require = createRequire(import.meta.url);
const goArch = { x64: "amd64", ia32: "386" }[process.arch] ?? process.arch;
const platform = `${process.platform}-${goArch}`;
const trim = (text) => text.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
function normalizeVersion(text) {
  const version = trim(text);
  return !version || version === "latest" || version.startsWith("v") ? version : `v${version}`;
}

function readJSON(path, absent) {
  try {
    return JSON.parse(readFileSync(path, "utf8"));
  } catch (error) {
    if (error.code === "ENOENT") return absent;
    throw new Error(`cannot read ${path}`);
  }
}

function metadata(path) {
  return statSync(path, { bigint: true, throwIfNoEntry: false });
}

async function sha256File(path) {
  const hash = createHash("sha256");
  for await (const chunk of createReadStream(path)) hash.update(chunk);
  return hash.digest("hex");
}

function installationRoot(bundleId) {
  // installation/paths.rs uses the OS account home. XDG_DATA_HOME selects the
  // library directory, not the immutable companion images.
  return (
    process.env.APP_INSTALLATION_ROOT ||
    join(userInfo().homedir, ".config", "rhizome", "desktop", bundleId)
  );
}

function resolveLinuxImage(bundle) {
  if (bundle.os !== "Linux" || !bundle.stagedHash) return undefined;
  const root = installationRoot(bundle.bundleId);
  if (!metadata(root)?.isDirectory()) return undefined;
  const image = join(realpathSync(root), "images", bundle.stagedHash, "rzm");
  return metadata(image)?.isFile() ? image : undefined;
}

function refreshBundle(bundle) {
  const image = resolveLinuxImage(bundle);
  if (image) {
    bundle.executable = image;
    bundle.file = metadata(image);
    bundle.image = image;
    bundle.stagedFile = image === bundle.staged ? undefined : metadata(bundle.staged);
  }
}

function imageDirectory(executable) {
  const hashDir = dirname(executable);
  const images = dirname(hashDir);
  if (
    basename(executable) === "rzm" &&
    /^[a-f0-9]{64}$/.test(basename(hashDir)) &&
    basename(images) === "images"
  ) {
    return images;
  }
}

function savedExecutable(repository, worktree, bundle, legacyImageMigration) {
  const chosen = repository?.executables?.[worktree];
  if (repository?.bundledExecutables?.includes(worktree)) {
    return { executable: bundle.executable, usesBundle: true };
  }
  if (legacyImageMigration && chosen) {
    const images =
      imageDirectory(bundle.executable) ||
      (bundle.os === "Linux" && metadata(installationRoot(bundle.bundleId))?.isDirectory()
        ? join(realpathSync(installationRoot(bundle.bundleId)), "images")
        : undefined);
    if (images && imageDirectory(chosen) === images) {
      return { executable: bundle.executable, usesBundle: true };
    }
  }
  return chosen ? { executable: chosen, usesBundle: false } : null;
}

function sameFile(a, b) {
  return a && b && a.dev === b.dev && a.ino === b.ino;
}

function buildId(version, file) {
  // pkg/app/runtime.BuildID uses os.Stat, which follows symlinks.
  return createHash("sha256")
    .update(`${trim(version)}|${file.size}|${file.mtimeNs}`)
    .digest("hex")
    .slice(0, 16);
}

function bundledCommand(bundled, args, input = "") {
  const command = run(bundled, args, {
    cwd: dirname(bundled),
    timeout: 5000,
    maxBuffer: 256 * 1024,
    env: { ...process.env, RZM_SKIP_REPO_DELEGATE: "1", RZM_REPO_DELEGATED: "1" },
  });
  command.child.stdin.on("error", () => {});
  command.child.stdin.end(input);
  return command.then(({ stdout }) => stdout);
}

async function inspect(dataDir, bundled, worktree) {
  // The bundled bridge reads selection and trust without running the chosen binary.
  const result = JSON.parse(
    await bundledCommand(
      bundled,
      ["desktop-bridge", "--state-dir", dataDir],
      JSON.stringify({ protocol: 1, operation: "inspect", folder: worktree }),
    ),
  ).result;
  if (!result || !isAbsolute(result.path)) throw new Error("invalid inspection");
  return result;
}

function selectedExecutable(info, saved, global, bundled) {
  if (info.authority === "development") return { executable: info.executable };
  if (info.authority === "local-override") {
    if (info.override?.missing || !info.executable) {
      return { executable: info.override?.target || info.executable };
    }
    // An override runs its exact file. On Linux the staged binary it can name and
    // the image copied from it later differ in identity, so expectedBuild
    // compares the file on every check.
    return { executable: info.executable };
  }
  if (saved) return saved;
  if (info.authority === "external") {
    // An external manager can also supply a live runtime the app will attach to.
    return { executable: global || bundled, external: true, usesBundle: !global };
  }
  if (info.authority === "global") return { executable: global || bundled, usesBundle: !global };
  if (info.authority !== "managed") throw new Error("unknown executable authority");

  // The bridge supplies the pin but only exposes the target for development
  // builds. Read the location fields for managed pins, including custom paths.
  const { load } = require("../../web/node_modules/js-yaml");
  const { rhizome } = load(readFileSync(join(info.path, ".rhizome", "config.yml"), "utf8"));
  const binaryPath = trim(String(rhizome.binaryPath ?? ""));
  const binaryDir = trim(String(rhizome.binaryDir ?? "")) || ".rhizome/bin";
  const executable = resolve(info.path, binaryPath || join(binaryDir, platform, "rzm"));
  return { executable, pin: info.pinnedVersion };
}

function currentPin(executable, file, pin) {
  if (!file?.isFile() || !(file.mode & 0o111n)) return false;
  try {
    const marker = readFileSync(join(dirname(executable), ".version"), "utf8");
    return normalizeVersion(marker) === pin;
  } catch {
    return false;
  }
}

function expectedBuild(selection, bundle, runtime) {
  let { executable, pin, usesBundle } = selection;
  if (selection.external) return { executable, reason: "an external manager selects the build" };
  if (usesBundle) {
    executable = bundle.executable;
  }
  if (typeof executable !== "string" || !isAbsolute(executable)) {
    return { executable, reason: "the selected executable path is invalid" };
  }
  let file = usesBundle ? bundle.file : metadata(executable);
  if (pin && !currentPin(executable, file, pin)) {
    if (pin !== normalizeVersion(bundle.version)) {
      return {
        executable,
        version: pin,
        reason: "waiting for the pinned executable to be installed",
      };
    }
    // Open uses the bundled copy for a same-version pin missing its installed binary.
    executable = bundle.executable;
    file = bundle.file;
    pin = undefined;
    usesBundle = true;
  }
  if (!file?.isFile() || !(file.mode & 0o111n)) {
    return { executable, reason: "the selected executable is unavailable" };
  }

  if (usesBundle || sameFile(file, bundle.file)) {
    return {
      executable: bundle.executable,
      version: bundle.version,
      id: buildId(bundle.version, bundle.file),
    };
  }
  if (sameFile(file, bundle.stagedFile)) {
    // Explicit choice of the staged binary runs that file directly rather than
    // Desktop's immutable companion copy.
    return {
      executable,
      version: bundle.version,
      id: buildId(bundle.version, file),
    };
  }
  if (pin) {
    // Release tags and markers have a v prefix. Release executables may omit it.
    const version =
      runtime && normalizeVersion(runtime.version) === pin ? runtime.version : pin.slice(1);
    return { executable, version, id: buildId(version, file) };
  }

  if (
    typeof runtime?.executable === "string" &&
    isAbsolute(runtime.executable) &&
    sameFile(file, metadata(runtime.executable))
  ) {
    const id = buildId(runtime.version, file);
    if (id === runtime.buildId) return { executable, version: runtime.version, id };
    return { executable, changed: true };
  }
  return { executable, reason: "the selected executable's build could not be confirmed" };
}

function sameVault(a, b) {
  return typeof a === "string" && isAbsolute(a) && (a === b || sameFile(metadata(a), metadata(b)));
}

async function probe(worktree, secondsLeft) {
  let manifest;
  try {
    manifest = readJSON(join(worktree, ".rhizome", "runtime.json"), null);
  } catch {
    return { reason: "could not read the runtime manifest" };
  }
  if (!manifest) return { reason: "no runtime manifest" };
  const { httpPort, pid, runId } = manifest;
  if (
    !Number.isInteger(httpPort) ||
    httpPort < 1 ||
    httpPort > 65535 ||
    !Number.isSafeInteger(pid) ||
    pid < 1 ||
    typeof runId !== "string" ||
    !runId ||
    !sameVault(manifest.vaultPath, worktree)
  ) {
    return { reason: "the runtime manifest has no valid local identity" };
  }
  try {
    const { stdout } = await run(
      "curl",
      [
        "--disable",
        "--noproxy",
        "*",
        "--fail",
        "--silent",
        "--max-time",
        secondsLeft.toFixed(3),
        "--write-out",
        "\n%{http_code}",
        `http://127.0.0.1:${httpPort}/api/v1/runtime`,
      ],
      { maxBuffer: 256 * 1024 },
    );
    if (!stdout.endsWith("\n200"))
      return { reason: "the runtime health endpoint did not return 200" };
    const health = JSON.parse(stdout.slice(0, -4));
    if (
      health.pid !== pid ||
      health.runId !== runId ||
      !sameVault(health.vaultPath, worktree) ||
      !["attached", "headless"].includes(health.mode) ||
      typeof health.version !== "string" ||
      !trim(health.version) ||
      typeof health.buildId !== "string" ||
      !/^[a-f0-9]{16}$/.test(health.buildId)
    ) {
      return { reason: "runtime health does not match the manifest's identity" };
    }
    return { runtime: { ...health, executable: manifest.executable } };
  } catch {
    return { reason: "the runtime health endpoint did not answer" };
  }
}

function details(expected, runtime) {
  const wanted = `expected ${expected.version ?? "unknown version"} (${expected.id ?? "unknown build"}) at ${expected.executable ?? "unknown executable"}`;
  if (!runtime) return wanted;
  return `${wanted}, serving ${runtime.version} (${runtime.buildId}) from ${runtime.executable || "unknown executable"} (${runtime.mode} PID ${runtime.pid})`;
}

async function check(selection, bundle, secondsLeft) {
  const { worktree, vault } = selection;
  try {
    const { runtime, reason } = await probe(vault, secondsLeft);
    const expected = expectedBuild(selection, bundle, runtime);
    const builds = expected.changed
      ? `${expected.executable} changed since ${runtime.version} (${runtime.buildId}) started`
      : details(expected, runtime);
    if (!expected.id && !expected.changed) {
      return { state: "UNVERIFIED", message: `${worktree} ${expected.reason}. ${builds}.` };
    }
    const mismatch = expected.changed || runtime?.buildId !== expected.id;
    if (mismatch && runtime?.mode === "attached") {
      return {
        state: "CONFLICT",
        message: `${worktree} is owned by attached terminal PID ${runtime.pid}. ${builds}.`,
      };
    }
    if (runtime?.ready !== true) {
      return {
        state: "UNREADY",
        message: `${worktree} ${reason ?? "is still starting"}. ${builds}.`,
      };
    }
    if (mismatch) {
      return { state: "MISMATCH", message: `${worktree} ${builds}.` };
    }
    return { state: "OK", message: `${worktree} serving ${runtime.version} (${runtime.buildId})` };
  } catch {
    return {
      state: "UNREADY",
      message: `${worktree} could not read the runtime manifest or executable metadata.`,
    };
  }
}

async function verify(dataDir, staged, waitSeconds, os, bundleId) {
  const session = readJSON(join(dataDir, "session.json"), null);
  if (!session) {
    console.log("No saved window session to verify.");
    return 0;
  }
  const windows = session.windows?.length ? session.windows : [session.closed];
  const worktrees = new Map();
  for (const window of windows) {
    const worktree = window?.worktree;
    if (typeof worktree === "string" && isAbsolute(worktree) && !worktrees.has(worktree)) {
      worktrees.set(worktree, window.repository);
    }
  }
  if (!worktrees.size) {
    console.log("No restored vaults to verify.");
    return 0;
  }

  const library = readJSON(join(dataDir, "library.json"), {});
  const repositories = library.repositories ?? [];
  const global =
    library.version === 2 && library.globalExecutable === join(homedir(), ".local/bin/rzm")
      ? undefined
      : library.globalExecutable;
  const legacyImageMigration = !library.bundledExecutablesTracked;
  const stagedHash = os === "Linux" ? await sha256File(staged) : undefined;
  const bundle = {
    os,
    bundleId,
    staged,
    stagedHash,
    executable: staged,
    version: "",
    file: metadata(staged),
    stagedFile: undefined,
    image: undefined,
  };
  refreshBundle(bundle);
  const versionOutput = await bundledCommand(bundle.executable, ["--version"]);
  const words = trim(versionOutput).split(/\p{White_Space}+/u);
  const version = words[words.indexOf("version") + 1];
  if (!words.includes("version") || !version)
    throw new Error("bundled rzm did not report its version");
  bundle.version = version;

  let pending = (
    await Promise.all(
      [...worktrees].map(async ([worktree, repositoryId]) => {
        try {
          const repository = repositoryId
            ? repositories.find(({ id }) => id === repositoryId)
            : repositories.find((entry) =>
                savedExecutable(entry, worktree, bundle, legacyImageMigration),
              );
          if (repositoryId && !repository) {
            console.log(`SKIP: ${worktree} has no repository entry in the app library.`);
            return null;
          }
          const info = await inspect(dataDir, bundle.executable, worktree);
          if (!info.configured) {
            console.log(`SKIP: ${worktree} is not configured for Rhizome.`);
            return null;
          }
          if (info.trustRequired) {
            console.warn(`UNVERIFIED: ${worktree} requires checkout trust.`);
            return null;
          }
          const selection = selectedExecutable(
            info,
            savedExecutable(repository, worktree, bundle, legacyImageMigration),
            global,
            bundle.executable,
          );
          return { worktree, vault: info.path, ...selection };
        } catch {
          console.warn(`UNVERIFIED: ${worktree} could not resolve its selected executable.`);
          return null;
        }
      }),
    )
  ).filter(Boolean);

  const deadline = performance.now() + waitSeconds * 1000;
  let mismatches = 0;
  while (pending.length) {
    refreshBundle(bundle);
    const secondsLeft = Math.min(1, Math.max(0.1, (deadline - performance.now()) / 1000));
    const results = await Promise.all(
      pending.map((selection) => check(selection, bundle, secondsLeft)),
    );
    const expired = performance.now() >= deadline;
    pending = pending.filter((_, index) => {
      const { state, message } = results[index];
      if (state !== "OK" && state !== "CONFLICT" && !expired) return true;
      if (state === "OK") console.log(`${state}: ${message}`);
      else console.warn(`${state}: ${message}`);
      if (state === "MISMATCH") mismatches++;
      return false;
    });
    if (pending.length) await sleep(Math.min(200, Math.max(0, deadline - performance.now())));
  }
  if (mismatches)
    console.error(`${mismatches} restored vault(s) are still serving the wrong headless build.`);
  return mismatches ? 1 : 0;
}

const [dataDir, staged, timeout, os = process.platform === "linux" ? "Linux" : "", bundleId] =
  process.argv.slice(2);
try {
  const waitSeconds = Number(timeout);
  if (!Number.isFinite(waitSeconds) || waitSeconds < 0) {
    throw new Error("APP_VAULT_VERIFY_SECONDS must be a non-negative number");
  }
  process.exitCode = await verify(resolve(dataDir), resolve(staged), waitSeconds, os, bundleId);
} catch (error) {
  console.warn(`UNVERIFIED: restored vaults could not be checked (${error.message}).`);
  process.exitCode = 1;
}
