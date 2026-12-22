import assert from "node:assert/strict";
import { join } from "node:path";
import { after, test } from "node:test";
import { chromium, webkit, expect } from "@playwright/test";

const origin = "https://cloud.invalid";

const vault = { id: "a", name: "Handbook", path: "team/handbook", branch: "main", chat: false };

const other = { ...vault, id: "b", name: "Design", path: "team/design" };

const me = { email: "reader@example.org", login: "reader", linked: true, chatAvailable: true };

const repo = { id: 42, path: "team/notes", private: true, defaultBranch: "main" };

const stableId = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";

const stable = "s_" + stableId;

const note = { handle: "n_" + "1".repeat(32) + "_" + stableId, path: "docs/week.md" };

const otherStableId = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

const otherStable = "s_" + otherStableId;

const otherNote = { handle: "n_" + "2".repeat(32) + "_" + otherStableId, path: "docs/plan.md" };

const content = '<img src="https://external.invalid/" onerror="alert(1)"> [[week]]';

const answer = "[open](javascript:alert(1))";

// One browser per engine for the file; each test gets its own context.
const browsers = new Map();

after(() => Promise.all([...browsers.values()].map(async (browser) => (await browser).close())));

async function visit(t, handle, engine = chromium) {
  if (!browsers.has(engine)) browsers.set(engine, engine.launch());

  const context = await (
    await browsers.get(engine)
  ).newContext({
    hasTouch: true,
    isMobile: true,
    viewport: { width: 360, height: 780 },
  });

  t.after(() => context.close());
  const page = await context.newPage();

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
              "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; form-action 'self'",
          },
        });

      if (request.method() === "POST") {
        assert.equal(request.headers()["content-type"], "application/json");
        assert.equal(request.headers().origin, origin);
      }

      const reply = await handle(path, request.postDataJSON());

      if (reply !== undefined) return await route.fulfill(reply);

      if (path.endsWith("/browse"))
        return await route.fulfill({
          json: { generation: request.postDataJSON().generation, results: [], next: 0 },
        });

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

test(
  "inert note and single-turn answer, consent, authorized refresh preserves stable selection, 404 removed state and revoked access",
  { timeout: 20000 },
  async (t) => {
    let generation = 1;
    let revoked = false;
    let searchCount = 0;

    const bodies = {
      1: content,
      2: "# Renamed Week\n\nUpdated body",
      3: "Plain updated note without heading",
    };

    const page = await visit(t, (path, body) => {
      if (path.endsWith("/status"))
        return revoked
          ? { status: 403 }
          : { json: { generation, revision: "rev" + generation, stale: false } };

      if (path.endsWith("/search")) {
        searchCount++;

        if (body.query === "plan") {
          assert.deepEqual(body, { generation, query: "plan" });

          return { json: { generation, results: [otherNote] } };
        }

        assert.deepEqual(body, { generation, query: "week" });

        return { json: { generation, results: [note] } };
      }

      if (path.endsWith("/read")) {
        if (body.handle === otherStable) {
          assert.deepEqual(body, { generation, handle: otherStable });

          return { json: { generation, content: "Plan content" } };
        }

        assert.deepEqual(body, { generation, handle: stable });

        if (generation === 4) return { status: 404 };

        return { json: { generation, content: bodies[generation] } };
      }

      if (path === "/api/vaults/a/consent") return { json: { ...vault, chat: body.enabled } };

      if (path === "/api/vaults/a/chat") {
        assert.equal(body.generation, generation);
        assert.equal(body.handle, stable);

        return {
          json: {
            generation,
            answer: generation === 1 ? answer : "Gen 2 answer",
          },
        };
      }
    });

    // A fake clock lets the 5 s status refresh below fire without waiting for it.
    await page.clock.install();
    await button(page, vault.name).click();
    await read(page);
    await expect(page.getByRole("heading", { name: "docs/week.md" })).toBeVisible();
    await expect(page.getByText(content)).toBeVisible();
    await expect(page.getByRole("textbox")).toHaveCount(0);
    await button(page, "Enable chat").click();
    await page.getByRole("textbox").fill("What changed?");
    await button(page, "Ask Sol").click();
    await expect(page.getByText(answer)).toBeVisible();
    await expect(page.locator("main img, main a")).toHaveCount(0);

    // Authorized 5s status refresh advances generation: preserves s_ selection, re-fetches bytes, clears stale label/chat.
    const searchesBeforeRefresh = searchCount;
    generation = 2;
    await page.clock.fastForward(5000);
    await expect(page.getByText("rev2")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Renamed Week" })).toBeVisible();
    await expect(page.getByText("Updated body")).toBeVisible();
    await expect(page.getByText("docs/week.md")).toHaveCount(0);
    await expect(page.getByText(content)).toHaveCount(0);
    await expect(page.getByText(answer)).toHaveCount(0);
    assert.equal(searchCount, searchesBeforeRefresh);

    // Follow-up chat on refreshed generation sends s_ handle for generation 2.
    await page.getByRole("textbox").fill("Still current?");
    await button(page, "Ask Sol").click();
    await expect(page.getByText("Gen 2 answer")).toBeVisible();

    // Revision without a Markdown H1 clears previous heading and shows missing label state.
    generation = 3;
    await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
    await expect(page.getByText("rev3")).toBeVisible();
    await expect(page.getByText("Plain updated note without heading")).toBeVisible();
    await expect(page.getByText("Note path unavailable for this revision.")).toBeVisible();
    await expect(page.getByText("Renamed Week")).toHaveCount(0);
    await expect(page.getByText("docs/week.md")).toHaveCount(0);
    await expect(page.getByText("Gen 2 answer")).toHaveCount(0);

    // Deleted note returns 404 -> removed state without blocking the vault.
    generation = 4;
    await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
    await expect(page.getByText("rev4")).toBeVisible();
    await expect(
      page.getByText("This note is no longer available in this revision."),
    ).toBeVisible();
    await expect(page.getByText("Plain updated note without heading")).toHaveCount(0);
    await expect(page.getByRole("textbox")).toHaveCount(0);

    // Vault remains browsable after note 404.
    await page.keyboard.press("Meta+k");
    await page.getByRole("combobox", { name: "Search notes" }).fill("plan");
    await page.getByRole("option", { name: /plan.md/ }).click();
    await expect(page.getByRole("heading", { name: "docs/plan.md" })).toBeVisible();
    await expect(page.getByText("Plan content")).toBeVisible();

    // Disable chat still works.
    await button(page, "Disable chat").click();
    await expect(page.getByRole("textbox")).toHaveCount(0);

    // Revoked access clears content, chat and selection even after Retry.
    revoked = true;
    await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
    await expect(page.getByRole("alert")).toBeVisible();
    await expect(page.getByText("Plan content")).toHaveCount(0);
    revoked = false;
    await button(page, "Retry").click();
    await expect(page.getByText("Search for a note to read it here.")).toBeVisible();
    await expect(page.getByText("Plan content")).toHaveCount(0);
  },
);

test(
  "switching vaults discards in-flight reads and a wrong generation never renders",
  { timeout: 15000 },
  async (t) => {
    const pending = Promise.withResolvers();
    const started = Promise.withResolvers();
    let bReads = 0;

    const page = await visit(t, async (path, body) => {
      if (path.endsWith("/search")) return { json: { generation: 1, results: [note] } };

      if (path === "/api/vaults/a/read") {
        assert.deepEqual(body, { generation: 1, handle: stable });
        started.resolve();
        await pending.promise;

        return { json: { generation: 1, content } };
      }

      if (path === "/api/vaults/b/read") {
        assert.deepEqual(body, { generation: 1, handle: stable });
        bReads++;

        return { json: { generation: 2, content } };
      }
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
    assert.equal(bReads, 1);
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

      if (path.endsWith("/read")) {
        assert.deepEqual(body, { generation: 1, handle: stable });

        return { json: { generation: 1, content } };
      }

      if (path === "/api/vaults/a/consent") {
        assert.deepEqual(body, { enabled: true });

        return { json: { ...vault, chat: true } };
      }

      if (path === "/api/vaults/a/chat") {
        assert.deepEqual(body, { generation: 1, handle: stable, question: "Which week?" });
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

test("a 409 conflict hides stale content while updating and recovers selection on the new generation", async (t) => {
  let generation = 1;
  let revision = "one";
  let stale = false;

  const page = await visit(t, (path, body) => {
    if (path.endsWith("/status"))
      return {
        json: { generation, revision, stale, reason: stale ? "Updating index" : "" },
      };

    if (path.endsWith("/search")) {
      if (stale) return { status: 409 };

      return { json: { generation, results: [note] } };
    }

    if (path.endsWith("/read")) {
      assert.deepEqual(body, { generation, handle: stable });

      return {
        json: {
          generation,
          content: generation === 1 ? content : "# Fresh Week\n\nRecovered bytes",
        },
      };
    }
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

  // When the fresh generation arrives, selection recovers with s_ handle and no stale label.
  generation = 2;
  revision = "two";
  stale = false;
  await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
  await expect(page.getByText("two")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Fresh Week" })).toBeVisible();
  await expect(page.getByText("Recovered bytes")).toBeVisible();
  await expect(page.getByText("docs/week.md")).toHaveCount(0);
  await expect(page.getByText(content)).toHaveCount(0);
});

test("409 on chat refreshes status without leaking prior generation bytes and logout clears reader", async (t) => {
  let generation = 1;
  let loggedOut = false;
  const gen2ReadPending = Promise.withResolvers();
  const gen2ReadStarted = Promise.withResolvers();

  const page = await visit(t, async (path, body) => {
    if (path === "/api/me") return loggedOut ? { status: 401 } : { json: me };

    if (path.endsWith("/status"))
      return { json: { generation, revision: "rev" + generation, stale: false } };

    if (path.endsWith("/search")) return { json: { generation, results: [note] } };

    if (path.endsWith("/read")) {
      assert.deepEqual(body, { generation, handle: stable });

      if (generation === 2) {
        gen2ReadStarted.resolve();
        await gen2ReadPending.promise;

        return { json: { generation: 2, content: "# Gen 2 Title\n\nGen 2 body" } };
      }

      return { json: { generation: 1, content } };
    }

    if (path === "/api/vaults/a/consent") return { json: { ...vault, chat: body.enabled } };

    if (path === "/api/vaults/a/chat") {
      if (body.generation === 1 && generation === 2) return { status: 409 };

      return { json: { generation, answer } };
    }

    if (path === "/auth/logout") {
      loggedOut = true;

      return { status: 303, headers: { location: "/" } };
    }
  });

  await button(page, vault.name).click();
  await read(page);
  await button(page, "Enable chat").click();
  await page.getByRole("textbox").fill("Before update?");
  await button(page, "Ask Sol").click();
  await expect(page.getByText(answer)).toBeVisible();

  // Server rolls over before status poll; chat returns 409 and refreshes to gen 2.
  generation = 2;
  await page.getByRole("textbox").fill("After update?");
  await button(page, "Ask Sol").click();
  await gen2ReadStarted.promise;

  // While gen-2 read is pending, no gen-1 content, label, or chat answer leaks.
  await expect(page.getByText("Opening note…")).toBeVisible();
  await expect(page.getByText(content)).toHaveCount(0);
  await expect(page.getByText(answer)).toHaveCount(0);
  await expect(page.getByText("docs/week.md")).toHaveCount(0);

  gen2ReadPending.resolve();
  await expect(page.getByRole("heading", { name: "Gen 2 Title" })).toBeVisible();
  await expect(page.getByText("Gen 2 body")).toBeVisible();

  // Logout clears content, chat and selection.
  await button(page, "Account").click();
  await button(page, "Sign out").click();
  await expect(page.getByRole("link")).toHaveAttribute("href", "/auth/google");
  await expect(page.getByText("Gen 2 body")).toHaveCount(0);
  await expect(page.getByRole("textbox")).toHaveCount(0);
});

for (const engine of [chromium, webkit]) {
  test(
    engine.name() + " browses projected files, follows safe links and returns through history",
    { timeout: 30000 },
    async (t) => {
      const notes = [
        {
          handle: stable,
          path: note.path,
          title: "Week",
          collection: "Updates",
          links: [otherStable],
        },
        {
          handle: otherStable,
          path: otherNote.path,
          title: "Launch Plan",
          collection: "Projects",
          links: [],
          aliases: ["SPEC-0001"],
        },
      ];

      const longBody = [
        "Setext Intro",
        "============",
        "",
        "## Status",
        "",
        ...Array.from(
          { length: 45 },
          (_, i) => `Paragraph ${i + 1} with enough content to scroll.`,
        ),
        "",
        "**Ready** for [planning](plan.md). [[SPEC-0001|Open spec]] [jump](#status)",
        "",
        "![external](https://external.invalid/i.png) [outside](https://external.invalid/)",
        "",
        "<script>alert(1)</script>",
      ].join("\n");

      const page = await visit(
        t,
        (path, body) => {
          if (path.endsWith("/browse")) {
            assert.equal(body.generation, 1);

            return {
              json: {
                generation: 1,
                results: [notes[body.offset]],
                next: body.offset === 0 ? 1 : 0,
              },
            };
          }

          if (path.endsWith("/read"))
            return {
              json: {
                generation: 1,
                content: body.handle === stable ? longBody : "# Launch Plan\n\nShip on Monday.",
              },
            };
        },
        engine,
      );

      await page.setViewportSize({ width: 320, height: 568 });
      await button(page, vault.name).tap();
      await expect(page.getByRole("heading", { name: vault.name })).toBeVisible();
      await expect(page.getByText("Read-only")).toBeVisible();

      // Switch to the real desktop Sigma Graph view from the header view selector, then Back.
      await button(page, "Graph").tap();
      await expect(page.locator(".graph-surface")).toBeVisible();
      await page.goBack();
      await expect(page.getByRole("button", { name: /Week/ }).first()).toBeVisible();

      // Open the shared NotesLeftRail drawer, pin a collection, and open a file from FilesPanel.
      await button(page, "Show sidebar").tap();
      const drawer = page.getByRole("dialog", { name: "Navigation" });
      await expect(drawer.getByRole("region", { name: "Collections" })).toBeVisible();
      await expect(drawer.getByRole("navigation", { name: "Files" })).toBeVisible();

      // Shift+Tab from the newly focused drawer wraps inside it instead of escaping.
      await page.keyboard.press("Shift+Tab");
      assert.equal(await drawer.evaluate((el) => el.contains(document.activeElement)), true);

      await drawer.getByRole("button", { name: "Pin Updates" }).tap();
      await expect(drawer.getByRole("navigation", { name: "Pinned" })).toBeVisible();
      await drawer
        .getByRole("navigation", { name: "Files" })
        .getByRole("button", { name: "docs" })
        .tap();
      await drawer
        .getByRole("navigation", { name: "Files" })
        .getByRole("button", { name: "week" })
        .tap();
      await expect(drawer).toBeHidden();

      // No vault folder names or pinned collections leak into localStorage.
      const leaked = await page.evaluate(() =>
        Object.values(window.localStorage).some(
          (value) => value.includes("docs") || value.includes("Updates"),
        ),
      );

      assert.equal(leaked, false);

      // Rendered Markdown via desktop Markdown component stays strictly inert and resolves aliases.
      await expect(page.locator("article strong")).toHaveText("Ready");
      await expect(page.locator("article img, article a, article script")).toHaveCount(0);
      await expect(button(page, "Open spec")).toBeVisible();
      await expect(button(page, "jump")).toHaveCount(0);

      // NoteTabStrip shows the open note tab alongside pinned Home.
      const tablist = page.getByRole("tablist", { name: "Open notes" });
      await expect(tablist.getByRole("tab", { name: "Week" })).toHaveAttribute(
        "aria-selected",
        "true",
      );

      // Scroll down in the note, search & cancel via Back, then follow a link.
      const scroller = page.locator(".cloud-note-scroll");
      await scroller.evaluate((el) => {
        el.scrollTop = 600;
      });
      await page.getByRole("button", { name: /Search notes/ }).tap();
      await expect(page.getByRole("combobox", { name: "Search notes" })).toBeVisible();
      await page.goBack();
      await expect(page.getByRole("dialog")).toBeHidden();
      await expect(page.locator("article strong")).toHaveText("Ready");

      // Follow internal alias/link to Launch Plan and inspect Info, Outline, and Local Graph.
      await button(page, "Open spec").tap();
      await expect(page.getByText("Ship on Monday.")).toBeVisible();
      await expect(page.getByRole("heading", { name: /Backlinks/ })).toBeVisible();
      await button(page, "Show right pane").tap();
      const rightPane = page.getByRole("dialog", { name: "Note context" });
      await expect(rightPane).toBeVisible();

      // Focus moved into the overlay, so Escape closes it and restores focus.
      assert.equal(await rightPane.evaluate((el) => el.contains(document.activeElement)), true);
      await page.keyboard.press("Escape");
      await expect(rightPane).toBeHidden();

      // Reopen right pane, verify Outline + Local Graph, then navigate via Backlink inside overlay.
      await button(page, "Show right pane").tap();
      await expect(rightPane).toBeVisible();
      await rightPane.getByRole("tab", { name: "Outline" }).tap();
      await expect(rightPane.getByRole("button", { name: "Launch Plan" })).toBeVisible();
      await rightPane.getByRole("tab", { name: "Graph" }).tap();
      await expect(rightPane.locator(".ontology-local-graph .graph-surface")).toBeVisible();
      await rightPane.getByRole("tab", { name: "Info" }).tap();
      await rightPane.getByRole("button", { name: "Week" }).tap();

      // Navigating from inside the phone right pane closes it and restores Week's scroll position.
      await expect(rightPane).toBeHidden();
      await expect(page.locator("article strong")).toHaveText("Ready");
      const restoredScroll = await scroller.evaluate((el) => el.scrollTop);
      assert.ok(restoredScroll > 100, `expected restored scrollTop > 100, got ${restoredScroll}`);

      // Setext + ATX headings match Outline IDs.
      await button(page, "Show right pane").tap();
      await rightPane.getByRole("tab", { name: "Outline" }).tap();
      await expect(rightPane.getByRole("button", { name: "Setext Intro" })).toBeVisible();
      await expect(rightPane.getByRole("button", { name: "Status" })).toBeVisible();
      await page.goBack();
      await expect(rightPane).toBeHidden();

      // Resizing to desktop shows the real NotesLeftRail and NotesRightRail side-by-side.
      await page.setViewportSize({ width: 1280, height: 800 });
      await expect(page.getByRole("region", { name: "Collections" })).toBeVisible();
      await expect(page.getByRole("navigation", { name: "Files" })).toBeVisible();
      await expect(page.getByRole("complementary", { name: "Note context" })).toBeVisible();

      // Back at phone width: zero page overflow; Back returns through Plan -> Week -> Home -> Vault list.
      await page.setViewportSize({ width: 320, height: 568 });

      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth > window.innerWidth,
      );

      assert.equal(overflow, false);
      await page.goBack();
      await expect(page.getByText("Ship on Monday.")).toBeVisible();
      await page.goBack();
      await expect(page.locator("article strong")).toHaveText("Ready");
      await page.goBack();
      await expect(page.getByRole("heading", { name: vault.name })).toBeVisible();
      await page.goBack();
      await expect(button(page, vault.name)).toBeVisible();
    },
  );
}

test("a directory read that fails says so on the Graph tab, with Retry", async (t) => {
  let failing = true;

  const page = await visit(t, (path) => {
    if (!path.endsWith("/browse")) return;

    if (failing) return { status: 500 };

    return {
      json: {
        generation: 1,
        results: [
          { handle: stable, path: note.path, title: "Week", collection: "Updates", links: [] },
        ],
        next: 0,
      },
    };
  });

  await button(page, vault.name).click();
  await button(page, "Graph").click();
  await expect(button(page, "Retry")).toBeVisible();
  await expect(page.getByText("No notes to graph")).toHaveCount(0);
  failing = false;
  await button(page, "Retry").click();
  await expect(page.locator(".graph-surface")).toBeVisible();
});

test("browse 409 with unchanged status does not loop and read 404 immediately revalidates revoked vault", async (t) => {
  let browseCalls = 0;
  let browseConflict = true;
  let revokedOnRead = false;

  const page = await visit(t, (path) => {
    if (path.endsWith("/status")) {
      if (revokedOnRead) return { status: 403 };

      return { json: { generation: 1, revision: "rev1", stale: false } };
    }

    if (path.endsWith("/browse")) {
      browseCalls++;

      if (browseConflict) return { status: 409 };

      return {
        json: {
          generation: 1,
          results: [
            { handle: stable, path: note.path, title: "Week", collection: "Updates", links: [] },
          ],
          next: 0,
        },
      };
    }

    if (path.endsWith("/read")) {
      revokedOnRead = true;

      return { status: 404 };
    }
  });

  await button(page, vault.name).click();
  await expect(page.getByText("Waiting for the latest index…")).toBeVisible();
  await page.waitForTimeout(300);
  assert.equal(browseCalls, 1);

  browseConflict = false;
  await button(page, "Retry").click();
  await expect(page.getByRole("button", { name: /Week/ }).first()).toBeVisible();

  // Opening a note whose read returns 404 immediately revalidates status and clears tabs on 403.
  await page.getByRole("button", { name: /Week/ }).first().click();
  await expect(page.getByRole("alert")).toBeVisible();
  await expect(page.getByRole("tablist", { name: "Open notes" })).toHaveCount(0);
});
