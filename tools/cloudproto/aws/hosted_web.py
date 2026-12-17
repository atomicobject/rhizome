"""Dedicated hosted read-only HTTP/SSE server and shared policy allowlist (SPEC-0150 US5).

Python 3.12 standard library only. Serves a compact read-only Markdown search/view
surface bound to 127.0.0.1 with HttpOnly cookie authentication (``rzm_session``),
strict Host/Origin checks, server-owned allowlisted operations shared across the
browser and synthetic assistant, generation-bound search/read dispatch, per-subscriber
authorized SSE invalidations, and an optional raw-body ``POST /webhook`` receiver.
"""

from __future__ import annotations

import hmac
import http.client
import json
import re
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from collections.abc import Callable
from dataclasses import dataclass
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

SESSION_COOKIE_NAME = "rzm_session"
MAX_TOKEN_BYTES = 256
MAX_REQUEST_BODY_BYTES = 4096
MAX_WEBHOOK_BODY_BYTES = 1024 * 1024
MAX_QUERY_BYTES = 1024
MAX_NOTE_BYTES = 4 * 1024 * 1024

DEFAULT_POLL_INTERVAL = 0.2
MIN_POLL_INTERVAL = 0.02
MAX_POLL_INTERVAL = 5.0
DEFAULT_HEARTBEAT_INTERVAL = 15.0
DEFAULT_MAX_SUBSCRIBERS = 32

NOTE_HANDLE_RE = re.compile(r"^n_[0-9a-f]{32}_([0-9a-f]{32})$")
STABLE_HANDLE_RE = re.compile(r"^s_([0-9a-f]{32})$")

CONTENT_SECURITY_POLICY = (
    "default-src 'none'; "
    "script-src 'self'; "
    "style-src 'self'; "
    "connect-src 'self'; "
    "img-src 'none'; "
    "font-src 'none'; "
    "frame-src 'none'; "
    "object-src 'none'; "
    "base-uri 'none'; "
    "form-action 'none'; "
    "frame-ancestors 'none'"
)

_UI_DIR = Path(__file__).resolve().parent / "hosted_ui"
_STATIC_ASSETS: dict[str, tuple[str, str]] = {
    "/": ("index.html", "text/html; charset=utf-8"),
    "/assets/styles.css": ("styles.css", "text/css; charset=utf-8"),
    "/assets/app.js": ("app.js", "application/javascript; charset=utf-8"),
}

# Client-supplied keys or headers that attempt capability, write, scope, execution,
# or model-setting forgery. Any presence fails closed with 403 Forbidden.
_FORGED_BODY_KEYS: frozenset[str] = frozenset(
    {
        "action",
        "actions",
        "agent",
        "agents",
        "allowwrite",
        "allow_write",
        "api_key",
        "apikey",
        "bash",
        "branch",
        "capabilities",
        "capability",
        "checkout",
        "code",
        "command",
        "commit",
        "create",
        "delegate",
        "delete",
        "edit",
        "edits",
        "effort",
        "endpoint",
        "eval",
        "exec",
        "fallback",
        "git",
        "harness",
        "max_tokens",
        "maxtokens",
        "mcp",
        "mode",
        "model",
        "models",
        "override",
        "patch",
        "path",
        "permissions",
        "plugin",
        "plugins",
        "prompt",
        "provider",
        "publish",
        "put",
        "readonly",
        "read_only",
        "readwrite",
        "read_write",
        "ref",
        "remove",
        "rename",
        "repo",
        "repository",
        "role",
        "run",
        "save",
        "script",
        "sh",
        "shell",
        "subagent",
        "subagents",
        "subject",
        "system",
        "task",
        "tasks",
        "temperature",
        "token",
        "tools",
        "update",
        "url",
        "vault",
        "write",
        "zsh",
    }
)

_FORGED_HEADER_PREFIXES: tuple[str, ...] = (
    "x-rhizome-",
    "x-capability",
    "x-capabilities",
    "x-write",
    "x-read-write",
    "x-model",
    "x-provider",
    "x-vault",
    "x-subject",
    "x-override",
    "x-http-method-override",
    "x-method-override",
)

_DISABLED_CAPABILITIES: tuple[str, ...] = (
    "edit",
    "save",
    "delete",
    "tasks",
    "actions",
    "code-mode",
    "plugins",
    "mcp",
    "subagents",
    "local-harness",
    "repository-views",
    "live-assistant",
    "model-picker",
)


@dataclass(frozen=True)
class OperationSpec:
    """Single server-owned operation definition used for discovery and dispatch."""

    name: str
    method: str
    path: str
    browser_exposed: bool
    assistant_tool: bool
    description: str
    input_fields: tuple[str, ...]
    required_fields: tuple[str, ...]
    parameter_schema: dict[str, Any] | None = None


# Single authoritative allowlist driving browser capabilities, synthetic assistant
# tool discovery, and server-side request/tool dispatch.
ALLOWED_OPERATIONS: tuple[OperationSpec, ...] = (
    OperationSpec(
        name="status",
        method="GET",
        path="/status",
        browser_exposed=True,
        assistant_tool=False,
        description="Read current published generation, revision, and stale status.",
        input_fields=(),
        required_fields=(),
    ),
    OperationSpec(
        name="capabilities",
        method="GET",
        path="/capabilities",
        browser_exposed=True,
        assistant_tool=False,
        description="Read server-owned read-only policy and enabled operations.",
        input_fields=(),
        required_fields=(),
    ),
    OperationSpec(
        name="events",
        method="GET",
        path="/events",
        browser_exposed=True,
        assistant_tool=False,
        description="Subscribe to authorized generation and stale invalidation events.",
        input_fields=(),
        required_fields=(),
    ),
    OperationSpec(
        name="search",
        method="POST",
        path="/search",
        browser_exposed=True,
        assistant_tool=True,
        description="Search published notes in the current read-only generation.",
        input_fields=("generation", "query"),
        required_fields=("generation", "query"),
        parameter_schema={
            "type": "object",
            "additionalProperties": False,
            "required": ["generation", "query"],
            "properties": {
                "generation": {"type": "integer", "minimum": 0},
                "query": {"type": "string", "minLength": 1, "maxLength": MAX_QUERY_BYTES},
            },
        },
    ),
    OperationSpec(
        name="read",
        method="POST",
        path="/read",
        browser_exposed=True,
        assistant_tool=True,
        description="Read Markdown bytes for one published note handle in a generation.",
        input_fields=("generation", "handle"),
        required_fields=("generation", "handle"),
        parameter_schema={
            "type": "object",
            "additionalProperties": False,
            "required": ["generation", "handle"],
            "properties": {
                "generation": {"type": "integer", "minimum": 0},
                "handle": {
                    "type": "string",
                    "pattern": r"^(n_[0-9a-f]{32}_[0-9a-f]{32}|s_[0-9a-f]{32})$",
                },
            },
        },
    ),
)

OPERATIONS_BY_NAME: dict[str, OperationSpec] = {op.name: op for op in ALLOWED_OPERATIONS}
OPERATIONS_BY_PATH: dict[str, OperationSpec] = {op.path: op for op in ALLOWED_OPERATIONS}
ASSISTANT_TOOLS: dict[str, OperationSpec] = {
    op.name: op for op in ALLOWED_OPERATIONS if op.assistant_tool
}


def capabilities_payload() -> dict[str, Any]:
    """Build the browser/client capability document from ``ALLOWED_OPERATIONS``."""
    browser_ops = sorted(op.name for op in ALLOWED_OPERATIONS if op.browser_exposed)
    assistant_tools = sorted(ASSISTANT_TOOLS.keys())
    return {
        "mode": "read-only",
        "readOnly": True,
        "operations": browser_ops,
        "assistantTools": assistant_tools,
        "controls": {
            "search": "search" in browser_ops,
            "read": "read" in browser_ops,
            "refresh": "status" in browser_ops,
            "events": "events" in browser_ops,
            "edit": False,
            "save": False,
            "delete": False,
            "tasks": False,
            "actions": False,
            "assistant": False,
            "modelPicker": False,
        },
        "disabled": list(_DISABLED_CAPABILITIES),
    }


def assistant_tools_payload() -> dict[str, Any]:
    """Build the synthetic assistant tool discovery payload from ``ALLOWED_OPERATIONS``."""
    tools = [
        {
            "name": op.name,
            "description": op.description,
            "readOnly": True,
            "parameters": op.parameter_schema,
        }
        for op in ALLOWED_OPERATIONS
        if op.assistant_tool
    ]
    return {
        "mode": "read-only",
        "readOnly": True,
        "provider": None,
        "modelSelectionAllowed": False,
        "tools": tools,
    }


def stable_handle_for(handle: str) -> str:
    """Return ``s_<32hex-stable>`` for a valid per-open or stable handle."""
    match = NOTE_HANDLE_RE.fullmatch(handle)
    if match:
        return f"s_{match.group(1)}"
    match = STABLE_HANDLE_RE.fullmatch(handle)
    if match:
        return handle
    raise ValueError("invalid note handle format")


class CaseInsensitiveHeaders(dict[str, str]):
    """``dict[str, str]`` supporting case-insensitive header lookups for webhooks."""

    def __init__(self, pairs: list[tuple[str, str]]) -> None:
        merged: dict[str, list[str]] = {}
        original_key: dict[str, str] = {}
        for k, v in pairs:
            lk = k.lower()
            if lk not in original_key:
                original_key[lk] = k
                merged[lk] = [v]
            else:
                merged[lk].append(v)
        items = {original_key[lk]: ", ".join(vs) for lk, vs in merged.items()}
        super().__init__(items)
        self._lower_map: dict[str, str] = {k.lower(): v for k, v in items.items()}

    def __contains__(self, key: object) -> bool:
        if isinstance(key, str):
            return key.lower() in self._lower_map
        return False

    def __getitem__(self, key: str) -> str:
        if isinstance(key, str):
            lk = key.lower()
            if lk in self._lower_map:
                return self._lower_map[lk]
        raise KeyError(key)

    def get(self, key: str, default: Any = None) -> Any:
        if isinstance(key, str):
            return self._lower_map.get(key.lower(), default)
        return default


class _RequestRejected(Exception):
    def __init__(self, status: int, error: str, code: str, message: str, *, retry: bool = False) -> None:
        super().__init__(message)
        self.status = status
        self.error = error
        self.code = code
        self.message = message
        self.retry = retry


def _validate_status_dict(raw: Any) -> dict[str, Any]:
    if not isinstance(raw, dict):
        raise ValueError("backend.status() must return a dict")
    generation = raw.get("generation")
    revision = "" if raw.get("revision") is None else raw.get("revision")
    stale = raw.get("stale")
    reason = "" if raw.get("reason") is None else raw.get("reason")
    if not isinstance(generation, int) or isinstance(generation, bool) or generation < 0:
        raise ValueError("status.generation must be a non-negative int")
    if not isinstance(revision, str):
        raise ValueError("status.revision must be a str")
    if not isinstance(stale, bool):
        raise ValueError("status.stale must be a bool")
    if not isinstance(reason, str):
        raise ValueError("status.reason must be a str")
    return {
        "generation": generation,
        "revision": revision,
        "stale": stale,
        "reason": reason,
    }


def _validate_generation(value: Any) -> int:
    if not isinstance(value, int) or isinstance(value, bool) or value < 0:
        raise _RequestRejected(
            HTTPStatus.BAD_REQUEST,
            "invalid_request",
            "INVALID_GENERATION",
            "generation must be a non-negative integer.",
        )
    return value


def _validate_query(value: Any) -> str:
    if not isinstance(value, str):
        raise _RequestRejected(
            HTTPStatus.BAD_REQUEST,
            "invalid_request",
            "INVALID_QUERY",
            "query must be a string.",
        )
    trimmed = value.strip()
    if not trimmed or len(value.encode("utf-8")) > MAX_QUERY_BYTES:
        raise _RequestRejected(
            HTTPStatus.BAD_REQUEST,
            "invalid_request",
            "INVALID_QUERY",
            "query must be non-empty and at most 1024 UTF-8 bytes.",
        )
    return value


def _validate_read_handle(value: Any) -> tuple[str, str]:
    if not isinstance(value, str):
        raise _RequestRejected(
            HTTPStatus.BAD_REQUEST,
            "invalid_request",
            "INVALID_HANDLE",
            "handle must be a string.",
        )
    try:
        stable = stable_handle_for(value)
    except ValueError as exc:
        raise _RequestRejected(
            HTTPStatus.BAD_REQUEST,
            "invalid_request",
            "INVALID_HANDLE",
            "handle must match n_<32hex>_<32hex> or s_<32hex>.",
        ) from exc
    return value, stable


def _check_allowed_keys(payload: dict[str, Any], allowed: tuple[str, ...]) -> None:
    allowed_set = set(allowed)
    for key in payload:
        if not isinstance(key, str):
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "INVALID_FIELD",
                "request keys must be strings.",
            )
        if key not in allowed_set:
            if key.lower() in _FORGED_BODY_KEYS:
                raise _RequestRejected(
                    HTTPStatus.FORBIDDEN,
                    "forbidden_override",
                    "FORBIDDEN_OVERRIDE",
                    f"field '{key}' is forbidden in hosted read-only mode.",
                )
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "UNKNOWN_FIELD",
                f"unexpected field '{key}'.",
            )


def _check_required_keys(payload: dict[str, Any], required: tuple[str, ...]) -> None:
    for key in required:
        if key not in payload:
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "MISSING_FIELD",
                f"missing required field '{key}'.",
            )


def _map_backend_error(exc: Exception) -> _RequestRejected:
    if isinstance(exc, PermissionError):
        return _RequestRejected(
            HTTPStatus.FORBIDDEN,
            "forbidden",
            "FORBIDDEN",
            "Access denied.",
        )
    if isinstance(exc, LookupError):
        return _RequestRejected(
            HTTPStatus.NOT_FOUND,
            "removed",
            "REMOVED",
            "Note was removed or not found.",
        )
    if isinstance(exc, RuntimeError):
        return _RequestRejected(
            HTTPStatus.CONFLICT,
            "stale",
            "STALE",
            "Published revision is stale; refresh and retry.",
            retry=True,
        )
    return _RequestRejected(
        HTTPStatus.SERVICE_UNAVAILABLE,
        "unavailable",
        "UNAVAILABLE",
        "Backend temporarily unavailable.",
    )


def _load_static_assets() -> dict[str, tuple[bytes, str]]:
    loaded: dict[str, tuple[bytes, str]] = {}
    for route, (filename, content_type) in _STATIC_ASSETS.items():
        asset_path = (_UI_DIR / filename).resolve()
        if asset_path.parent != _UI_DIR.resolve() or not asset_path.is_file():
            raise FileNotFoundError(f"missing hosted_ui asset: {asset_path}")
        loaded[route] = (asset_path.read_bytes(), content_type)
    return loaded


class HostedServer(ThreadingHTTPServer):
    """Loopback ThreadingHTTPServer with coordinated SSE teardown."""

    daemon_threads = True
    allow_reuse_address = True

    def __init__(
        self,
        backend: Any,
        sessions: dict[str, str],
        webhook: Callable[[dict[str, str], bytes], int] | None,
        *,
        poll_interval: float,
        heartbeat_interval: float,
        max_subscribers: int,
    ) -> None:
        self.backend = backend
        self.sessions = sessions
        self.webhook = webhook
        self.poll_interval = poll_interval
        self.heartbeat_interval = heartbeat_interval
        self.max_subscribers = max_subscribers
        self.static_assets = _load_static_assets()
        self.stop_event = threading.Event()
        self._sub_lock = threading.Lock()
        self._active_subscribers = 0
        self._serve_thread: threading.Thread | None = None
        self._shutdown_lock = threading.Lock()
        self._shutdown_done = False
        super().__init__(("127.0.0.1", 0), _HostedRequestHandler)

    @property
    def base_url(self) -> str:
        return f"http://127.0.0.1:{self.server_port}"

    @property
    def expected_host(self) -> str:
        return f"127.0.0.1:{self.server_port}"

    @property
    def expected_origin(self) -> str:
        return f"http://127.0.0.1:{self.server_port}"

    def acquire_subscriber_slot(self) -> bool:
        with self._sub_lock:
            if self._active_subscribers >= self.max_subscribers:
                return False
            self._active_subscribers += 1
            return True

    def release_subscriber_slot(self) -> None:
        with self._sub_lock:
            self._active_subscribers = max(0, self._active_subscribers - 1)

    def resolve_session_subject(self, token: str | None) -> str | None:
        if not token or not isinstance(token, str):
            return None
        if len(token.encode("utf-8")) > MAX_TOKEN_BYTES:
            return None
        matched_subject: str | None = None
        # Constant-time scan across configured sessions; never short-circuit on match.
        for candidate_token, candidate_subject in list(self.sessions.items()):
            if not isinstance(candidate_token, str) or not candidate_token:
                continue
            if not isinstance(candidate_subject, str) or not candidate_subject:
                continue
            if hmac.compare_digest(token, candidate_token):
                matched_subject = candidate_subject
        return matched_subject

    def start_background(self) -> None:
        thread = threading.Thread(
            target=self.serve_forever,
            kwargs={"poll_interval": 0.05},
            name=f"hosted-web-{self.server_port}",
            daemon=True,
        )
        self._serve_thread = thread
        thread.start()

    def shutdown(self) -> None:
        self.stop_event.set()
        with self._shutdown_lock:
            if self._shutdown_done:
                return
            self._shutdown_done = True
        super().shutdown()
        if self._serve_thread is not None and self._serve_thread is not threading.current_thread():
            self._serve_thread.join(timeout=5.0)

    def server_close(self) -> None:
        self.stop_event.set()
        super().server_close()


class _HostedRequestHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    timeout = 10.0
    server: HostedServer

    def log_message(self, format: str, *args: Any) -> None:
        # Never emit request/header/token/note details to stderr.
        return

    def do_GET(self) -> None:
        self._handle("GET")

    def do_POST(self) -> None:
        self._handle("POST")

    def do_PUT(self) -> None:
        self._handle("PUT")

    def do_PATCH(self) -> None:
        self._handle("PATCH")

    def do_DELETE(self) -> None:
        self._handle("DELETE")

    def do_HEAD(self) -> None:
        self._handle("HEAD")

    def do_OPTIONS(self) -> None:
        self._handle("OPTIONS")

    def _registered_methods_for(self, path: str) -> tuple[str, ...] | None:
        if path in self.server.static_assets:
            return ("GET",)
        if path in OPERATIONS_BY_PATH:
            return (OPERATIONS_BY_PATH[path].method,)
        if path == "/assistant/tools":
            return ("GET",)
        if path == "/assistant/call":
            return ("POST",)
        if path == "/webhook" and self.server.webhook is not None:
            return ("POST",)
        return None

    def _handle(self, method: str) -> None:
        self.close_connection = True
        try:
            self._check_peer_and_host()
            parsed = urllib.parse.urlsplit(self.path)
            if parsed.query:
                raise _RequestRejected(
                    HTTPStatus.BAD_REQUEST,
                    "invalid_request",
                    "QUERY_NOT_ALLOWED",
                    "Query parameters and credential URLs are not permitted.",
                )
            path = parsed.path

            if path == "/webhook":
                if self.server.webhook is None:
                    raise _RequestRejected(
                        HTTPStatus.NOT_FOUND,
                        "not_found",
                        "NOT_FOUND",
                        "Route not found.",
                    )
                if method != "POST":
                    self._send_method_not_allowed(("POST",))
                    return
                self._check_origin(is_api=False, is_post=True, allow_webhook=True)
                self._handle_webhook()
                return

            self._check_forged_headers()

            allowed_methods = self._registered_methods_for(path)
            if allowed_methods is None:
                raise _RequestRejected(
                    HTTPStatus.NOT_FOUND,
                    "not_found",
                    "NOT_FOUND",
                    "Operation not registered.",
                )
            if method not in allowed_methods:
                self._send_method_not_allowed(allowed_methods)
                return

            if path in self.server.static_assets:
                self._check_origin(is_api=False, is_post=False, allow_webhook=False)
                self._handle_static(path)
                return

            self._check_origin(is_api=True, is_post=(method == "POST"), allow_webhook=False)
            token, subject = self._authenticate_cookie()

            if path == "/status":
                self._handle_status(subject)
            elif path == "/capabilities":
                self._handle_capabilities(subject)
            elif path == "/events":
                self._handle_events(token, subject)
            elif path == "/search":
                self._handle_search(subject)
            elif path == "/read":
                self._handle_read(subject)
            elif path == "/assistant/tools":
                self._handle_assistant_tools(subject)
            elif path == "/assistant/call":
                self._handle_assistant_call(subject)
            else:
                raise _RequestRejected(
                    HTTPStatus.NOT_FOUND,
                    "not_found",
                    "NOT_FOUND",
                    "Operation not registered.",
                )
        except _RequestRejected as rejected:
            payload: dict[str, Any] = {
                "error": rejected.error,
                "code": rejected.code,
                "message": rejected.message,
            }
            if rejected.retry:
                payload["retry"] = True
            self._send_json(rejected.status, payload)
        except (BrokenPipeError, ConnectionResetError):
            return
        except Exception:
            self._send_json(
                HTTPStatus.INTERNAL_SERVER_ERROR,
                {
                    "error": "internal_error",
                    "code": "INTERNAL_ERROR",
                    "message": "Internal server error.",
                },
            )

    def _check_peer_and_host(self) -> None:
        peer_ip = self.client_address[0] if self.client_address else ""
        if peer_ip != "127.0.0.1":
            raise _RequestRejected(
                HTTPStatus.FORBIDDEN,
                "forbidden_peer",
                "FORBIDDEN_PEER",
                "Only loopback connections are allowed.",
            )
        hosts = self.headers.get_all("Host") or []
        if len(hosts) != 1 or hosts[0].strip().lower() != self.server.expected_host:
            raise _RequestRejected(
                HTTPStatus.FORBIDDEN,
                "forbidden_host",
                "FORBIDDEN_HOST",
                "Request Host header is not allowed.",
            )

    def _check_forged_headers(self) -> None:
        for header_name in self.headers.keys():
            lname = header_name.lower()
            for prefix in _FORGED_HEADER_PREFIXES:
                if lname.startswith(prefix):
                    raise _RequestRejected(
                        HTTPStatus.FORBIDDEN,
                        "forbidden_override",
                        "FORBIDDEN_OVERRIDE",
                        "Capability or scope override headers are forbidden.",
                    )

    def _check_origin(self, *, is_api: bool, is_post: bool, allow_webhook: bool) -> None:
        origins = self.headers.get_all("Origin") or []
        if len(origins) > 1:
            raise _RequestRejected(
                HTTPStatus.FORBIDDEN,
                "forbidden_origin",
                "FORBIDDEN_ORIGIN",
                "Multiple Origin headers are not allowed.",
            )
        if len(origins) == 1:
            origin = origins[0].strip()
            if origin != self.server.expected_origin:
                raise _RequestRejected(
                    HTTPStatus.FORBIDDEN,
                    "forbidden_origin",
                    "FORBIDDEN_ORIGIN",
                    "Cross-origin requests are not allowed.",
                )

        if allow_webhook:
            return

        fetch_sites = self.headers.get_all("Sec-Fetch-Site") or []
        if len(fetch_sites) > 1:
            raise _RequestRejected(
                HTTPStatus.FORBIDDEN,
                "forbidden_origin",
                "FORBIDDEN_ORIGIN",
                "Invalid Sec-Fetch-Site header.",
            )
        if len(fetch_sites) == 1:
            site = fetch_sites[0].strip().lower()
            if is_post:
                if site != "same-origin":
                    raise _RequestRejected(
                        HTTPStatus.FORBIDDEN,
                        "forbidden_origin",
                        "FORBIDDEN_ORIGIN",
                        "Cross-site POST requests are not allowed.",
                    )
            elif is_api:
                if site not in ("same-origin", "none"):
                    raise _RequestRejected(
                        HTTPStatus.FORBIDDEN,
                        "forbidden_origin",
                        "FORBIDDEN_ORIGIN",
                        "Cross-site API requests are not allowed.",
                    )

    def _authenticate_cookie(self) -> tuple[str, str]:
        cookie_headers = self.headers.get_all("Cookie") or []
        token: str | None = None
        for raw_header in cookie_headers:
            for part in raw_header.split(";"):
                crumb = part.strip()
                if not crumb:
                    continue
                if "=" not in crumb:
                    raise _RequestRejected(
                        HTTPStatus.UNAUTHORIZED,
                        "unauthenticated",
                        "UNAUTHENTICATED",
                        "Malformed session cookie.",
                    )
                name, value = crumb.split("=", 1)
                name = name.strip()
                value = value.strip()
                if len(value) >= 2 and value[0] == '"' and value[-1] == '"':
                    value = value[1:-1]
                if name == SESSION_COOKIE_NAME:
                    if token is not None:
                        raise _RequestRejected(
                            HTTPStatus.UNAUTHORIZED,
                            "unauthenticated",
                            "UNAUTHENTICATED",
                            "Duplicate session cookie.",
                        )
                    token = value
        subject = self.server.resolve_session_subject(token)
        if token is None or subject is None:
            raise _RequestRejected(
                HTTPStatus.UNAUTHORIZED,
                "unauthenticated",
                "UNAUTHENTICATED",
                "Valid rzm_session cookie required.",
            )
        return token, subject

    def _read_bounded_body(self, max_bytes: int) -> bytes:
        cl_headers = self.headers.get_all("Content-Length") or []
        if len(cl_headers) != 1:
            raise _RequestRejected(
                HTTPStatus.LENGTH_REQUIRED,
                "invalid_request",
                "LENGTH_REQUIRED",
                "Content-Length header is required.",
            )
        if self.headers.get("Transfer-Encoding"):
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "UNSUPPORTED_TRANSFER_ENCODING",
                "Chunked transfer encoding is not supported.",
            )
        try:
            length = int(cl_headers[0].strip())
        except ValueError as exc:
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "INVALID_CONTENT_LENGTH",
                "Invalid Content-Length header.",
            ) from exc
        if length < 0:
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "INVALID_CONTENT_LENGTH",
                "Negative Content-Length is not allowed.",
            )
        if length > max_bytes:
            raise _RequestRejected(
                HTTPStatus.REQUEST_ENTITY_TOO_LARGE,
                "payload_too_large",
                "PAYLOAD_TOO_LARGE",
                f"Request body exceeds {max_bytes} bytes.",
            )
        body = self.rfile.read(length) if length > 0 else b""
        if len(body) != length:
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "TRUNCATED_BODY",
                "Incomplete request body.",
            )
        return body

    def _read_json_object(self) -> dict[str, Any]:
        ctype = (self.headers.get("Content-Type") or "").split(";", 1)[0].strip().lower()
        if ctype != "application/json":
            raise _RequestRejected(
                HTTPStatus.UNSUPPORTED_MEDIA_TYPE,
                "invalid_request",
                "UNSUPPORTED_MEDIA_TYPE",
                "Content-Type must be application/json.",
            )
        raw = self._read_bounded_body(MAX_REQUEST_BODY_BYTES)
        try:
            decoded = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError) as exc:
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "INVALID_JSON",
                "Request body must be valid UTF-8 JSON.",
            ) from exc
        if not isinstance(decoded, dict):
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "INVALID_JSON",
                "Request body must be a JSON object.",
            )
        return decoded

    def _call_status(self, subject: str) -> dict[str, Any]:
        try:
            raw = self.server.backend.status(subject)
            return _validate_status_dict(raw)
        except Exception as exc:
            raise _map_backend_error(exc) from exc

    def _execute_search(self, subject: str, payload: dict[str, Any]) -> dict[str, Any]:
        spec = OPERATIONS_BY_NAME["search"]
        _check_allowed_keys(payload, spec.input_fields)
        _check_required_keys(payload, spec.required_fields)
        generation = _validate_generation(payload["generation"])
        query = _validate_query(payload["query"])
        try:
            handles = self.server.backend.search(subject, generation, query)
        except Exception as exc:
            raise _map_backend_error(exc) from exc
        if not isinstance(handles, list):
            raise _map_backend_error(ValueError("backend.search() must return a list"))
        validated_handles: list[str] = []
        results: list[dict[str, str]] = []
        for item in handles:
            if not isinstance(item, str) or not NOTE_HANDLE_RE.fullmatch(item):
                raise _map_backend_error(ValueError("backend.search() returned invalid handle"))
            validated_handles.append(item)
            stable = stable_handle_for(item)
            label = getattr(self.server.backend, "label", None)
            results.append({"handle": item, "stableHandle": stable,
                            "path": label(generation, stable) if label else ""})
        return {
            "generation": generation,
            "query": query,
            "handles": validated_handles,
            "results": results,
        }

    def _execute_read(self, subject: str, payload: dict[str, Any]) -> dict[str, Any]:
        spec = OPERATIONS_BY_NAME["read"]
        _check_allowed_keys(payload, spec.input_fields)
        _check_required_keys(payload, spec.required_fields)
        generation = _validate_generation(payload["generation"])
        handle, stable_handle = _validate_read_handle(payload["handle"])
        try:
            raw = self.server.backend.read(subject, generation, handle)
        except Exception as exc:
            raise _map_backend_error(exc) from exc
        if not isinstance(raw, (bytes, bytearray)):
            raise _map_backend_error(ValueError("backend.read() must return bytes"))
        if len(raw) > MAX_NOTE_BYTES:
            raise _map_backend_error(ValueError("note body exceeds maximum size"))
        content = bytes(raw).decode("utf-8", errors="replace")
        return {
            "generation": generation,
            "handle": handle,
            "stableHandle": stable_handle,
            "path": self.server.backend.label(generation, stable_handle)
                    if hasattr(self.server.backend, "label") else "",
            "content": content,
            "contentType": "text/markdown; charset=utf-8",
        }

    def _handle_static(self, path: str) -> None:
        body, content_type = self.server.static_assets[path]
        self.send_response(HTTPStatus.OK)
        self._write_common_headers(content_type=content_type, content_length=len(body), include_csp=True)
        self.end_headers()
        self.wfile.write(body)

    def _handle_status(self, subject: str) -> None:
        status = self._call_status(subject)
        self._send_json(HTTPStatus.OK, status)

    def _handle_capabilities(self, subject: str) -> None:
        # Fail closed when permissions are missing or revoked.
        self._call_status(subject)
        self._send_json(HTTPStatus.OK, capabilities_payload())

    def _handle_search(self, subject: str) -> None:
        payload = self._read_json_object()
        result = self._execute_search(subject, payload)
        self._send_json(HTTPStatus.OK, result)

    def _handle_read(self, subject: str) -> None:
        payload = self._read_json_object()
        result = self._execute_read(subject, payload)
        self._send_json(HTTPStatus.OK, result)

    def _handle_assistant_tools(self, subject: str) -> None:
        # Fail closed when permissions are missing or revoked.
        self._call_status(subject)
        self._send_json(HTTPStatus.OK, assistant_tools_payload())

    def _handle_assistant_call(self, subject: str) -> None:
        payload = self._read_json_object()
        _check_allowed_keys(payload, ("tool", "arguments"))
        _check_required_keys(payload, ("tool", "arguments"))
        tool = payload["tool"]
        arguments = payload["arguments"]
        if not isinstance(tool, str) or not tool:
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "INVALID_TOOL",
                "tool must be a non-empty string.",
            )
        if tool not in ASSISTANT_TOOLS:
            raise _RequestRejected(
                HTTPStatus.FORBIDDEN,
                "forbidden_operation",
                "FORBIDDEN_OPERATION",
                f"tool '{tool}' is not permitted in hosted read-only mode.",
            )
        if not isinstance(arguments, dict):
            raise _RequestRejected(
                HTTPStatus.BAD_REQUEST,
                "invalid_request",
                "INVALID_ARGUMENTS",
                "arguments must be a JSON object.",
            )
        if tool == "search":
            result = self._execute_search(subject, arguments)
        elif tool == "read":
            result = self._execute_read(subject, arguments)
        else:
            raise _RequestRejected(
                HTTPStatus.FORBIDDEN,
                "forbidden_operation",
                "FORBIDDEN_OPERATION",
                f"tool '{tool}' is not permitted in hosted read-only mode.",
            )
        self._send_json(HTTPStatus.OK, {"tool": tool, "result": result})

    def _handle_webhook(self) -> None:
        webhook = self.server.webhook
        if webhook is None:
            raise _RequestRejected(
                HTTPStatus.NOT_FOUND,
                "not_found",
                "NOT_FOUND",
                "Webhook endpoint is not configured.",
            )
        raw_body = self._read_bounded_body(MAX_WEBHOOK_BODY_BYTES)
        headers = CaseInsensitiveHeaders(list(self.headers.items()))
        try:
            code = webhook(headers, raw_body)
        except Exception:
            self._send_json(
                HTTPStatus.INTERNAL_SERVER_ERROR,
                {
                    "error": "webhook_error",
                    "code": "WEBHOOK_ERROR",
                    "message": "Webhook handler failed.",
                },
            )
            return
        if not isinstance(code, int) or isinstance(code, bool) or not (100 <= code <= 599):
            self._send_json(
                HTTPStatus.INTERNAL_SERVER_ERROR,
                {
                    "error": "webhook_error",
                    "code": "INVALID_WEBHOOK_STATUS",
                    "message": "Webhook handler returned an invalid HTTP status.",
                },
            )
            return
        self._send_json(code, {"status": code})

    def _handle_events(self, token: str, subject: str) -> None:
        if not self.server.acquire_subscriber_slot():
            raise _RequestRejected(
                HTTPStatus.SERVICE_UNAVAILABLE,
                "too_many_subscribers",
                "TOO_MANY_SUBSCRIBERS",
                "Subscriber limit reached.",
            )
        try:
            initial = self._call_status(subject)
            last_event_id_raw = (self.headers.get("Last-Event-ID") or "").strip()
            last_event_gen: int | None = None
            if last_event_id_raw.isdigit():
                last_event_gen = int(last_event_id_raw)

            self.send_response(HTTPStatus.OK)
            self.send_header("Content-Type", "text/event-stream; charset=utf-8")
            self.send_header("Cache-Control", "no-store, no-cache")
            self.send_header("Connection", "close")
            self.send_header("X-Accel-Buffering", "no")
            self.send_header("X-Content-Type-Options", "nosniff")
            self.send_header("X-Frame-Options", "DENY")
            self.send_header("Referrer-Policy", "no-referrer")
            self.send_header("Cross-Origin-Resource-Policy", "same-origin")
            self.end_headers()

            initial_event = (
                "revision"
                if (last_event_gen is not None and last_event_gen != initial["generation"])
                else "status"
            )
            self._write_sse_frame(initial_event, initial, retry_ms=500)
            last_state = (
                initial["generation"],
                initial["revision"],
                initial["stale"],
                initial["reason"],
            )
            last_write = time.monotonic()

            while not self.server.stop_event.wait(timeout=self.server.poll_interval):
                # Re-verify session and backend subject authorization BEFORE emitting anything.
                current_subject = self.server.resolve_session_subject(token)
                if current_subject != subject:
                    return
                try:
                    backend = self.server.backend
                    changed = getattr(backend, "subscription_changed", None)
                    if (changed is not None and
                            time.monotonic() - last_write < self.server.heartbeat_interval and
                            not changed(subject, last_state)):
                        continue
                    current = _validate_status_dict(backend.status(subject))
                except Exception:
                    # Fail closed on PermissionError, LookupError, RuntimeError, or fault:
                    # emit no further metadata and disconnect this subscriber only.
                    return

                cur_state = (
                    current["generation"],
                    current["revision"],
                    current["stale"],
                    current["reason"],
                )
                now = time.monotonic()
                if cur_state != last_state:
                    self._write_sse_frame("revision", current)
                    last_state = cur_state
                    last_write = now
                elif now - last_write >= self.server.heartbeat_interval:
                    self.wfile.write(b": heartbeat\n\n")
                    self.wfile.flush()
                    last_write = now
        except (BrokenPipeError, ConnectionResetError, OSError):
            return
        finally:
            self.server.release_subscriber_slot()

    def _write_sse_frame(
        self,
        event_name: str,
        status: dict[str, Any],
        *,
        retry_ms: int | None = None,
    ) -> None:
        # Invalidation frames carry generation/revision/stale/reason only — never note content or paths.
        payload = json.dumps(status, separators=(",", ":"), ensure_ascii=True)
        lines: list[str] = []
        if retry_ms is not None:
            lines.append(f"retry: {retry_ms}")
        lines.append(f"event: {event_name}")
        lines.append(f"id: {status['generation']}")
        lines.append(f"data: {payload}")
        frame = ("\n".join(lines) + "\n\n").encode("utf-8")
        self.wfile.write(frame)
        self.wfile.flush()

    def _write_common_headers(
        self,
        *,
        content_type: str,
        content_length: int,
        include_csp: bool,
        allow: tuple[str, ...] | None = None,
    ) -> None:
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(content_length))
        self.send_header("Cache-Control", "no-store")
        self.send_header("Connection", "close")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("X-Frame-Options", "DENY")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Cross-Origin-Resource-Policy", "same-origin")
        if include_csp:
            self.send_header("Content-Security-Policy", CONTENT_SECURITY_POLICY)
        if allow is not None:
            self.send_header("Allow", ", ".join(allow))

    def _send_method_not_allowed(self, allowed: tuple[str, ...]) -> None:
        body = json.dumps(
            {
                "error": "method_not_allowed",
                "code": "METHOD_NOT_ALLOWED",
                "message": "HTTP method is not permitted for this operation.",
            },
            separators=(",", ":"),
        ).encode("utf-8")
        self.send_response(HTTPStatus.METHOD_NOT_ALLOWED)
        self._write_common_headers(
            content_type="application/json; charset=utf-8",
            content_length=len(body),
            include_csp=False,
            allow=allowed,
        )
        self.end_headers()
        self.wfile.write(body)

    def _send_json(self, status: int, payload: dict[str, Any]) -> None:
        body = json.dumps(payload, separators=(",", ":"), ensure_ascii=True).encode("utf-8")
        self.send_response(status)
        self._write_common_headers(
            content_type="application/json; charset=utf-8",
            content_length=len(body),
            include_csp=False,
        )
        self.end_headers()
        self.wfile.write(body)


def serve(
    backend: Any,
    sessions: dict[str, str],
    webhook: Callable[[dict[str, str], bytes], int] | None = None,
    *,
    poll_interval: float = DEFAULT_POLL_INTERVAL,
    heartbeat_interval: float = DEFAULT_HEARTBEAT_INTERVAL,
    max_subscribers: int = DEFAULT_MAX_SUBSCRIBERS,
) -> HostedServer:
    """Start and return an already-running loopback ThreadingHTTPServer on 127.0.0.1:0.

    Caller must invoke ``server.shutdown()`` and ``server.server_close()`` when done.
    """
    if not isinstance(sessions, dict):
        raise TypeError("sessions must be a dict[str, str]")
    if webhook is not None and not callable(webhook):
        raise TypeError("webhook must be callable or None")
    if not (MIN_POLL_INTERVAL <= poll_interval <= MAX_POLL_INTERVAL):
        raise ValueError(
            f"poll_interval must be between {MIN_POLL_INTERVAL} and {MAX_POLL_INTERVAL}"
        )
    if heartbeat_interval <= 0:
        raise ValueError("heartbeat_interval must be positive")
    if max_subscribers < 1:
        raise ValueError("max_subscribers must be >= 1")

    server = HostedServer(
        backend,
        sessions,
        webhook,
        poll_interval=poll_interval,
        heartbeat_interval=heartbeat_interval,
        max_subscribers=max_subscribers,
    )
    server.start_background()
    return server


class SyntheticAssistant:
    """Provider-free synthetic read-only assistant client for SPEC-0150 US5 verification.

    Discovers tools strictly from ``GET /assistant/tools`` and invokes them through
    ``POST /assistant/call`` with the caller's ``rzm_session`` cookie. No model provider,
    shell, filesystem, or local harness access exists here.
    """

    def __init__(self, base_url: str, session_token: str, *, timeout: float = 5.0) -> None:
        parsed = urllib.parse.urlsplit(base_url)
        if parsed.scheme != "http" or parsed.hostname != "127.0.0.1" or not parsed.port:
            raise ValueError("base_url must be http://127.0.0.1:<port>")
        self.base_url = f"http://127.0.0.1:{parsed.port}"
        self.session_token = session_token
        self.timeout = timeout

    def _request(
        self,
        method: str,
        path: str,
        body: dict[str, Any] | None = None,
        *,
        extra_headers: dict[str, str] | None = None,
    ) -> tuple[int, dict[str, Any]]:
        headers: dict[str, str] = {
            "Cookie": f"{SESSION_COOKIE_NAME}={self.session_token}",
            "Origin": self.base_url,
        }
        data: bytes | None = None
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            headers["Content-Type"] = "application/json"
        if extra_headers:
            headers.update(extra_headers)
        req = urllib.request.Request(
            f"{self.base_url}{path}",
            data=data,
            headers=headers,
            method=method,
        )
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                raw = resp.read()
                return resp.status, json.loads(raw.decode("utf-8")) if raw else {}
        except urllib.error.HTTPError as err:
            raw = err.read()
            try:
                parsed = json.loads(raw.decode("utf-8")) if raw else {}
            except json.JSONDecodeError:
                parsed = {}
            return err.code, parsed

    def discover_tools(self) -> tuple[int, dict[str, Any]]:
        return self._request("GET", "/assistant/tools")

    def call_tool(
        self,
        tool: str,
        arguments: dict[str, Any],
        *,
        extra_payload: dict[str, Any] | None = None,
        extra_headers: dict[str, str] | None = None,
    ) -> tuple[int, dict[str, Any]]:
        payload: dict[str, Any] = {"tool": tool, "arguments": arguments}
        if extra_payload:
            payload.update(extra_payload)
        return self._request("POST", "/assistant/call", payload, extra_headers=extra_headers)

    def search(self, generation: int, query: str) -> tuple[int, dict[str, Any]]:
        return self.call_tool("search", {"generation": generation, "query": query})

    def read(self, generation: int, handle: str) -> tuple[int, dict[str, Any]]:
        return self.call_tool("read", {"generation": generation, "handle": handle})
