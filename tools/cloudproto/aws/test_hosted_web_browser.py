"""Real Chromium browser tests for hosted_web.py and hosted_ui/* via local Playwright."""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import unittest
from contextlib import suppress
from pathlib import Path
from typing import Any

_AWS_DIR = Path(__file__).resolve().parent
if str(_AWS_DIR) not in sys.path:
    sys.path.insert(0, str(_AWS_DIR))

import hosted_web  # noqa: E402
from test_hosted_web import FakeHostedBackend  # noqa: E402


def _locate_playwright_module() -> Path | None:
    """Find an existing local Playwright Node package without network downloads."""
    candidates: list[Path] = []
    env_override = os.environ.get("PLAYWRIGHT_NODE_MODULE")
    if env_override:
        candidates.append(Path(env_override))

    repo_root = _AWS_DIR.parents[2]
    candidates.append(repo_root / "web" / "node_modules" / "playwright")
    candidates.append(repo_root / "web" / "node_modules" / "playwright-core")

    with suppress(OSError, subprocess.CalledProcessError):
        common_dir = subprocess.check_output(
            ["git", "rev-parse", "--git-common-dir"],
            cwd=str(repo_root),
            text=True,
            stderr=subprocess.DEVNULL,
        ).strip()
        if common_dir:
            common_root = (repo_root / common_dir).resolve().parent
            candidates.append(common_root / "web" / "node_modules" / "playwright")
            candidates.append(common_root / "web" / "node_modules" / "playwright-core")

    for path in candidates:
        if (path / "package.json").is_file():
            return path
    return None


_NODE_PLAYWRIGHT_DRIVER = r"""
const readline = require("readline");
const playwrightPath = process.argv[1];
const { chromium } = require(playwrightPath);

(async () => {
  const browser = await chromium.launch({ headless: true });
  const pages = new Map();
  let nextId = 1;

  function reply(obj) {
    process.stdout.write(JSON.stringify(obj) + "\n");
  }

  async function handle(cmd) {
    switch (cmd.op) {
      case "new_page": {
        const context = await browser.newContext();
        if (cmd.cookie) {
          await context.addCookies([cmd.cookie]);
        }
        const page = await context.newPage();
        const requests = [];
        const pageErrors = [];
        const consoleErrors = [];
        page.on("request", (req) => {
          requests.push({ url: req.url(), method: req.method(), resourceType: req.resourceType() });
        });
        page.on("pageerror", (err) => pageErrors.push(String(err)));
        page.on("console", (msg) => {
          if (msg.type() === "error") consoleErrors.push(msg.text());
        });
        const id = `p${nextId++}`;
        pages.set(id, { context, page, requests, pageErrors, consoleErrors, routeHandlers: new Map() });
        return { id };
      }
      case "close_page": {
        const entry = pages.get(cmd.id);
        if (entry) {
          await entry.context.close();
          pages.delete(cmd.id);
        }
        return { ok: true };
      }
      case "goto": {
        const { page } = pages.get(cmd.id);
        const resp = await page.goto(cmd.url, { waitUntil: "domcontentloaded" });
        return { status: resp ? resp.status() : 0, url: page.url() };
      }
      case "fill": {
        const { page } = pages.get(cmd.id);
        await page.locator(cmd.selector).fill(cmd.value);
        return { ok: true };
      }
      case "click": {
        const { page } = pages.get(cmd.id);
        await page.locator(cmd.selector).click();
        return { ok: true };
      }
      case "click_role": {
        const { page } = pages.get(cmd.id);
        await page.getByRole(cmd.role, { name: cmd.name }).click();
        return { ok: true };
      }
      case "fill_role": {
        const { page } = pages.get(cmd.id);
        await page.getByRole(cmd.role, { name: cmd.name }).fill(cmd.value);
        return { ok: true };
      }
      case "wait_attr": {
        const { page } = pages.get(cmd.id);
        await page.waitForFunction(
          ([sel, attr, expected]) => {
            const el = document.querySelector(sel);
            return el !== null && el.getAttribute(attr) === expected;
          },
          [cmd.selector, cmd.attr, cmd.expected],
          { timeout: cmd.timeout || 5000 }
        );
        return { ok: true };
      }
      case "wait_text": {
        const { page } = pages.get(cmd.id);
        await page.waitForFunction(
          ([sel, needle]) => {
            const el = document.querySelector(sel);
            return el !== null && !el.hidden && (el.textContent || "").includes(needle);
          },
          [cmd.selector, cmd.needle],
          { timeout: cmd.timeout || 5000 }
        );
        return { ok: true };
      }
      case "wait_count": {
        const { page } = pages.get(cmd.id);
        await page.waitForFunction(
          ([sel, count]) => document.querySelectorAll(sel).length === count,
          [cmd.selector, cmd.count],
          { timeout: cmd.timeout || 5000 }
        );
        return { ok: true };
      }
      case "eval": {
        const { page } = pages.get(cmd.id);
        const value = await page.evaluate(new Function(`return (${cmd.expr});`));
        return { value };
      }
      case "block_route": {
        const entry = pages.get(cmd.id);
        const handler = async (route) => {
          await route.abort("failed");
        };
        entry.routeHandlers.set(cmd.pattern, handler);
        await entry.page.route(cmd.pattern, handler);
        return { ok: true };
      }
      case "unblock_route": {
        const entry = pages.get(cmd.id);
        const handler = entry.routeHandlers.get(cmd.pattern);
        if (handler) {
          await entry.page.unroute(cmd.pattern, handler);
          entry.routeHandlers.delete(cmd.pattern);
        }
        return { ok: true };
      }
      case "telemetry": {
        const entry = pages.get(cmd.id);
        return {
          requests: entry.requests,
          pageErrors: entry.pageErrors,
          consoleErrors: entry.consoleErrors,
        };
      }
      case "quit": {
        for (const entry of pages.values()) {
          await entry.context.close();
        }
        pages.clear();
        await browser.close();
        return { quit: true };
      }
      default:
        throw new Error(`unknown op: ${cmd.op}`);
    }
  }

  reply({ ready: true });

  const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
  for await (const line of rl) {
    if (!line.trim()) continue;
    let cmd;
    try {
      cmd = JSON.parse(line);
      const result = await handle(cmd);
      reply({ ok: true, result });
      if (cmd.op === "quit") break;
    } catch (err) {
      reply({ ok: false, error: err && err.stack ? err.stack : String(err) });
      if (cmd && cmd.op === "quit") break;
    }
  }
})().catch((err) => {
  process.stderr.write(String(err && err.stack ? err.stack : err) + "\n");
  process.exit(1);
});
"""


class _PlaywrightBridge:
    """Thin stdio JSON-line bridge to a single headless Chromium instance."""

    def __init__(self, playwright_module: Path) -> None:
        node = shutil.which("node")
        if not node:
            raise RuntimeError("node executable not found")
        self._proc = subprocess.Popen(
            [node, "-e", _NODE_PLAYWRIGHT_DRIVER, str(playwright_module)],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            bufsize=1,
        )
        assert self._proc.stdout is not None
        ready_line = self._proc.stdout.readline()
        if not ready_line:
            err = self._proc.stderr.read() if self._proc.stderr else ""
            raise RuntimeError(f"Playwright driver failed to start: {err}")
        ready = json.loads(ready_line)
        if not ready.get("ready"):
            raise RuntimeError(f"Unexpected Playwright ready message: {ready}")

    def call(self, op: str, **kwargs: Any) -> Any:
        assert self._proc.stdin is not None and self._proc.stdout is not None
        self._proc.stdin.write(json.dumps({"op": op, **kwargs}) + "\n")
        self._proc.stdin.flush()
        line = self._proc.stdout.readline()
        if not line:
            err = self._proc.stderr.read() if self._proc.stderr else ""
            raise RuntimeError(f"Playwright driver exited unexpectedly: {err}")
        resp = json.loads(line)
        if not resp.get("ok"):
            raise AssertionError(f"Playwright op {op!r} failed:\n{resp.get('error')}")
        return resp["result"]

    def close(self) -> None:
        if self._proc.poll() is None:
            with suppress(OSError, ValueError, RuntimeError, AssertionError):
                self.call("quit")
            try:
                self._proc.wait(timeout=5.0)
            except subprocess.TimeoutExpired:
                self._proc.kill()
                self._proc.wait(timeout=5.0)
        for stream in (self._proc.stdin, self._proc.stdout, self._proc.stderr):
            if stream is not None:
                try:
                    stream.close()
                except OSError:
                    pass


class HostedWebBrowserTests(unittest.TestCase):
    bridge: _PlaywrightBridge | None = None

    @classmethod
    def setUpClass(cls) -> None:
        pw = _locate_playwright_module()
        if pw is None or shutil.which("node") is None:
            raise unittest.SkipTest("Local Playwright / Node not available")
        cls.bridge = _PlaywrightBridge(pw)

    @classmethod
    def tearDownClass(cls) -> None:
        if cls.bridge is not None:
            cls.bridge.close()
            cls.bridge = None

    def setUp(self) -> None:
        self.backend = FakeHostedBackend()
        self.sessions = {
            "tok-alice-browser": "alice",
            "tok-bob-browser": "bob",
        }
        self.server = hosted_web.serve(
            self.backend,
            self.sessions,
            poll_interval=0.05,
            heartbeat_interval=10.0,
        )
        self._open_pages: list[str] = []

    def tearDown(self) -> None:
        assert self.bridge is not None
        for pid in list(self._open_pages):
            self.bridge.call("close_page", id=pid)
        self._open_pages.clear()
        self.server.shutdown()
        self.server.server_close()

    def _new_page(self, token: str | None) -> str:
        assert self.bridge is not None
        cookie = None
        if token is not None:
            cookie = {
                "name": hosted_web.SESSION_COOKIE_NAME,
                "value": token,
                "url": self.server.base_url,
                "httpOnly": True,
                "sameSite": "Strict",
            }
        pid = self.bridge.call("new_page", cookie=cookie)["id"]
        self._open_pages.append(pid)
        return pid

    def test_search_open_inert_markdown_readonly_ui_and_httponly_cookie(self) -> None:
        assert self.bridge is not None
        self.backend.put_note(
            "stable-xss",
            "security.md",
            (
                b"# Security Probe\n\n"
                b"<script>window.__rzm_xss = 'script';</script>\n"
                b"<img src=\"http://127.0.0.1:1/leak.png\" onerror=\"window.__rzm_xss='img'\">\n"
                b"<svg onload=\"window.__rzm_xss='svg'\"></svg>\n\n"
                b"[Click trap](javascript:window.__rzm_xss='js')\n"
                b"![Remote tracker](https://example.invalid/pixel.png)\n\n"
                b"- [ ] Unchecked task item\n"
                b"- [x] Checked task item\n"
            ),
        )
        pid = self._new_page("tok-alice-browser")
        nav = self.bridge.call("goto", id=pid, url=f"{self.server.base_url}/")
        self.assertEqual(nav["status"], 200)

        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-access-state", expected="authorized")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-stream-state", expected="open")

        # HttpOnly cookie is not readable from document.cookie, and URL has no credentials.
        auth_check = self.bridge.call(
            "eval",
            id=pid,
            expr="({ cookie: document.cookie, search: location.search, badge: document.querySelector('[data-testid=\"readonly-badge\"]').textContent })",
        )["value"]
        self.assertEqual(auth_check["cookie"], "")
        self.assertEqual(auth_check["search"], "")
        self.assertEqual(auth_check["badge"], "Read-only")

        # Search and open via accessible roles.
        self.bridge.call("fill_role", id=pid, role="searchbox", name="Search published notes", value="Security")
        self.bridge.call("click_role", id=pid, role="button", name="Search")
        self.bridge.call("wait_count", id=pid, selector='[data-testid="search-result"]', count=1)

        xss_handle = self.backend.handle_for("stable-xss")
        self.bridge.call("click", id=pid, selector=f'[data-testid="search-result"][data-handle="{xss_handle}"]')
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="note-viewer"]', attr="data-note-state", expected="loaded")

        # Verify inert rendering and strict US5 omission of edit/save/task/action/assistant controls.
        dom_audit = self.bridge.call(
            "eval",
            id=pid,
            expr="""(() => {
              const note = document.querySelector('[data-testid="note-content"]');
              const buttons = Array.from(document.querySelectorAll('button')).map((b) => b.textContent.trim());
              return {
                xssGlobal: window.__rzm_xss === undefined,
                activeTagsInNote: note.querySelectorAll('script, img, svg, iframe, object, embed, a[href], input, textarea, button, form').length,
                forbiddenControls: document.querySelectorAll('textarea, [contenteditable], input[type="checkbox"], select, iframe').length,
                forbiddenButtonNames: buttons.filter((t) => /edit|save|delete|task|action|assistant|chat|model|run|shell|exec/i.test(t)),
                noteText: note.textContent,
              };
            })()""",
        )["value"]
        self.assertTrue(dom_audit["xssGlobal"])
        self.assertEqual(dom_audit["activeTagsInNote"], 0)
        self.assertEqual(dom_audit["forbiddenControls"], 0)
        self.assertEqual(dom_audit["forbiddenButtonNames"], [])
        self.assertIn("Security Probe", dom_audit["noteText"])
        self.assertIn("<script>window.__rzm_xss = 'script';</script>", dom_audit["noteText"])
        self.assertIn("[image: Remote tracker]", dom_audit["noteText"])
        self.assertIn("[ ]Unchecked task item", dom_audit["noteText"])

        # Confirm zero image/external network requests and zero page errors.
        tel = self.bridge.call("telemetry", id=pid)
        self.assertEqual(tel["pageErrors"], [])
        self.assertEqual(tel["consoleErrors"], [])
        for req in tel["requests"]:
            self.assertTrue(req["url"].startswith(self.server.base_url), f"unexpected external request: {req}")
            self.assertNotEqual(req["resourceType"], "image", f"unexpected image fetch: {req}")

        # Same-origin browser probes attempting mutation/forgery fail closed with 403/404.
        probes = self.bridge.call(
            "eval",
            id=pid,
            expr="""(async () => {
              const edit = await fetch('/api/v1/edits', { method: 'POST', credentials: 'same-origin', headers: {'Content-Type': 'application/json'}, body: '{}' });
              const forged = await fetch('/search', { method: 'POST', credentials: 'same-origin', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({ generation: 1, query: 'Security', write: true }) });
              const tool = await fetch('/assistant/call', { method: 'POST', credentials: 'same-origin', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({ tool: 'shell', arguments: { command: 'id' } }) });
              return { edit: edit.status, forged: forged.status, tool: tool.status };
            })()""",
        )["value"]
        self.assertEqual(probes, {"edit": 404, "forged": 403, "tool": 403})

    def test_search_conflict_before_event_refetches_open_note(self) -> None:
        assert self.bridge is not None
        self.backend.subscription_changed = lambda *args: False
        pid = self._new_page("tok-alice-browser")
        self.bridge.call("goto", id=pid, url=f"{self.server.base_url}/")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-stream-state", expected="open")
        self.bridge.call("fill_role", id=pid, role="searchbox", name="Search published notes", value="Alpha")
        self.bridge.call("click_role", id=pid, role="button", name="Search")
        self.bridge.call("click", id=pid, selector='[data-testid="search-result"]')
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="First published note.")
        self.backend.put_note("stable-alpha", "alpha.md", b"# Alpha new edition")
        self.backend.advance()
        self.bridge.call("click_role", id=pid, role="button", name="Search")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="new edition")

    def test_sse_refresh_preserves_selected_note_across_edit_rename_stale_and_removal(self) -> None:
        assert self.bridge is not None
        pid = self._new_page("tok-alice-browser")
        self.bridge.call("goto", id=pid, url=f"{self.server.base_url}/")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-stream-state", expected="open")

        # Search and open Alpha at generation 1.
        self.bridge.call("fill_role", id=pid, role="searchbox", name="Search published notes", value="Alpha")
        self.bridge.call("click_role", id=pid, role="button", name="Search")
        self.bridge.call("wait_count", id=pid, selector='[data-testid="search-result"]', count=1)

        stable_alpha = self.backend.stable_handle_for("stable-alpha")
        self.bridge.call("click", id=pid, selector=f'[data-testid="search-result"][data-stable-handle="{stable_alpha}"]')
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="First published note.")

        # 1. Edit note + advance to generation 2 -> live SSE refreshes open note via s_<32hex-stable>.
        self.backend.calls.clear()
        self.backend.put_note("stable-alpha", "alpha.md", b"# Alpha v2\n\nLive edited body in gen 2.\n")
        self.backend.advance(revision="rev-0002")

        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-generation", expected="2")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="Live edited body in gen 2.")
        self.assertIn(("read", "alice", (2, stable_alpha)), self.backend.calls)

        # 2. Rename note so it no longer matches "Alpha" query, keeping same stable ID -> selected note preserved!
        self.backend.put_note("stable-alpha", "gamma-renamed.md", b"# Gamma Renamed v3\n\nPreserved after rename.\n")
        self.backend.advance(revision="rev-0003")

        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-generation", expected="3")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="Preserved after rename.")
        self.bridge.call("wait_count", id=pid, selector='[data-testid="search-result"]', count=0)
        self.assertIn(("read", "alice", (3, stable_alpha)), self.backend.calls)

        # 3. Stale revision banner appears while authorized gen 3 note remains visible.
        self.backend.set_stale(True, "projection build failed")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-stale", expected="true")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="stale-banner"]', needle="projection build failed")
        still_visible = self.bridge.call(
            "eval", id=pid, expr="document.querySelector('[data-testid=\"note-content\"]').textContent"
        )["value"]
        self.assertIn("Preserved after rename.", still_visible)

        # 4. Delete note + advance to generation 4 -> LookupError -> distinct removed view with cleared body.
        self.backend.delete_note("stable-alpha")
        self.backend.advance(revision="rev-0004", stale=False, reason="")

        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-generation", expected="4")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="note-viewer"]', attr="data-note-state", expected="removed")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-removed"]', needle="removed in generation 4")
        cleared_body = self.bridge.call(
            "eval", id=pid, expr="document.querySelector('[data-testid=\"note-content\"]').textContent"
        )["value"]
        self.assertEqual(cleared_body, "")

    def test_sse_reconnect_refetches_after_missed_generation_and_stale_retry(self) -> None:
        assert self.bridge is not None
        pid = self._new_page("tok-alice-browser")
        self.bridge.call("goto", id=pid, url=f"{self.server.base_url}/")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-stream-state", expected="open")

        self.bridge.call("fill_role", id=pid, role="searchbox", name="Search published notes", value="Beta")
        self.bridge.call("click_role", id=pid, role="button", name="Search")
        self.bridge.call("wait_count", id=pid, selector='[data-testid="search-result"]', count=1)
        stable_beta = self.backend.stable_handle_for("stable-beta")
        self.bridge.call("click", id=pid, selector=f'[data-testid="search-result"][data-stable-handle="{stable_beta}"]')
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="Second published note.")

        # Trigger a transient RuntimeError on /events (drops SSE stream) while blocking reconnect briefly,
        # advance generations during disconnect, then allow reconnect and verify automatic refetch!
        self.bridge.call("block_route", id=pid, pattern="**/events")
        self.bridge.call("block_route", id=pid, pattern="**/status")
        self.backend.force_stale_status = 1  # forces server-side SSE handler to close the active stream

        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-stream-state", expected="reconnecting")

        # Advance while client is disconnected (missed gen 2 -> gen 3).
        self.backend.put_note("stable-beta", "beta.md", b"# Beta v3\n\nRecovered after reconnect.\n")
        self.backend.advance(revision="rev-0002")
        self.backend.advance(revision="rev-0003")

        # Restore connectivity; browser reconnects and refetches gen 3!
        self.bridge.call("unblock_route", id=pid, pattern="**/status")
        self.bridge.call("unblock_route", id=pid, pattern="**/events")

        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-stream-state", expected="open")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-generation", expected="3")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="Recovered after reconnect.")

        # Transient RuntimeError (409 STALE) on read automatically retries and succeeds.
        self.backend.force_stale_next_read = 1
        self.bridge.call("click_role", id=pid, role="button", name="Refresh")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="note-viewer"]', attr="data-note-state", expected="loaded")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="Recovered after reconnect.")

        # Exhausted RuntimeError retries enter explicit stale state until user refreshes again.
        self.backend.force_stale_next_read = 5
        self.bridge.call("click_role", id=pid, role="button", name="Refresh")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="note-viewer"]', attr="data-note-state", expected="stale")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-stale"]', needle="stale")
        self.backend.force_stale_next_read = 0
        self.bridge.call("click_role", id=pid, role="button", name="Refresh")
        self.bridge.call("wait_attr", id=pid, selector='[data-testid="note-viewer"]', attr="data-note-state", expected="loaded")
        self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="Recovered after reconnect.")

    def test_revocation_clears_revoked_browser_without_disrupting_authorized_peer_and_unauth(self) -> None:
        assert self.bridge is not None
        # Unauthenticated browser gets cleared unauthenticated state with search disabled.
        pid_unauth = self._new_page(None)
        self.bridge.call("goto", id=pid_unauth, url=f"{self.server.base_url}/")
        self.bridge.call("wait_attr", id=pid_unauth, selector='[data-testid="hosted-app"]', attr="data-access-state", expected="unauthenticated")
        self.bridge.call("wait_text", id=pid_unauth, selector='[data-testid="access-denied"]', needle="rzm_session")

        # Two authorized browsers: alice and bob both open Alpha.
        pid_alice = self._new_page("tok-alice-browser")
        pid_bob = self._new_page("tok-bob-browser")
        stable_alpha = self.backend.stable_handle_for("stable-alpha")
        for pid in (pid_alice, pid_bob):
            self.bridge.call("goto", id=pid, url=f"{self.server.base_url}/")
            self.bridge.call("wait_attr", id=pid, selector='[data-testid="hosted-app"]', attr="data-stream-state", expected="open")
            self.bridge.call("fill_role", id=pid, role="searchbox", name="Search published notes", value="Alpha")
            self.bridge.call("click_role", id=pid, role="button", name="Search")
            self.bridge.call("wait_count", id=pid, selector='[data-testid="search-result"]', count=1)
            self.bridge.call("click", id=pid, selector=f'[data-testid="search-result"][data-stable-handle="{stable_alpha}"]')
            self.bridge.call("wait_text", id=pid, selector='[data-testid="note-content"]', needle="First published note.")

        # Revoke bob and publish generation 2.
        self.backend.revoke("bob")
        self.backend.put_note("stable-alpha", "alpha.md", b"# Alpha v2\n\nVisible to alice only.\n")
        self.backend.advance(revision="rev-0002")

        # Bob's browser automatically enters forbidden clear view and closes SSE.
        self.bridge.call("wait_attr", id=pid_bob, selector='[data-testid="hosted-app"]', attr="data-access-state", expected="forbidden")
        self.bridge.call("wait_attr", id=pid_bob, selector='[data-testid="hosted-app"]', attr="data-stream-state", expected="closed")
        self.bridge.call("wait_text", id=pid_bob, selector='[data-testid="access-denied"]', needle="Access denied")
        bob_dom = self.bridge.call(
            "eval",
            id=pid_bob,
            expr="""({
              results: document.querySelectorAll('[data-testid="search-result"]').length,
              noteText: document.querySelector('[data-testid="note-content"]').textContent,
              inputDisabled: document.querySelector('[data-testid="search-input"]').disabled,
              generation: document.querySelector('[data-testid="hosted-app"]').dataset.generation,
            })""",
        )["value"]
        self.assertEqual(bob_dom["results"], 0)
        self.assertEqual(bob_dom["noteText"], "")
        self.assertTrue(bob_dom["inputDisabled"])
        self.assertEqual(bob_dom["generation"], "")

        # Alice remains live and sees generation 2!
        self.bridge.call("wait_attr", id=pid_alice, selector='[data-testid="hosted-app"]', attr="data-generation", expected="2")
        self.bridge.call("wait_text", id=pid_alice, selector='[data-testid="note-content"]', needle="Visible to alice only.")


if __name__ == "__main__":
    unittest.main()
