import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";
import { test } from "node:test";
import { runWebBuild } from "./web_build.mjs";

function write(root, rel, content) {
  const full = join(root, rel);
  mkdirSync(dirname(full), { recursive: true });
  writeFileSync(full, content);
}

function createFixture(t) {
  const root = mkdtempSync(join(tmpdir(), "rzm-web-build-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  write(root, "web/package.json", '{"name":"web"}');
  write(root, "web/package-lock.json", '{"lockfileVersion":3}');
  write(root, "web/node_modules/.package-lock.json", '{"lockfileVersion":3}');
  const binExt = process.platform === "win32" ? ".cmd" : "";
  for (const tool of ["vite", "openapi-typescript", "oxfmt"]) {
    write(root, `web/node_modules/.bin/${tool}${binExt}`, "# stub");
  }
  write(root, "web/.oxfmtrc.json", "{}");
  write(root, "web/index.html", "<html></html>");
  write(root, "web/tsconfig.json", "{}");
  write(root, "web/vite.config.ts", "");
  write(root, "web/vite.kit.config.ts", "");
  write(root, "web/kitStylesheet.ts", "");
  write(root, "web/themeBootstrap.ts", "");
  write(root, "web/src/main.tsx", "export const v = 1;");
  write(root, "web/src/main.test.tsx", "test('v', () => {});");
  write(root, "web/kit/index.tsx", "export const k = 1;");
  write(root, "web/bundled-views/view.tsx", "export const b = 1;");
  write(root, "web/public/third-party-licenses.txt", "notices");
  write(root, "pkg/app/web/openapi.yaml", "openapi: 3.0.0\n");
  write(root, "pkg/viewscript/importmap.json", "{}");
  write(root, "pkg/app/cli/init/templates/starters/demo/module/views/v.tsx", "view");
  write(root, "scripts/licenses/generate.py", "# stub");
  write(root, "vendor/modules.txt", "# modules");
  write(root, "THIRD_PARTY_LICENSES.md", "# licenses");
  write(root, "licenses/go/mod/LICENSE", "MIT");
  return root;
}

function toolName(command) {
  return basename(command).replace(/\.cmd$/i, "");
}

function createFakeRunner(root) {
  const calls = [];
  const runner = async (command, args) => {
    calls.push({ command, args });
    const tool = toolName(command);
    if (tool === "npm") {
      const lock = readFileSync(join(root, "web/package-lock.json"), "utf8");
      write(root, "web/node_modules/.package-lock.json", lock);
      const binExt = process.platform === "win32" ? ".cmd" : "";
      for (const name of ["vite", "openapi-typescript", "oxfmt"]) {
        write(root, `web/node_modules/.bin/${name}${binExt}`, "# stub");
      }
    } else if (tool === "openapi-typescript") {
      const outIdx = args.indexOf("-o");
      const spec = readFileSync(join(root, "pkg/app/web/openapi.yaml"), "utf8");
      writeFileSync(args[outIdx + 1], `// generated from ${spec.trim()}\n`);
    } else if (tool === "vite") {
      if (args.includes("vite.kit.config.ts")) {
        write(root, "pkg/app/web/assets/dist/kit/v1/boot.js", "boot");
        write(root, "pkg/app/web/assets/dist/bundled-views/view.tsx", "view");
      } else {
        write(root, "pkg/app/web/assets/dist/index.html", "<html>built</html>");
        write(root, "pkg/app/web/assets/dist/assets/app-abc.js", "console.log('app');");
      }
    }
  };
  return { calls, runner };
}

test("web_build caches all steps and only reruns invalidated steps", async (t) => {
  const root = createFixture(t);
  const { calls, runner } = createFakeRunner(root);

  const first = await runWebBuild(root, { runner });
  assert.deepEqual(first, { deps: true, licenses: true, api: true, assets: true });
  assert.ok(calls.length >= 5);

  calls.length = 0;
  const second = await runWebBuild(root, { runner });
  assert.deepEqual(second, { deps: false, licenses: true, api: false, assets: false });
  assert.equal(calls.length, 1);

  // Editing a test file does not invalidate the production asset build.
  write(root, "web/src/main.test.tsx", "test('updated', () => {});");
  const afterTestEdit = await runWebBuild(root, { runner });
  assert.deepEqual(afterTestEdit, { deps: false, licenses: true, api: false, assets: false });

  // Editing a starter view invalidates only assets (Tailwind kit stylesheet input).
  write(root, "pkg/app/cli/init/templates/starters/demo/module/views/v.tsx", "view2");
  const afterStarterViewEdit = await runWebBuild(root, { runner });
  assert.deepEqual(afterStarterViewEdit, { deps: false, licenses: true, api: false, assets: true });

  // Deleting a JS chunk in dist invalidates assets even when index.html and boot.js remain.
  rmSync(join(root, "pkg/app/web/assets/dist/assets/app-abc.js"));
  const afterDeletedChunk = await runWebBuild(root, { runner });
  assert.deepEqual(afterDeletedChunk, { deps: false, licenses: true, api: false, assets: true });

  // Switching branches and installing another lockfile into node_modules invalidates deps.
  write(root, "web/node_modules/.package-lock.json", '{"lockfileVersion":3,"branch":"other"}');
  const afterBranchLockDrift = await runWebBuild(root, { runner });
  assert.deepEqual(afterBranchLockDrift, { deps: true, licenses: true, api: false, assets: false });

  // Deleting an installed build tool binary invalidates deps even when lockfiles match.
  const binExt = process.platform === "win32" ? ".cmd" : "";
  rmSync(join(root, `web/node_modules/.bin/vite${binExt}`));
  const afterMissingTool = await runWebBuild(root, { runner });
  assert.deepEqual(afterMissingTool, { deps: true, licenses: true, api: false, assets: false });

  // Editing openapi.yaml invalidates api and assets (since generated.ts changed).
  write(root, "pkg/app/web/openapi.yaml", "openapi: 3.1.0\n");
  const afterOpenapiEdit = await runWebBuild(root, { runner });
  assert.deepEqual(afterOpenapiEdit, { deps: false, licenses: true, api: true, assets: true });

  // Deleting .web-build (make clean-web) invalidates assets.
  rmSync(join(root, "pkg/app/web/assets/dist/.web-build"));
  const afterCleanWeb = await runWebBuild(root, { runner });
  assert.deepEqual(afterCleanWeb, { deps: false, licenses: true, api: false, assets: true });

  // Hand-editing generated.ts invalidates api.
  write(root, "web/src/api/generated.ts", "// tampered\n");
  const afterTamper = await runWebBuild(root, { runner });
  assert.deepEqual(afterTamper, { deps: false, licenses: true, api: true, assets: false });

  // --force reruns all steps.
  const forced = await runWebBuild(root, { force: true, runner });
  assert.deepEqual(forced, { deps: true, licenses: true, api: true, assets: true });
});
