import assert from "node:assert/strict";
import { join } from "node:path";
import { test } from "node:test";
import { chromium, expect } from "@playwright/test";

const origin = "https://cloud.invalid";

const vault = { id: "a", name: "Handbook", path: "team/handbook", branch: "main", chat: false };

const other = { ...vault, id: "b", name: "Design", path: "team/design" };

const me = { email: "reader@example.org", login: "reader", linked: true, chatAvailable: true };

const repo = { id: 42, path: "team/notes", private: true, defaultBranch: "main" };

const note = { handle: "opaque", path: "docs/week.md" };

const content = '<img src="https://external.invalid/" onerror="alert(1)"> [[week]]';

const answer = "[open](javascript:alert(1))";

async function visit(t, handle) {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 360, height: 780 } });
  page.setDefaultTimeout(4000);
  const failures = [];
  page.on("pageerror", (e) => failures.push(e.message));
  page.on("console", (m) => {
    if (m.text().includes("Content Security Policy")) failures.push(m.text());
  });
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;

    try {
      assert.equal(url.origin, origin);

      if (path === "/" || path.startsWith("/assets/"))
        return await route.fulfill({
          path: join(import.meta.dirname, "dist", path === "/" ? "index.html" : path),
          headers: {
            "Content-Security-Policy":
              "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'",
          },
        });

      if (request.method() === "POST") {
        assert.equal(request.headers()["content-type"], "application/json");
        assert.equal(request.headers().origin, origin);
      }

      const reply = await handle(path, request.postDataJSON());

      if (reply !== undefined) return await route.fulfill(reply);

      if (path === "/api/me") return await route.fulfill({ json: me });

      if (path === "/api/vaults") return await route.fulfill({ json: { vaults: [vault, other] } });

      if (path.endsWith("/status"))
        return await route.fulfill({ json: { generation: 1, revision: "12345678", stale: false } });
      throw new Error("Unexpected request " + path);
    } catch (error) {
      failures.push(error.message);
      await route.abort();
    }
  });
  t.after(() => assert.deepEqual(failures, []));
  await page.goto(origin);

  return page;
}

const button = (page, name) => page.getByRole("button", { name, exact: true });

async function read(page) {
  await expect(button(page, "Enable chat")).toBeVisible();
  await page.keyboard.press("Meta+k");
  await page.getByRole("combobox", { name: "Search notes" }).fill("week");
  await page.getByRole("option", { name: /week.md/ }).click();
}

test("AO sign-in, GitHub linking, add a branch, remove it and sign out", async (t) => {
  let session = "out";

  const page = await visit(t, (path, body) => {
    if (path === "/api/me")
      return session === "out"
        ? { status: 401 }
        : { json: { ...me, linked: session === "linked" } };

    if (path === "/api/repositories") return { json: { repositories: [repo] } };

    if (path === "/api/repositories/42/branches")
      return { json: { branches: ["main", "release"] } };

    if (path === "/api/vaults" && body) {
      assert.deepEqual(body, { repoId: 42, branch: "release", name: "Updates" });

      return { json: { ...vault, id: "c", path: repo.path, name: body.name, branch: body.branch } };
    }

    if (path === "/api/vaults/c/remove") {
      assert.deepEqual(body, {});

      return { json: { ok: true } };
    }

    if (path === "/auth/logout") {
      assert.deepEqual(body, {});
      session = "out";

      return { status: 303, headers: { location: "/" } };
    }
  });

  await expect(page.getByRole("link")).toHaveAttribute("href", "/auth/google");
  session = "signed";
  await page.reload();
  await expect(page.getByRole("link")).toHaveAttribute("href", "/auth/github");
  session = "linked";
  await page.reload();
  await button(page, "Account").click();
  await button(page, "Appearance").click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  assert.ok(await dialog.evaluate((element) => element.scrollWidth <= element.clientWidth));
  await button(page, "Dark").click();
  await expect(page.locator("html")).toHaveAttribute("data-appearance", "dark");
  await page.keyboard.press("Escape");
  await button(page, "Add vault").click();
  await page.getByRole("button", { name: /team.*notes/ }).click();
  await page.getByLabel("Branch").selectOption("release");
  await page.getByLabel("Vault name").fill("Updates");
  await button(page.getByRole("dialog"), "Add vault").click();
  await expect(page.getByRole("heading", { name: "Updates" })).toBeVisible();
  await button(page, "My vaults").click();
  await button(page, "Options for Updates").click();
  await button(page, "Remove from list").click();
  await button(page.getByRole("dialog"), "Remove from list").click();
  await expect(button(page, "Updates")).toHaveCount(0);
  await button(page, "Account").click();
  await button(page, "Sign out").click();
  await expect(page.getByRole("link")).toHaveAttribute("href", "/auth/google");
});

test("inert note and single-turn answer, consent, generation rollover and revoked access", async (t) => {
  let generation = 1;
  let revoked = false;

  const page = await visit(t, (path, body) => {
    if (path.endsWith("/status"))
      return revoked
        ? { status: 403 }
        : { json: { generation, revision: "rev" + generation, stale: false } };

    if (path.endsWith("/search")) {
      assert.deepEqual(body, { generation, query: "week" });

      return { json: { generation, results: [note] } };
    }

    if (path.endsWith("/read")) {
      assert.deepEqual(body, { generation, handle: note.handle });

      return { json: { generation, content } };
    }

    if (path === "/api/vaults/a/consent") return { json: { ...vault, chat: body.enabled } };

    if (path === "/api/vaults/a/chat") {
      assert.deepEqual(body, { generation, handle: note.handle, question: "What changed?" });

      return { json: { generation, answer } };
    }
  });

  await button(page, vault.name).click();
  await read(page);
  await expect(page.getByText(content)).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await button(page, "Enable chat").click();
  await page.getByRole("textbox").fill("What changed?");
  await button(page, "Ask Sol").click();
  await expect(page.getByText(answer)).toBeVisible();
  await expect(page.locator("main img, main a")).toHaveCount(0);
  await button(page, "Disable chat").click();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  generation++;
  await expect(page.getByText("rev2")).toBeVisible({ timeout: 8000 });
  await expect(page.getByText(content)).toHaveCount(0);
  await read(page);
  await expect(page.getByText(content)).toBeVisible();
  revoked = true;
  await expect(page.getByRole("alert")).toBeVisible({ timeout: 8000 });
  await expect(page.getByText(content)).toHaveCount(0);
});

test(
  "switching vaults discards in-flight reads and a wrong generation never renders",
  { timeout: 15000 },
  async (t) => {
    const pending = Promise.withResolvers();
    const started = Promise.withResolvers();

    const page = await visit(t, async (path) => {
      if (path.endsWith("/search")) return { json: { generation: 1, results: [note] } };

      if (path === "/api/vaults/a/read") {
        started.resolve();
        await pending.promise;

        return { json: { generation: 1, content } };
      }

      if (path === "/api/vaults/b/read") return { json: { generation: 2, content } };
    });

    await button(page, vault.name).click();
    await read(page);
    await expect(page.getByText("Opening note…")).toBeVisible();
    await started.promise;
    await page.keyboard.press("Meta+o");
    await page.getByRole("option", { name: /Design/ }).click();
    await expect(page.getByRole("heading", { name: "Design" })).toBeVisible();
    pending.resolve();
    await expect(page.getByText("Search for a note to read it here.")).toBeVisible();
    const reload = page.waitForRequest("**/b/status");
    await read(page);
    await reload;
    await expect(page.getByText("Search for a note to read it here.")).toBeVisible();
    await expect(page.getByText(content)).toHaveCount(0);
  },
);

test(
  "chat in flight cannot follow a vault switch and an expired session clears the reader",
  { timeout: 15000 },
  async (t) => {
    const waiting = Promise.withResolvers();
    const started = Promise.withResolvers();
    let expired = false;

    const page = await visit(t, async (path, body) => {
      if (path.endsWith("/search"))
        return expired ? { status: 401 } : { json: { generation: 1, results: [note] } };

      if (path.endsWith("/read")) return { json: { generation: 1, content } };

      if (path === "/api/vaults/a/consent") {
        assert.deepEqual(body, { enabled: true });

        return { json: { ...vault, chat: true } };
      }

      if (path === "/api/vaults/a/chat") {
        started.resolve();
        await waiting.promise;

        return { json: { generation: 1, answer } };
      }
    });

    await button(page, vault.name).click();
    await read(page);
    await button(page, "Enable chat").click();
    await page.getByRole("textbox").fill("Which week?");
    await button(page, "Ask Sol").click();
    await started.promise;
    await button(page, "Switch vault").click();
    await page.getByRole("option", { name: /Design/ }).click();
    waiting.resolve();
    await read(page);
    await expect(page.getByText(content)).toBeVisible();
    await expect(page.getByText(answer)).toHaveCount(0);
    await expect(page.getByRole("textbox")).toHaveCount(0);
    expired = true;
    await page.keyboard.press("Control+k");
    await page.getByRole("combobox", { name: "Search notes" }).fill("next");
    await expect(page.getByRole("link")).toHaveAttribute("href", "/auth/google");
    await expect(page.getByText(content)).toHaveCount(0);
    await expect(button(page, "Switch vault")).toHaveCount(0);
  },
);

test("a conflict clears the selected note until a fresh index is available", async (t) => {
  let stale = false;

  const page = await visit(t, (path) => {
    if (path.endsWith("/status"))
      return {
        json: { generation: 1, revision: "one", stale, reason: stale ? "Updating index" : "" },
      };

    if (path.endsWith("/search")) {
      if (stale) return { status: 409 };

      return { json: { generation: 1, results: [note] } };
    }

    if (path.endsWith("/read")) return { json: { generation: 1, content } };
  });

  await button(page, vault.name).click();
  await read(page);
  await expect(page.getByText(content)).toBeVisible();
  stale = true;
  await page.keyboard.press("Meta+k");
  await page.getByRole("combobox", { name: "Search notes" }).fill("week");
  await expect(page.getByText("Updating index")).toBeVisible();
  await expect(page.getByText(content)).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(button(page, "Enable chat")).toHaveCount(0);
});
