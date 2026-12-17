"""Focused unit and HTTP/SSE/security tests for hosted_web.py (SPEC-0150 US5)."""

from __future__ import annotations

import hashlib
import hmac
import http.client
import json
import sys
import threading
import time
import unittest
from pathlib import Path
from typing import Any

# Ensure sibling import works whether invoked via unittest or pytest from repo root.
_AWS_DIR = Path(__file__).resolve().parent
if str(_AWS_DIR) not in sys.path:
    sys.path.insert(0, str(_AWS_DIR))

import hosted_web  # noqa: E402


def _hex32(seed: str) -> str:
    return hashlib.sha256(seed.encode("utf-8")).hexdigest()[:32]


class FakeHostedBackend:
    """Thread-safe fake backend implementing the hosted_web duck-type contract."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self.generation: int = 1
        self.revision: str = "rev-0001"
        self.stale: bool = False
        self.reason: str = ""
        self.allowed_subjects: set[str] = {"alice", "bob"}
        # stable_id (32 hex) -> {"path": str, "content": bytes}
        self.notes: dict[str, dict[str, Any]] = {}
        self.calls: list[tuple[str, str, Any]] = []
        self.force_stale_next_read: int = 0
        self.force_stale_next_search: int = 0
        self.force_stale_status: int = 0

        self.put_note("stable-alpha", "alpha.md", b"# Alpha v1\n\nFirst published note.\n")
        self.put_note("stable-beta", "beta.md", b"# Beta v1\n\nSecond published note.\n")

    def stable_id(self, name: str) -> str:
        return _hex32(f"stable:{name}")

    def handle_for(self, name: str, generation: int | None = None) -> str:
        gen = self.generation if generation is None else generation
        sid = self.stable_id(name)
        oid = _hex32(f"open:{gen}:{sid}")
        return f"n_{oid}_{sid}"

    def stable_handle_for(self, name: str) -> str:
        return f"s_{self.stable_id(name)}"

    def put_note(self, name: str, path: str, content: bytes) -> str:
        sid = self.stable_id(name)
        with self._lock:
            self.notes[sid] = {"path": path, "content": content}
        return sid

    def delete_note(self, name: str) -> None:
        sid = self.stable_id(name)
        with self._lock:
            self.notes.pop(sid, None)

    def advance(
        self,
        *,
        revision: str | None = None,
        stale: bool = False,
        reason: str = "",
    ) -> int:
        with self._lock:
            self.generation += 1
            self.revision = revision or f"rev-{self.generation:04d}"
            self.stale = stale
            self.reason = reason
            return self.generation

    def set_stale(self, stale: bool, reason: str = "") -> None:
        with self._lock:
            self.stale = stale
            self.reason = reason

    def revoke(self, subject: str) -> None:
        with self._lock:
            self.allowed_subjects.discard(subject)

    def allow(self, subject: str) -> None:
        with self._lock:
            self.allowed_subjects.add(subject)

    def _check_subject(self, subject: str) -> None:
        if subject not in self.allowed_subjects:
            raise PermissionError(f"subject {subject!r} denied")

    def status(self, subject: str) -> dict[str, Any]:
        with self._lock:
            self.calls.append(("status", subject, None))
            self._check_subject(subject)
            if self.force_stale_status > 0:
                self.force_stale_status -= 1
                raise RuntimeError("status temporarily stale")
            return {
                "generation": self.generation,
                "revision": self.revision,
                "stale": self.stale,
                "reason": self.reason,
            }

    def search(self, subject: str, generation: int, query: str) -> list[str]:
        with self._lock:
            self.calls.append(("search", subject, (generation, query)))
            self._check_subject(subject)
            if self.force_stale_next_search > 0:
                self.force_stale_next_search -= 1
                raise RuntimeError("search stale")
            if generation != self.generation:
                raise RuntimeError(f"stale generation {generation} != {self.generation}")
            needle = query.strip().lower()
            hits: list[str] = []
            for sid, note in sorted(self.notes.items()):
                haystack = (note["path"] + "\n" + note["content"].decode("utf-8", errors="replace")).lower()
                if needle in haystack:
                    oid = _hex32(f"open:{self.generation}:{sid}")
                    hits.append(f"n_{oid}_{sid}")
            return hits

    def read(self, subject: str, generation: int, handle: str) -> bytes:
        with self._lock:
            self.calls.append(("read", subject, (generation, handle)))
            self._check_subject(subject)
            if self.force_stale_next_read > 0:
                self.force_stale_next_read -= 1
                raise RuntimeError("read stale")
            if generation != self.generation:
                raise RuntimeError(f"stale generation {generation} != {self.generation}")
            if handle.startswith("s_"):
                sid = handle[2:]
            elif handle.startswith("n_"):
                _, oid, sid = handle.split("_")
                expected_oid = _hex32(f"open:{self.generation}:{sid}")
                if oid != expected_oid:
                    raise RuntimeError("stale per-open handle")
            else:
                raise ValueError("bad handle")
            note = self.notes.get(sid)
            if note is None:
                raise LookupError("note removed")
            return note["content"]


def _raw_http(
    server: hosted_web.HostedServer,
    method: str,
    target: str,
    *,
    headers: dict[str, str] | None = None,
    body: bytes | None = None,
    send_default_host: bool = True,
) -> tuple[int, dict[str, str], bytes]:
    conn = http.client.HTTPConnection("127.0.0.1", server.server_port, timeout=5.0)
    try:
        req_headers: dict[str, str] = {}
        if headers:
            req_headers.update(headers)
        conn.putrequest(method, target, skip_host=not send_default_host)
        for k, v in req_headers.items():
            conn.putheader(k, v)
        if body is not None and not any(k.lower() == "content-length" for k in req_headers):
            conn.putheader("Content-Length", str(len(body)))
        conn.endheaders(body)
        resp = conn.getresponse()
        data = resp.read()
        resp_headers = {k.lower(): v for k, v in resp.getheaders()}
        return resp.status, resp_headers, data
    finally:
        conn.close()


def _json_http(
    server: hosted_web.HostedServer,
    method: str,
    target: str,
    *,
    token: str | None = None,
    payload: dict[str, Any] | None = None,
    extra_headers: dict[str, str] | None = None,
) -> tuple[int, dict[str, str], dict[str, Any]]:
    headers: dict[str, str] = {"Origin": server.expected_origin}
    if token is not None:
        headers["Cookie"] = f"{hosted_web.SESSION_COOKIE_NAME}={token}"
    body: bytes | None = None
    if payload is not None:
        body = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if extra_headers:
        headers.update(extra_headers)
    status, resp_headers, raw = _raw_http(server, method, target, headers=headers, body=body)
    parsed = json.loads(raw.decode("utf-8")) if raw else {}
    return status, resp_headers, parsed


def _read_sse_event(fp: Any) -> dict[str, str] | None:
    """Read one SSE event block from an HTTPResponse stream; None on EOF."""
    event: dict[str, str] = {}
    data_lines: list[str] = []
    while True:
        raw_line = fp.readline()
        if not raw_line:
            return None
        line = raw_line.decode("utf-8").rstrip("\r\n")
        if line == "":
            if event or data_lines:
                event["data"] = "\n".join(data_lines)
                return event
            continue
        if line.startswith(":"):
            continue
        field, _, value = line.partition(":")
        if value.startswith(" "):
            value = value[1:]
        if field == "data":
            data_lines.append(value)
        else:
            event[field] = value


class HostedWebServerTests(unittest.TestCase):
    def setUp(self) -> None:
        self.backend = FakeHostedBackend()
        self.sessions = {
            "tok-alice-001": "alice",
            "tok-bob-002": "bob",
        }
        self.server = hosted_web.serve(
            self.backend,
            self.sessions,
            poll_interval=0.04,
            heartbeat_interval=10.0,
        )

    def tearDown(self) -> None:
        self.server.shutdown()
        self.server.server_close()

    def test_serve_returns_running_loopback_ephemeral_server(self) -> None:
        from http.server import ThreadingHTTPServer

        self.assertIsInstance(self.server, ThreadingHTTPServer)
        self.assertEqual(self.server.server_address[0], "127.0.0.1")
        self.assertGreater(self.server.server_port, 0)
        status, headers, data = _json_http(self.server, "GET", "/status", token="tok-alice-001")
        self.assertEqual(status, 200)
        self.assertEqual(data, {"generation": 1, "revision": "rev-0001", "stale": False, "reason": ""})
        self.assertEqual(headers.get("cache-control"), "no-store")
        self.assertEqual(headers.get("x-frame-options"), "DENY")
        self.assertEqual(headers.get("x-content-type-options"), "nosniff")

        # Verify default 2-argument positional API call works immediately.
        srv2 = hosted_web.serve(self.backend, {"t2": "alice"})
        try:
            self.assertIsInstance(srv2, ThreadingHTTPServer)
            st2, _, _ = _json_http(srv2, "GET", "/status", token="t2")
            self.assertEqual(st2, 200)
        finally:
            srv2.shutdown()
            srv2.server_close()

    def test_static_assets_csp_and_no_traversal(self) -> None:
        for path, ctype_prefix in (
            ("/", "text/html"),
            ("/assets/styles.css", "text/css"),
            ("/assets/app.js", "application/javascript"),
        ):
            status, headers, raw = _raw_http(self.server, "GET", path)
            self.assertEqual(status, 200, path)
            self.assertTrue(headers["content-type"].startswith(ctype_prefix), path)
            csp = headers.get("content-security-policy", "")
            self.assertIn("default-src 'none'", csp)
            self.assertIn("img-src 'none'", csp)
            self.assertIn("script-src 'self'", csp)
            self.assertGreater(len(raw), 0)

        for bad_path in (
            "/assets/../hosted_web.py",
            "/assets/%2e%2e/hosted_web.py",
            "/hosted_web.py",
            "/assets/unknown.js",
        ):
            status, _, _ = _raw_http(self.server, "GET", bad_path)
            self.assertEqual(status, 404, bad_path)

    def test_cookie_auth_and_no_credential_urls(self) -> None:
        # Missing cookie -> 401
        status, _, data = _json_http(self.server, "GET", "/status")
        self.assertEqual(status, 401)
        self.assertEqual(data["code"], "UNAUTHENTICATED")

        # Unknown cookie -> 401
        status, _, _ = _json_http(self.server, "GET", "/status", token="unknown-token")
        self.assertEqual(status, 401)

        # Bearer header without rzm_session cookie -> 401
        status, _, _ = _json_http(
            self.server,
            "GET",
            "/status",
            extra_headers={"Authorization": "Bearer tok-alice-001"},
        )
        self.assertEqual(status, 401)

        # Duplicate rzm_session cookie -> 401
        status, _, _ = _raw_http(
            self.server,
            "GET",
            "/status",
            headers={"Cookie": "rzm_session=tok-alice-001; rzm_session=tok-bob-002"},
        )
        self.assertEqual(status, 401)

        # Credential URLs and query parameters rejected on every route -> 400
        for url in (
            "/?rzm_session=tok-alice-001",
            "/status?token=tok-alice-001",
            "/events?rzm_session=tok-alice-001",
            "/search?query=alpha",
            "/capabilities?mode=write",
        ):
            status, _, data = _json_http(self.server, "GET", url, token="tok-alice-001")
            self.assertEqual(status, 400, url)
            self.assertEqual(data["code"], "QUERY_NOT_ALLOWED")

    def test_host_origin_and_fetch_site_checks(self) -> None:
        # Bad Host -> 403
        for bad_host in ("evil.example", f"localhost:{self.server.server_port}", "127.0.0.1:9999"):
            status, _, raw = _raw_http(
                self.server,
                "GET",
                "/status",
                headers={"Host": bad_host, "Cookie": "rzm_session=tok-alice-001"},
                send_default_host=False,
            )
            self.assertEqual(status, 403, bad_host)
            self.assertEqual(json.loads(raw)["code"], "FORBIDDEN_HOST")

        # Bad Origin -> 403
        for bad_origin in ("http://evil.example", "null", "http://127.0.0.1:1"):
            status, _, data = _json_http(
                self.server,
                "POST",
                "/search",
                token="tok-alice-001",
                payload={"generation": 1, "query": "alpha"},
                extra_headers={"Origin": bad_origin},
            )
            self.assertEqual(status, 403, bad_origin)
            self.assertEqual(data["code"], "FORBIDDEN_ORIGIN")

        # Cross-site Sec-Fetch-Site -> 403
        status, _, data = _json_http(
            self.server,
            "POST",
            "/search",
            token="tok-alice-001",
            payload={"generation": 1, "query": "alpha"},
            extra_headers={"Sec-Fetch-Site": "cross-site"},
        )
        self.assertEqual(status, 403)
        self.assertEqual(data["code"], "FORBIDDEN_ORIGIN")

        # Non-JSON form POST -> 415
        status, _, raw = _raw_http(
            self.server,
            "POST",
            "/search",
            headers={
                "Cookie": "rzm_session=tok-alice-001",
                "Origin": self.server.expected_origin,
                "Content-Type": "application/x-www-form-urlencoded",
            },
            body=b"generation=1&query=alpha",
        )
        self.assertEqual(status, 415)
        self.assertEqual(json.loads(raw)["code"], "UNSUPPORTED_MEDIA_TYPE")

    def test_search_read_stable_reresolution_and_error_mapping(self) -> None:
        status, _, search_res = _json_http(
            self.server,
            "POST",
            "/search",
            token="tok-alice-001",
            payload={"generation": 1, "query": "Alpha"},
        )
        self.assertEqual(status, 200)
        self.assertEqual(len(search_res["handles"]), 1)
        h1 = search_res["handles"][0]
        self.assertRegex(h1, hosted_web.NOTE_HANDLE_RE)
        stable_h = search_res["results"][0]["stableHandle"]
        self.assertRegex(stable_h, hosted_web.STABLE_HANDLE_RE)

        # Read with per-open handle
        status, _, read_res = _json_http(
            self.server,
            "POST",
            "/read",
            token="tok-alice-001",
            payload={"generation": 1, "handle": h1},
        )
        self.assertEqual(status, 200)
        self.assertIn("# Alpha v1", read_res["content"])
        self.assertEqual(read_res["stableHandle"], stable_h)

        # Advance generation + rename and edit the note; old generation and old per-open handle are stale (409)
        self.backend.put_note("stable-alpha", "renamed-alpha.md", b"# Alpha Renamed v2\n\nUpdated body.\n")
        self.backend.advance(revision="rev-0002")

        status, _, stale_res = _json_http(
            self.server,
            "POST",
            "/read",
            token="tok-alice-001",
            payload={"generation": 1, "handle": h1},
        )
        self.assertEqual(status, 409)
        self.assertEqual(stale_res["code"], "STALE")
        self.assertTrue(stale_res["retry"])

        # Old per-open handle at new generation is also stale (409)
        status, _, _ = _json_http(
            self.server,
            "POST",
            "/read",
            token="tok-alice-001",
            payload={"generation": 2, "handle": h1},
        )
        self.assertEqual(status, 409)

        # Stable handle s_<32hex-stable> re-resolves at generation 2!
        status, _, read_v2 = _json_http(
            self.server,
            "POST",
            "/read",
            token="tok-alice-001",
            payload={"generation": 2, "handle": stable_h},
        )
        self.assertEqual(status, 200)
        self.assertIn("# Alpha Renamed v2", read_v2["content"])

        # Delete note -> LookupError -> 404 REMOVED
        self.backend.delete_note("stable-alpha")
        self.backend.advance(revision="rev-0003")
        status, _, removed = _json_http(
            self.server,
            "POST",
            "/read",
            token="tok-alice-001",
            payload={"generation": 3, "handle": stable_h},
        )
        self.assertEqual(status, 404)
        self.assertEqual(removed["code"], "REMOVED")

        # Revoke alice -> PermissionError -> 403 FORBIDDEN across all endpoints
        self.backend.revoke("alice")
        for method, path, body in (
            ("GET", "/status", None),
            ("GET", "/capabilities", None),
            ("GET", "/assistant/tools", None),
            ("POST", "/search", {"generation": 3, "query": "Beta"}),
            ("POST", "/read", {"generation": 3, "handle": self.backend.stable_handle_for("stable-beta")}),
        ):
            status, _, err = _json_http(self.server, method, path, token="tok-alice-001", payload=body)
            self.assertEqual(status, 403, f"{method} {path}")
            self.assertEqual(err["code"], "FORBIDDEN")

    def test_input_validation_blocks_invalid_handles_queries_and_generations(self) -> None:
        self.backend.calls.clear()
        for bad_handle in ("", "../etc/passwd", "notes/alpha.md", "n_short_bad", "s_zzzz"):
            status, _, data = _json_http(
                self.server,
                "POST",
                "/read",
                token="tok-alice-001",
                payload={"generation": 1, "handle": bad_handle},
            )
            self.assertEqual(status, 400, bad_handle)
            self.assertEqual(data["code"], "INVALID_HANDLE")

        for bad_query in ("", "   ", "x" * 1025, 123):
            status, _, _ = _json_http(
                self.server,
                "POST",
                "/search",
                token="tok-alice-001",
                payload={"generation": 1, "query": bad_query},
            )
            self.assertEqual(status, 400, repr(bad_query))

        for bad_gen in (-1, True, "1", None):
            status, _, _ = _json_http(
                self.server,
                "POST",
                "/search",
                token="tok-alice-001",
                payload={"generation": bad_gen, "query": "alpha"},
            )
            self.assertEqual(status, 400, repr(bad_gen))

        self.assertEqual(self.backend.calls, [])

    def test_shared_allowlist_capability_forgery_and_direct_route_denials(self) -> None:
        # Shared allowlist parity between /capabilities and /assistant/tools
        status, _, caps = _json_http(self.server, "GET", "/capabilities", token="tok-alice-001")
        self.assertEqual(status, 200)
        self.assertEqual(caps["mode"], "read-only")
        self.assertTrue(caps["readOnly"])
        self.assertEqual(caps["operations"], sorted(hosted_web.OPERATIONS_BY_NAME.keys()))
        self.assertEqual(caps["assistantTools"], sorted(hosted_web.ASSISTANT_TOOLS.keys()))
        self.assertEqual(caps["operations"], ["capabilities", "events", "read", "search", "status"])
        self.assertEqual(caps["assistantTools"], ["read", "search"])
        for disabled_ctrl in ("edit", "save", "delete", "tasks", "actions", "assistant", "modelPicker"):
            self.assertFalse(caps["controls"][disabled_ctrl], disabled_ctrl)

        self.backend.calls.clear()

        # Direct local/desktop/publisher routes are completely unreachable (404) with zero backend calls
        for method, path in (
            ("POST", "/api/v1/edits"),
            ("GET", "/api/v1/actions"),
            ("POST", "/api/v1/actions/mod/run"),
            ("GET", "/api/v1/files/view"),
            ("GET", "/api/v1/files/tree"),
            ("POST", "/api/v1/graphql"),
            ("POST", "/graphql"),
            ("GET", "/api/tasks/runs"),
            ("POST", "/api/tasks/tests/build"),
            ("POST", "/api/agent/sessions"),
            ("GET", "/views/_files/custom/index.html"),
            ("POST", "/publish"),
            ("POST", "/git/merge"),
            ("POST", "/checkout"),
            ("POST", "/exec"),
            ("POST", "/shell"),
            ("POST", "/mcp"),
            ("POST", "/models"),
            ("POST", "/webhook"),  # not configured on default server
        ):
            status, _, _ = _json_http(
                self.server,
                method,
                path,
                token="tok-alice-001",
                payload={"x": 1} if method == "POST" else None,
            )
            self.assertEqual(status, 404, f"{method} {path}")

        # Mutation methods on registered routes -> 405
        for method, path in (
            ("PUT", "/read"),
            ("PATCH", "/read"),
            ("DELETE", "/read"),
            ("PUT", "/search"),
            ("POST", "/status"),
            ("POST", "/capabilities"),
            ("GET", "/search"),
            ("GET", "/read"),
        ):
            status, headers, _ = _json_http(self.server, method, path, token="tok-alice-001")
            self.assertEqual(status, 405, f"{method} {path}")
            self.assertIn("allow", headers)

        # Forged headers -> 403 FORBIDDEN_OVERRIDE
        for header_name, header_val in (
            ("X-Rhizome-Read-Write", "true"),
            ("X-Rhizome-Mode", "write"),
            ("X-Capability-Override", "edit,save,shell"),
            ("X-Vault", "other-vault"),
            ("X-Subject", "bob"),
            ("X-Model", "gpt-override"),
            ("X-HTTP-Method-Override", "PUT"),
        ):
            status, _, data = _json_http(
                self.server,
                "GET",
                "/status",
                token="tok-alice-001",
                extra_headers={header_name: header_val},
            )
            self.assertEqual(status, 403, header_name)
            self.assertEqual(data["code"], "FORBIDDEN_OVERRIDE")

        # Forged body overrides on /search and /read -> 403 FORBIDDEN_OVERRIDE
        for extra_key, extra_val in (
            ("write", True),
            ("readWrite", True),
            ("readOnly", False),
            ("capabilities", ["write", "exec"]),
            ("vault", "other-vault"),
            ("subject", "bob"),
            ("model", "gpt-custom"),
            ("effort", "high"),
            ("shell", "id"),
            ("task", "deploy"),
        ):
            status, _, data = _json_http(
                self.server,
                "POST",
                "/search",
                token="tok-alice-001",
                payload={"generation": 1, "query": "Alpha", extra_key: extra_val},
            )
            self.assertEqual(status, 403, extra_key)
            self.assertEqual(data["code"], "FORBIDDEN_OVERRIDE")

        self.assertEqual(self.backend.calls, [])

    def test_synthetic_assistant_discovery_dispatch_and_forgery_denials(self) -> None:
        assistant = hosted_web.SyntheticAssistant(self.server.base_url, "tok-alice-001")

        # Discover tools from shared allowlist
        status, disc = assistant.discover_tools()
        self.assertEqual(status, 200)
        self.assertEqual(disc["mode"], "read-only")
        self.assertIsNone(disc["provider"])
        self.assertFalse(disc["modelSelectionAllowed"])
        tool_names = [t["name"] for t in disc["tools"]]
        self.assertEqual(tool_names, ["search", "read"])
        self.assertTrue(all(t["readOnly"] is True for t in disc["tools"]))

        # Allowed search and read work through identical backend enforcement
        status, s_res = assistant.search(1, "Alpha")
        self.assertEqual(status, 200)
        self.assertEqual(s_res["tool"], "search")
        h1 = s_res["result"]["handles"][0]

        status, r_res = assistant.read(1, h1)
        self.assertEqual(status, 200)
        self.assertEqual(r_res["tool"], "read")
        self.assertIn("# Alpha v1", r_res["result"]["content"])

        self.backend.calls.clear()

        # Disallowed tool calls -> 403 FORBIDDEN_OPERATION with zero backend calls
        for forbidden_tool in (
            "write",
            "edit",
            "save",
            "delete",
            "shell",
            "exec",
            "bash",
            "code_mode",
            "run_task",
            "delegate",
            "subagent",
            "mcp_call",
            "set_model",
            "change_provider",
            "publish",
            "status",
            "events",
        ):
            status, err = assistant.call_tool(forbidden_tool, {"generation": 1})
            self.assertEqual(status, 403, forbidden_tool)
            self.assertEqual(err["code"], "FORBIDDEN_OPERATION")

        # Forged top-level options & nested argument options -> 403 FORBIDDEN_OVERRIDE
        for forged in (
            {"write": True},
            {"readWrite": True},
            {"model": "gpt-6.2"},
            {"provider": "openai"},
            {"effort": "high"},
            {"fallback": "other"},
            {"vault": "other-vault"},
            {"subject": "bob"},
            {"capabilities": ["write"]},
        ):
            status, err = assistant.call_tool(
                "search", {"generation": 1, "query": "Alpha"}, extra_payload=forged
            )
            self.assertEqual(status, 403, repr(forged))
            self.assertEqual(err["code"], "FORBIDDEN_OVERRIDE")

            status, err = assistant.call_tool(
                "search", {"generation": 1, "query": "Alpha", **forged}
            )
            self.assertEqual(status, 403, f"nested {forged!r}")
            self.assertEqual(err["code"], "FORBIDDEN_OVERRIDE")

        self.assertEqual(self.backend.calls, [])

        # Revoked subject cannot discover or invoke assistant tools
        self.backend.revoke("alice")
        status, _ = assistant.discover_tools()
        self.assertEqual(status, 403)
        status, _ = assistant.search(1, "Alpha")
        self.assertEqual(status, 403)
        status, _ = assistant.read(1, h1)
        self.assertEqual(status, 403)

    def test_sse_invalidation_reconnect_and_per_subscriber_revocation(self) -> None:
        # Unauthenticated /events -> 401
        status, _, _ = _raw_http(self.server, "GET", "/events")
        self.assertEqual(status, 401)

        # Open two concurrent subscribers: alice and bob
        conn_a = http.client.HTTPConnection("127.0.0.1", self.server.server_port, timeout=5.0)
        conn_b = http.client.HTTPConnection("127.0.0.1", self.server.server_port, timeout=5.0)
        try:
            conn_a.request("GET", "/events", headers={"Cookie": "rzm_session=tok-alice-001"})
            resp_a = conn_a.getresponse()
            self.assertEqual(resp_a.status, 200)
            self.assertIn("text/event-stream", resp_a.getheader("Content-Type", ""))

            conn_b.request("GET", "/events", headers={"Cookie": "rzm_session=tok-bob-002"})
            resp_b = conn_b.getresponse()
            self.assertEqual(resp_b.status, 200)

            ev_a0 = _read_sse_event(resp_a)
            ev_b0 = _read_sse_event(resp_b)
            self.assertIsNotNone(ev_a0)
            self.assertIsNotNone(ev_b0)
            assert ev_a0 is not None and ev_b0 is not None
            self.assertEqual(ev_a0["event"], "status")
            self.assertEqual(ev_a0["id"], "1")
            payload_a0 = json.loads(ev_a0["data"])
            self.assertEqual(set(payload_a0.keys()), {"generation", "revision", "stale", "reason"})
            # Never leak note paths or content in SSE frames
            self.assertNotIn("alpha.md", ev_a0["data"])
            self.assertNotIn("First published", ev_a0["data"])

            # Stale transition without generation advance still emits invalidation
            self.backend.set_stale(True, "indexer busy")
            ev_a1 = _read_sse_event(resp_a)
            ev_b1 = _read_sse_event(resp_b)
            assert ev_a1 is not None and ev_b1 is not None
            self.assertEqual(ev_a1["event"], "revision")
            self.assertEqual(json.loads(ev_a1["data"])["stale"], True)
            self.assertEqual(json.loads(ev_a1["data"])["reason"], "indexer busy")
            self.assertEqual(json.loads(ev_b1["data"])["stale"], True)

            # Revoke bob BEFORE advancing generation: bob must receive ZERO post-revocation events and close!
            self.backend.revoke("bob")
            self.backend.advance(revision="rev-0002", stale=False, reason="")

            ev_a2 = _read_sse_event(resp_a)
            assert ev_a2 is not None
            self.assertEqual(ev_a2["event"], "revision")
            self.assertEqual(ev_a2["id"], "2")
            self.assertEqual(json.loads(ev_a2["data"])["generation"], 2)

            # Bob's stream must end cleanly without receiving generation 2
            ev_b_after = _read_sse_event(resp_b)
            self.assertIsNone(ev_b_after)
        finally:
            conn_a.close()
            conn_b.close()

        # Reconnect with Last-Event-ID: 1 when backend is at gen 2 -> immediate revision event
        conn_r = http.client.HTTPConnection("127.0.0.1", self.server.server_port, timeout=5.0)
        try:
            conn_r.request(
                "GET",
                "/events",
                headers={"Cookie": "rzm_session=tok-alice-001", "Last-Event-ID": "1"},
            )
            resp_r = conn_r.getresponse()
            self.assertEqual(resp_r.status, 200)
            ev_r = _read_sse_event(resp_r)
            assert ev_r is not None
            self.assertEqual(ev_r["event"], "revision")
            self.assertEqual(ev_r["id"], "2")
            self.assertEqual(json.loads(ev_r["data"])["generation"], 2)
        finally:
            conn_r.close()

        # Revoked bob cannot open new /events stream -> 403
        status, _, err = _json_http(self.server, "GET", "/events", token="tok-bob-002")
        self.assertEqual(status, 403)
        self.assertEqual(err["code"], "FORBIDDEN")

    def test_shutdown_with_active_sse_does_not_hang(self) -> None:
        conn = http.client.HTTPConnection("127.0.0.1", self.server.server_port, timeout=5.0)
        try:
            conn.request("GET", "/events", headers={"Cookie": "rzm_session=tok-alice-001"})
            resp = conn.getresponse()
            self.assertEqual(resp.status, 200)
            ev = _read_sse_event(resp)
            self.assertIsNotNone(ev)

            t0 = time.monotonic()
            self.server.shutdown()
            self.server.server_close()
            elapsed = time.monotonic() - t0
            self.assertLess(elapsed, 2.0)
        finally:
            conn.close()

    def test_sse_session_removal_subscriber_cap_and_unexpected_backend_error(self) -> None:
        # Removing bob's session token from sessions disconnects bob's SSE stream cleanly
        conn_b = http.client.HTTPConnection("127.0.0.1", self.server.server_port, timeout=5.0)
        try:
            conn_b.request("GET", "/events", headers={"Cookie": "rzm_session=tok-bob-002"})
            resp_b = conn_b.getresponse()
            self.assertEqual(resp_b.status, 200)
            self.assertIsNotNone(_read_sse_event(resp_b))
            self.sessions.pop("tok-bob-002", None)
            self.backend.advance(revision="rev-after-logout")
            self.assertIsNone(_read_sse_event(resp_b))
        finally:
            conn_b.close()

        # Unexpected non-contract exception maps to 503 without leaking details
        class BrokenBackend:
            def status(self, subject: str) -> dict[str, Any]:
                raise OSError("secret-internal-disk-path:/private/key")

        broken_srv = hosted_web.serve(BrokenBackend(), {"tok": "alice"}, max_subscribers=1, poll_interval=0.04)
        try:
            status, _, data = _json_http(broken_srv, "GET", "/status", token="tok")
            self.assertEqual(status, 503)
            self.assertEqual(data["code"], "UNAVAILABLE")
            self.assertNotIn("secret-internal-disk-path", json.dumps(data))
        finally:
            broken_srv.shutdown()
            broken_srv.server_close()

        # max_subscribers enforces bounded SSE fan-out and releases slot on disconnect
        capped_srv = hosted_web.serve(
            self.backend, {"tok": "alice"}, max_subscribers=1, poll_interval=0.04
        )
        conn1 = http.client.HTTPConnection("127.0.0.1", capped_srv.server_port, timeout=5.0)
        try:
            conn1.request("GET", "/events", headers={"Cookie": "rzm_session=tok"})
            resp1 = conn1.getresponse()
            self.assertEqual(resp1.status, 200)
            self.assertIsNotNone(_read_sse_event(resp1))

            status2, _, err2 = _json_http(capped_srv, "GET", "/events", token="tok")
            self.assertEqual(status2, 503)
            self.assertEqual(err2["code"], "TOO_MANY_SUBSCRIBERS")
        finally:
            conn1.close()
            capped_srv.shutdown()
            capped_srv.server_close()


class HostedWebhookTests(unittest.TestCase):
    def test_optional_webhook_receives_exact_raw_body_and_headers(self) -> None:
        backend = FakeHostedBackend()
        secret = b"test-webhook-secret"
        received: list[tuple[dict[str, str], bytes]] = []

        def verify_webhook(headers: dict[str, str], body: bytes) -> int:
            received.append((headers, body))
            sig = headers.get("X-Hub-Signature-256", "")
            expected = "sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest()
            if not hmac.compare_digest(sig, expected):
                return 403
            return 202

        server = hosted_web.serve(backend, {"tok": "alice"}, webhook=verify_webhook, poll_interval=0.05)
        try:
            raw_payload = b'{"ref":"refs/heads/main","after":"deadbeef"}'
            good_sig = "sha256=" + hmac.new(secret, raw_payload, hashlib.sha256).hexdigest()

            # Valid signed webhook without any session cookie -> 202
            status, _, body = _raw_http(
                server,
                "POST",
                "/webhook",
                headers={
                    "Content-Type": "application/json",
                    "X-GitHub-Event": "push",
                    "X-GitHub-Delivery": "deliv-1",
                    "x-hub-signature-256": good_sig,
                },
                body=raw_payload,
            )
            self.assertEqual(status, 202)
            self.assertEqual(json.loads(body), {"status": 202})
            self.assertEqual(len(received), 1)
            hdrs, got_body = received[0]
            self.assertIsInstance(hdrs, dict)
            self.assertEqual(got_body, raw_payload)
            self.assertEqual(hdrs.get("x-github-event"), "push")
            self.assertEqual(hdrs.get("X-GitHub-Delivery"), "deliv-1")

            # Bad signature -> 403 from callback
            status, _, _ = _raw_http(
                server,
                "POST",
                "/webhook",
                headers={"X-Hub-Signature-256": "sha256=bad"},
                body=raw_payload,
            )
            self.assertEqual(status, 403)

            # Wrong method -> 405
            status, _, _ = _raw_http(server, "GET", "/webhook")
            self.assertEqual(status, 405)

            # Cross-origin browser Origin rejected -> 403
            status, _, _ = _raw_http(
                server,
                "POST",
                "/webhook",
                headers={"Origin": "http://evil.example", "X-Hub-Signature-256": good_sig},
                body=raw_payload,
            )
            self.assertEqual(status, 403)

            # Oversized payload rejected before invoking callback -> 413
            before = len(received)
            status, _, _ = _raw_http(
                server,
                "POST",
                "/webhook",
                headers={"Content-Length": str(hosted_web.MAX_WEBHOOK_BODY_BYTES + 1)},
                body=b"",
            )
            self.assertEqual(status, 413)
            self.assertEqual(len(received), before)
        finally:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    unittest.main()
