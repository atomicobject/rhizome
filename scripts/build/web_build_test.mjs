import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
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

function createFakeRunner(root) {
  const calls = [];
  const runner = async (command, args) => {
    calls.push({ command, args });
    if (command.endsWith("openapi-typescript")) {
      const outIdx = args.indexOf("-o");
      const spec = readFileSync(join(root, "pkg/app/web/openapi.yaml"), "utf8");
      writeFileSync(args[outIdx + 1], `// generated from ${spec.trim()}\n`);
    } else if (command.endsWith("vite")) {
      if (args.includes("vite.kit.config.ts")) {
        write(root, "pkg/app/web/assets/dist/kit/v1/boot.js", "boot");
        write(root, "pkg/app/web/assets/dist/bundled-views/view.tsx", "view");
      } else {
        write(root, "pkg/app/web/assets/dist/index.html", "<html>built</html>");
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
  assert.deepEqual(second, { deps: false, licenses: false, api: false, assets: false });
  assert.equal(calls.length, 0);

  // Editing a test file does not invalidate the production asset build.
  write(root, "web/src/main.test.tsx", "test('updated', () => {});");
  const afterTestEdit = await runWebBuild(root, { runner });
  assert.deepEqual(afterTestEdit, { deps: false, licenses: false, api: false, assets: false });
  assert.equal(calls.length, 0);

  // Editing a starter view invalidates only assets (Tailwind kit stylesheet input).
  write(root, "pkg/app/cli/init/templates/starters/demo/module/views/v.tsx", "view2");
  const afterStarterViewEdit = await runWebBuild(root, { runner });
  assert.deepEqual(afterStarterViewEdit, { deps: false, licenses: false, api: false, assets: true });

  // Editing openapi.yaml invalidates api and assets (since generated.ts changed).
  write(root, "pkg/app/web/openapi.yaml", "openapi: 3.1.0\n");
  const afterOpenapiEdit = await runWebBuild(root, { runner });
  assert.deepEqual(afterOpenapiEdit, { deps: false, licenses: false, api: true, assets: true });

  // Deleting .web-build (make clean-web) invalidates assets.
  rmSync(join(root, "pkg/app/web/assets/dist/.web-build"));
  const afterCleanWeb = await runWebBuild(root, { runner });
  assert.deepEqual(afterCleanWeb, { deps: false, licenses: false, api: false, assets: true });

  // Hand-editing generated.ts invalidates api.
  write(root, "web/src/api/generated.ts", "// tampered\n");
  const afterTamper = await runWebBuild(root, { runner });
  assert.deepEqual(afterTamper, { deps: false, licenses: false, api: true, assets: false });

  // Changing a license notice invalidates only licenses.
  write(root, "licenses/go/mod/LICENSE", "Apache-2.0");
  const afterLicenseEdit = await runWebBuild(root, { runner });
  assert.deepEqual(afterLicenseEdit, { deps: false, licenses: true, api: false, assets: false });

  // --force reruns all steps.
  const forced = await runWebBuild(root, { force: true, runner });
  assert.deepEqual(forced, { deps: true, licenses: true, api: true, assets: true });
});
