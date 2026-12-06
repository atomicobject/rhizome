import assert from "node:assert/strict";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  statSync,
  utimesSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";
import { test } from "node:test";
import { buildDesktopFrontend } from "./build-frontend.mjs";
import { copyFileIfChanged } from "./build-rzm.mjs";
import { desktopTeamAPIOriginAsync } from "./team-api-origin.mjs";

function toolName(command) {
  return basename(command).replace(/\.cmd$/i, "");
}

function write(root, rel, content) {
  const full = join(root, rel);
  mkdirSync(dirname(full), { recursive: true });
  writeFileSync(full, content);
}

test("buildDesktopFrontend caches hits and preserves mtimes of byte-identical outputs", async (t) => {
  const repo = mkdtempSync(join(tmpdir(), "rzm-desktop-fe-"));
  t.after(() => rmSync(repo, { recursive: true, force: true }));
  const dir = join(repo, "desktop");
  write(repo, "web/src/tokens.css", ":root { --a: 1; }");
  write(repo, "web/src/markdown.css", ".md {}");
  write(repo, "web/src/lib/themes.ts", "export const THEMES = [];");
  write(dir, "index.html", "<html></html>");
  write(dir, "package.json", '{"name":"desktop"}');
  write(dir, "package-lock.json", '{"lockfileVersion":3}');
  write(dir, "tsconfig.json", "{}");
  write(dir, "vite.config.ts", "");
  write(dir, "src/main.tsx", "export const app = 1;");
  write(dir, "src/main.test.tsx", "test('app', () => {});");

  let runs = 0;
  const runner = async (command, args) => {
    runs++;
    if (toolName(command) === "vite") {
      const outDir = args[args.indexOf("--outDir") + 1];
      const mainSrc = readFileSync(join(dir, "src/main.tsx"), "utf8");
      const tokens = readFileSync(join(repo, "web/src/tokens.css"), "utf8");
      write(outDir, "index.html", "<html>shell</html>");
      write(outDir, "assets/app.js", `// ${mainSrc} ${tokens}`);
    }
  };

  assert.equal(await buildDesktopFrontend(dir, { runner }), true);
  assert.equal(runs, 2);

  runs = 0;
  assert.equal(await buildDesktopFrontend(dir, { runner }), false);
  assert.equal(runs, 0);

  // Set an old mtime on dist/assets/app.js, then edit only a test file:
  // tsc + vite rerun, but dist/assets/app.js keeps its old mtime because bytes match.
  const assetPath = join(dir, "dist/assets/app.js");
  const past = new Date("2025-01-01T00:00:00Z");
  utimesSync(assetPath, past, past);
  write(dir, "src/main.test.tsx", "test('app updated', () => {});");

  assert.equal(await buildDesktopFrontend(dir, { runner }), true);
  assert.equal(runs, 2);
  assert.equal(statSync(assetPath).mtimeMs, past.getTime());

  // Editing web/src/tokens.css invalidates the desktop frontend cache.
  write(repo, "web/src/tokens.css", ":root { --a: 2; }");
  assert.equal(await buildDesktopFrontend(dir, { runner }), true);
  assert.match(readFileSync(assetPath, "utf8"), /--a: 2/);

  // Editing main.tsx changes the built output bytes and updates dist/assets/app.js.
  write(dir, "src/main.tsx", "export const app = 2;");
  assert.equal(await buildDesktopFrontend(dir, { runner }), true);
  assert.match(readFileSync(assetPath, "utf8"), /app = 2/);

  // Deleting dist/index.html invalidates the cache.
  rmSync(join(dir, "dist/index.html"));
  assert.equal(await buildDesktopFrontend(dir, { runner }), true);
});

test("buildDesktopFrontend waits for vite before cleaning staging dir on tsc failure", async (t) => {
  const repo = mkdtempSync(join(tmpdir(), "rzm-desktop-fe-fail-"));
  t.after(() => rmSync(repo, { recursive: true, force: true }));
  const dir = join(repo, "desktop");
  write(dir, "index.html", "<html></html>");
  write(dir, "src/main.tsx", "export const app = 1;");

  let viteFinished = false;
  const stageDir = join(dir, "node_modules/.cache/rzm-build/dist-stage");
  const runner = async (command, args) => {
    if (toolName(command) === "tsc") {
      throw new Error("type error");
    }
    const outDir = args[args.indexOf("--outDir") + 1];
    await new Promise((r) => setTimeout(r, 30));
    write(outDir, "index.html", "<html>late</html>");
    viteFinished = true;
  };

  await assert.rejects(() => buildDesktopFrontend(dir, { runner }), /type error/);
  assert.equal(viteFinished, true);
  assert.equal(existsSync(stageDir), false);
});

test("copyFileIfChanged avoids overwriting identical sidecars", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "rzm-copy-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const src = join(dir, "src-bin");
  const dest = join(dir, "out/dest-bin");
  writeFileSync(src, "binary-payload-v1");

  assert.equal(copyFileIfChanged(src, dest, 0o755), true);
  const past = new Date("2025-01-01T00:00:00Z");
  utimesSync(dest, past, past);

  assert.equal(copyFileIfChanged(src, dest, 0o755), false);
  assert.equal(statSync(dest).mtimeMs, past.getTime());

  writeFileSync(src, "binary-payload-v2");
  assert.equal(copyFileIfChanged(src, dest, 0o755), true);
  assert.equal(readFileSync(dest, "utf8"), "binary-payload-v2");
});

test("desktopTeamAPIOriginAsync discovers and validates asynchronously", async () => {
  assert.equal(
    await desktopTeamAPIOriginAsync({}, async () => "https://Team.Example.test:443/\n"),
    "https://team.example.test",
  );
  assert.equal(
    await desktopTeamAPIOriginAsync(
      { RZM_DESKTOP_TEAM_API_ORIGIN: "http://127.0.0.1:8787" },
      async () => {
        throw new Error("must not discover when override is set");
      },
    ),
    "http://127.0.0.1:8787",
  );
});
