"""SPEC-0150 GitHub App connector, webhook verifier, and durable intake adapters.

Provides:
- ``Binding``: immutable numeric binding to one installation, owner, repo, and branch.
- ``UserLink`` / ``AppCredentials``: supplied user-link and GitHub App JWT auth records.
- ``GitHub``: fail-closed connector supporting ``.tip()``, ``.authorize(subject, revision)``,
  and ``.fetch_mirror(mirror_dir)`` with private installation credential acquisition.
- ``Webhook``: strict raw-body HMAC-SHA256 webhook handler returning HTTP status codes.
- Deployable HTTP, AWS Lambda proxy, and SQS FIFO opaque-envelope intake/consumer adapters.

No OAuth login flows, live AWS calls, or customer credentials live here.
"""

from __future__ import annotations

import base64
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from datetime import UTC, datetime
import hashlib
import hmac
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import shutil
import socket
import ssl
import stat
import subprocess
import sys
import tempfile
import threading
import time
from typing import Any, Protocol
import urllib.parse

HEX40_RE = re.compile(r"\A[0-9a-f]{40}\Z")
ZERO_SHA = "0" * 40
SIG256_RE = re.compile(r"\Asha256=[0-9a-f]{64}\Z")
DELIVERY_ID_RE = re.compile(r"\A[A-Za-z0-9._:-]{1,128}\Z")
EVENT_NAME_RE = re.compile(r"\A[a-z][a-z0-9_]{0,63}\Z")
FULL_NAME_RE = re.compile(
    r"\A([A-Za-z0-9](?:[A-Za-z0-9._-]{0,98}[A-Za-z0-9])?)/([A-Za-z0-9._-]{1,100})\Z"
)
BRANCH_FORBIDDEN_CHARS = set(" ~^:?*[\\\x7f")
LOOPBACK_HOSTS = frozenset({"127.0.0.1", "localhost", "::1"})
CRITICAL_WEBHOOK_HEADERS = frozenset(
    {"x-hub-signature-256", "x-github-event", "x-github-delivery", "content-type"}
)

DEFAULT_API_BASE_URL = "https://api.github.com"
DEFAULT_GIT_BASE_URL = "https://github.com"
DEFAULT_HTTP_TIMEOUT_SECONDS = 10.0
DEFAULT_FETCH_TIMEOUT_SECONDS = 60.0
DEFAULT_MAX_RESPONSE_BYTES = 2 * 1024 * 1024
DEFAULT_MAX_WEBHOOK_BODY_BYTES = 1024 * 1024
DEFAULT_MAX_JSON_DEPTH = 32
DEFAULT_MAX_INSTALLATIONS_PAGES = 10
DEFAULT_TOKEN_REFRESH_SKEW_SECONDS = 60.0
GITHUB_API_VERSION = "2022-11-28"
ENVELOPE_VERSION = 1

# Canonical webhook enqueue kind values passed to enqueue(delivery_id, kind).
KIND_PUSH = "push"
KIND_PUSH_FORCED = "push.forced"
KIND_BRANCH_DELETED = "branch.deleted"
KIND_BRANCH_CREATED = "branch.created"
KIND_INSTALLATION_DELETED = "installation.deleted"
KIND_INSTALLATION_SUSPEND = "installation.suspend"
KIND_INSTALLATION_UNSUSPEND = "installation.unsuspend"
KIND_INSTALLATION_CREATED = "installation.created"
KIND_INSTALLATION_PERMISSIONS = "installation.permissions"
KIND_INSTALLATION_REPO_REMOVED = "installation_repositories.removed"
KIND_INSTALLATION_REPO_ADDED = "installation_repositories.added"
KIND_REPO_DELETED = "repository.deleted"
KIND_REPO_TRANSFERRED = "repository.transferred"
KIND_REPO_PRIVATIZED = "repository.privatized"
KIND_REPO_RENAMED = "repository.renamed"
KIND_REPO_ARCHIVED = "repository.archived"
KIND_REPO_UNARCHIVED = "repository.unarchived"
KIND_REPO_PUBLICIZED = "repository.publicized"
KIND_MEMBER_REMOVED = "member.removed"
KIND_MEMBER_EDITED = "member.edited"
KIND_MEMBERSHIP_REMOVED = "membership.removed"
KIND_ORG_MEMBER_REMOVED = "organization.member_removed"
KIND_TEAM_REMOVED_FROM_REPO = "team.removed_from_repository"
KIND_TEAM_EDITED = "team.edited"
KIND_TEAM_DELETED = "team.deleted"
KIND_APP_AUTH_REVOKED = "github_app_authorization.revoked"
KIND_META_DELETED = "meta.deleted"

FENCE_KINDS: frozenset[str] = frozenset(
    {
        KIND_PUSH_FORCED,
        KIND_BRANCH_DELETED,
        KIND_INSTALLATION_DELETED,
        KIND_INSTALLATION_SUSPEND,
        KIND_INSTALLATION_PERMISSIONS,
        KIND_INSTALLATION_REPO_REMOVED,
        KIND_REPO_DELETED,
        KIND_REPO_TRANSFERRED,
        KIND_REPO_PRIVATIZED,
        KIND_MEMBER_REMOVED,
        KIND_MEMBER_EDITED,
        KIND_MEMBERSHIP_REMOVED,
        KIND_ORG_MEMBER_REMOVED,
        KIND_TEAM_REMOVED_FROM_REPO,
        KIND_TEAM_EDITED,
        KIND_TEAM_DELETED,
        KIND_APP_AUTH_REVOKED,
        KIND_META_DELETED,
    }
)

VALID_ENVELOPE_KINDS: frozenset[str] = FENCE_KINDS | frozenset(
    {
        KIND_PUSH,
        KIND_BRANCH_CREATED,
        KIND_INSTALLATION_UNSUSPEND,
        KIND_INSTALLATION_CREATED,
        KIND_INSTALLATION_REPO_ADDED,
        KIND_REPO_RENAMED,
        KIND_REPO_ARCHIVED,
        KIND_REPO_UNARCHIVED,
        KIND_REPO_PUBLICIZED,
    }
)


def is_fence_kind(kind: str) -> bool:
    """Return True if an event kind requires immediate access/content fencing."""
    return isinstance(kind, str) and kind in FENCE_KINDS


class GitHubError(RuntimeError):
    """Base error for GitHub connector operations."""


class GitHubUnavailableError(GitHubError):
    """Raised when GitHub is unreachable, timed out, or returns an unexpected error."""


class GitHubRateLimitError(GitHubUnavailableError):
    """Raised when GitHub rate limits a connector request."""

    def __init__(
        self,
        message: str,
        *,
        retry_after: float | None = None,
        reset_epoch: int | None = None,
    ) -> None:
        super().__init__(message)
        self.retry_after = retry_after
        self.reset_epoch = reset_epoch


class GitHubBindingError(GitHubError):
    """Raised when installation, owner, repo, or branch state violates the binding."""


class GitHubAuthorizationError(PermissionError, GitHubError):
    """Fail-closed authorization error raised by GitHub.authorize()."""


def _strict_positive_int(value: Any, name: str) -> int:
    if type(value) is not int or value <= 0:
        raise ValueError(f"{name} must be a positive integer")
    return value


def _strict_non_negative_int(value: Any, name: str) -> int:
    if type(value) is not int or value < 0:
        raise ValueError(f"{name} must be a non-negative integer")
    return value


def _validate_branch(branch: Any) -> str:
    if not isinstance(branch, str) or not branch:
        raise ValueError("branch must be a non-empty string")
    if len(branch.encode("utf-8")) > 255:
        raise ValueError("branch exceeds maximum length")
    if branch.startswith("refs/"):
        raise ValueError("branch must be a short branch name without refs/ prefix")
    if branch.startswith("/") or branch.endswith("/") or "//" in branch:
        raise ValueError("branch has invalid slash placement")
    if branch.startswith("-") or branch.endswith(".") or ".." in branch or "@{" in branch:
        raise ValueError("branch violates git ref format rules")
    if branch == "@":
        raise ValueError("branch cannot be '@'")
    for ch in branch:
        if ord(ch) < 0x20 or ch in BRANCH_FORBIDDEN_CHARS:
            raise ValueError("branch contains forbidden character")
    for part in branch.split("/"):
        if not part or part.startswith(".") or part.endswith(".lock"):
            raise ValueError("branch segment violates git ref format rules")
    return branch


def _validate_sha(value: Any, name: str = "revision") -> str:
    if not isinstance(value, str) or not HEX40_RE.fullmatch(value):
        raise ValueError(f"{name} must be a 40-character lowercase hex SHA")
    return value


def _validate_full_name(value: Any) -> str:
    if not isinstance(value, str):
        raise GitHubBindingError("repository full_name missing or non-string")
    match = FULL_NAME_RE.fullmatch(value)
    if not match:
        raise GitHubBindingError("repository full_name has invalid format")
    owner_part, repo_part = match.group(1), match.group(2)
    if (
        ".." in owner_part
        or ".." in repo_part
        or owner_part in (".", "..")
        or repo_part in (".", "..")
        or repo_part.startswith(".")
        or repo_part.endswith(".git")
        or repo_part.endswith(".")
    ):
        raise GitHubBindingError("repository full_name has unsafe path segment")
    return value


def _parse_iso8601_utc(value: Any) -> float:
    if not isinstance(value, str) or not value:
        raise ValueError("timestamp must be a non-empty ISO-8601 string")
    raw = value[:-1] + "+00:00" if value.endswith("Z") else value
    dt = datetime.fromisoformat(raw)
    if dt.tzinfo is None:
        raise ValueError("timestamp must include timezone offset")
    return dt.astimezone(UTC).timestamp()


def _check_json_depth(text: str, max_depth: int) -> None:
    depth = 0
    in_string = False
    escaped = False
    for ch in text:
        if in_string:
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == '"':
                in_string = False
            continue
        if ch == '"':
            in_string = True
        elif ch == "{" or ch == "[":
            depth += 1
            if depth > max_depth:
                raise ValueError("JSON exceeds maximum nesting depth")
        elif ch == "}" or ch == "]":
            depth = max(0, depth - 1)


def _no_duplicate_keys_hook(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    result: dict[str, Any] = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate JSON object key")
        result[key] = value
    return result


def _reject_json_constant(token: str) -> Any:
    raise ValueError(f"unsupported JSON constant: {token}")


def _strict_json_loads(raw: bytes, *, max_depth: int = DEFAULT_MAX_JSON_DEPTH) -> Any:
    try:
        text = raw.decode("utf-8")
    except UnicodeDecodeError as exc:
        raise ValueError("payload is not valid UTF-8") from exc
    _check_json_depth(text, max_depth)
    try:
        return json.loads(
            text,
            object_pairs_hook=_no_duplicate_keys_hook,
            parse_constant=_reject_json_constant,
        )
    except (json.JSONDecodeError, RecursionError) as exc:
        raise ValueError("invalid JSON payload") from exc


def _b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def _validate_base_url(url: str, *, name: str, allow_loopback_http: bool) -> urllib.parse.SplitResult:
    if not isinstance(url, str) or not url:
        raise ValueError(f"{name} must be a non-empty URL")
    parsed = urllib.parse.urlsplit(url)
    if parsed.username is not None or parsed.password is not None:
        raise ValueError(f"{name} must not contain embedded credentials")
    if parsed.query or parsed.fragment:
        raise ValueError(f"{name} must not contain query or fragment")
    if not parsed.hostname:
        raise ValueError(f"{name} must include a hostname")
    host = parsed.hostname.lower()
    if parsed.scheme == "https":
        return parsed
    if parsed.scheme == "http" and allow_loopback_http and host in LOOPBACK_HOSTS:
        return parsed
    raise ValueError(f"{name} must use https (loopback http requires explicit opt-in)")


def _redact_secrets(text: str, secrets_to_scrub: tuple[str, ...]) -> str:
    cleaned = text
    for secret in secrets_to_scrub:
        if secret:
            cleaned = cleaned.replace(secret, "[REDACTED]")
    return cleaned


@dataclass(frozen=True, slots=True)
class Binding:
    """Immutable numeric GitHub repository and branch binding for one vault."""

    installation_id: int
    owner_id: int
    repo_id: int
    branch: str

    def __post_init__(self) -> None:
        _strict_positive_int(self.installation_id, "installation_id")
        _strict_positive_int(self.owner_id, "owner_id")
        _strict_positive_int(self.repo_id, "repo_id")
        _validate_branch(self.branch)

    @property
    def ref(self) -> str:
        return f"refs/heads/{self.branch}"

    def opaque_key(self) -> str:
        """Stable opaque routing key for queues and logs without names or secrets."""
        material = (
            f"rhizome-github-binding-v1:{self.installation_id}:"
            f"{self.owner_id}:{self.repo_id}:{self.branch}"
        ).encode("utf-8")
        return hashlib.sha256(material).hexdigest()[:32]


@dataclass(frozen=True, slots=True)
class UserLink:
    """Explicit link between a verified Rhizome subject and a GitHub App user token."""

    subject: str
    github_user_id: int
    user_token: str = field(repr=False)
    expires_at: float | None = None
    revoked: bool = False

    def __post_init__(self) -> None:
        if not isinstance(self.subject, str) or not self.subject.strip():
            raise ValueError("subject must be a non-empty string")
        _strict_positive_int(self.github_user_id, "github_user_id")
        if not isinstance(self.user_token, str) or not self.user_token.strip():
            raise ValueError("user_token must be a non-empty string")
        if any(ch in self.user_token for ch in ("\r", "\n", "\x00")):
            raise ValueError("user_token contains forbidden control characters")
        if self.expires_at is not None and (
            isinstance(self.expires_at, bool) or not isinstance(self.expires_at, (int, float))
        ):
            raise ValueError("expires_at must be a numeric epoch timestamp or None")
        if not isinstance(self.revoked, bool):
            raise ValueError("revoked must be a bool")

    def __str__(self) -> str:
        return (
            f"UserLink(subject={self.subject!r}, github_user_id={self.github_user_id}, "
            f"revoked={self.revoked})"
        )


class AppCredentials:
    """Private GitHub App RSA credentials for RS256 App JWT generation.

    Private key bytes never appear in repr/str or exception messages.
    """

    __slots__ = ("_app_id", "_jwt_ttl_seconds", "_private_key", "_private_key_pem")

    def __init__(
        self,
        app_id: int,
        private_key_pem: bytes,
        *,
        jwt_ttl_seconds: int = 300,
    ) -> None:
        self._app_id = _strict_positive_int(app_id, "app_id")
        if type(jwt_ttl_seconds) is not int or not (60 <= jwt_ttl_seconds <= 600):
            raise ValueError("jwt_ttl_seconds must be an integer between 60 and 600")
        if not isinstance(private_key_pem, (bytes, bytearray)) or not private_key_pem:
            raise ValueError("private_key_pem must be non-empty bytes")
        self._jwt_ttl_seconds = jwt_ttl_seconds
        self._private_key_pem = bytes(private_key_pem)
        self._private_key = self._load_rsa_key(self._private_key_pem)

    @staticmethod
    def _load_rsa_key(pem: bytes) -> Any:
        from cryptography.hazmat.primitives.asymmetric.rsa import RSAPrivateKey
        from cryptography.hazmat.primitives.serialization import load_pem_private_key

        try:
            key = load_pem_private_key(pem, password=None)
        except Exception as exc:
            raise ValueError("invalid GitHub App private key PEM") from exc
        if not isinstance(key, RSAPrivateKey):
            raise ValueError("GitHub App private key must be an RSA private key")
        return key

    @property
    def app_id(self) -> int:
        return self._app_id

    @property
    def jwt_ttl_seconds(self) -> int:
        return self._jwt_ttl_seconds

    def issue_jwt(self, now: float | None = None) -> str:
        """Issue a short-lived RS256 GitHub App JWT."""
        from cryptography.hazmat.primitives import hashes
        from cryptography.hazmat.primitives.asymmetric import padding

        now_int = int(time.time() if now is None else now)
        header = {"alg": "RS256", "typ": "JWT"}
        payload = {
            "iat": now_int - 60,
            "exp": now_int + self._jwt_ttl_seconds,
            "iss": str(self._app_id),
        }
        signing_input = (
            _b64url(json.dumps(header, separators=(",", ":"), sort_keys=True).encode("ascii"))
            + "."
            + _b64url(json.dumps(payload, separators=(",", ":"), sort_keys=True).encode("ascii"))
        ).encode("ascii")
        signature = self._private_key.sign(signing_input, padding.PKCS1v15(), hashes.SHA256())
        return signing_input.decode("ascii") + "." + _b64url(signature)

    def __repr__(self) -> str:
        return f"AppCredentials(app_id={self._app_id}, jwt_ttl_seconds={self._jwt_ttl_seconds})"

    __str__ = __repr__


@dataclass(frozen=True, slots=True)
class FetchResult:
    """Verified outcome of acquiring the bound branch into a local bare mirror."""

    revision: str
    tip: str
    mirror_dir: Path
    ref: str


@dataclass(frozen=True, slots=True)
class GitHubMetrics:
    """Point-in-time snapshot of GitHub API call and rate-limit counters."""

    calls_total: int = 0
    calls_by_kind: dict[str, int] = field(default_factory=dict)
    calls_by_endpoint: dict[str, int] = field(default_factory=dict)
    authorize_checks: int = 0
    authorize_allowed: int = 0
    authorize_denied: int = 0
    authorize_errors: int = 0
    tip_checks: int = 0
    fetch_calls: int = 0
    rate_limit_hits: int = 0
    last_rate_limit_limit: int | None = None
    last_rate_limit_remaining: int | None = None
    last_rate_limit_reset: int | None = None
    last_check_latency_ms: float | None = None
    total_check_latency_ms: float = 0.0


@dataclass(frozen=True, slots=True)
class HTTPResponse:
    """Bounded HTTP response from GitHub or an in-memory/loopback transport."""

    status: int
    headers: dict[str, str]
    body: bytes


class HTTPTransport(Protocol):
    def request(
        self,
        method: str,
        url: str,
        headers: dict[str, str],
        body: bytes | None,
        timeout: float,
        max_response_bytes: int,
    ) -> HTTPResponse: ...


class StrictHTTPTransport:
    """Fail-closed stdlib HTTP/HTTPS transport without automatic redirects."""

    def __init__(
        self,
        *,
        allow_loopback_http: bool = False,
        ssl_context: ssl.SSLContext | None = None,
    ) -> None:
        self._allow_loopback_http = allow_loopback_http
        self._ssl_context = ssl_context or ssl.create_default_context()

    def request(
        self,
        method: str,
        url: str,
        headers: dict[str, str],
        body: bytes | None,
        timeout: float,
        max_response_bytes: int,
    ) -> HTTPResponse:
        parsed = urllib.parse.urlsplit(url)
        host = (parsed.hostname or "").lower()
        if not host:
            raise GitHubUnavailableError("HTTP request URL missing hostname")
        if parsed.scheme == "https":
            conn: http.client.HTTPConnection = http.client.HTTPSConnection(
                host,
                parsed.port or 443,
                timeout=timeout,
                context=self._ssl_context,
            )
        elif parsed.scheme == "http" and self._allow_loopback_http and host in LOOPBACK_HOSTS:
            conn = http.client.HTTPConnection(
                host,
                parsed.port or 80,
                timeout=timeout,
            )
        else:
            raise GitHubUnavailableError("refused non-HTTPS transport request")

        target = parsed.path or "/"
        if parsed.query:
            target = f"{target}?{parsed.query}"
        try:
            conn.request(method, target, body=body, headers=headers)
            resp = conn.getresponse()
            raw = resp.read(max_response_bytes + 1)
            if len(raw) > max_response_bytes:
                raise GitHubUnavailableError("GitHub response exceeded byte limit")
            norm_headers = {k.lower(): v for k, v in resp.getheaders()}
            return HTTPResponse(status=resp.status, headers=norm_headers, body=raw)
        except GitHubError:
            raise
        except (OSError, http.client.HTTPException, TimeoutError) as exc:
            raise GitHubUnavailableError("GitHub HTTP transport failed") from exc
        finally:
            conn.close()


@dataclass(slots=True)
class _CachedInstallationToken:
    token: str = field(repr=False)
    expires_at: float


class _AskPassSocketServer:
    """Ephemeral 0700 Unix-socket GIT_ASKPASS feeder with zero token bytes on disk."""

    def __init__(self, token: str, expected_host_marker: str, *, max_reads: int = 4) -> None:
        self._token = token
        self._expected_host_marker = expected_host_marker
        self._max_reads = max_reads
        self._reads = 0
        self._tmp_dir: str | None = None
        self._sock: socket.socket | None = None
        self._stop = threading.Event()
        self._thread: threading.Thread | None = None
        self.script_path: Path | None = None

    def __enter__(self) -> _AskPassSocketServer:
        base_dir = tempfile.mkdtemp(prefix="rzm-gh-")
        sock_candidate = os.path.join(base_dir, "a.sock")
        if len(sock_candidate.encode("utf-8")) >= 96:
            shutil.rmtree(base_dir, ignore_errors=True)
            base_dir = tempfile.mkdtemp(prefix="rzm-gh-", dir="/tmp")
            sock_candidate = os.path.join(base_dir, "a.sock")
        os.chmod(base_dir, 0o700)
        self._tmp_dir = base_dir

        sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        sock.bind(sock_candidate)
        os.chmod(sock_candidate, 0o600)
        sock.listen(4)
        sock.settimeout(0.2)
        self._sock = sock

        script_path = Path(base_dir) / "askpass.py"
        script_body = (
            f"#!{sys.executable}\n"
            "import socket, sys\n"
            "prompt = sys.argv[1] if len(sys.argv) > 1 else ''\n"
            "s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)\n"
            f"s.connect({sock_candidate!r})\n"
            "s.sendall(prompt.encode('utf-8', 'replace')[:512])\n"
            "s.shutdown(socket.SHUT_WR)\n"
            "chunks = []\n"
            "while True:\n"
            "    data = s.recv(4096)\n"
            "    if not data:\n"
            "        break\n"
            "    chunks.append(data)\n"
            "s.close()\n"
            "sys.stdout.buffer.write(b''.join(chunks))\n"
            "sys.stdout.buffer.flush()\n"
        )
        fd = os.open(script_path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o700)
        try:
            os.write(fd, script_body.encode("utf-8"))
        finally:
            os.close(fd)
        self.script_path = script_path

        self._thread = threading.Thread(target=self._serve, daemon=True)
        self._thread.start()
        return self

    def _serve(self) -> None:
        assert self._sock is not None
        while not self._stop.is_set():
            try:
                conn, _ = self._sock.accept()
            except TimeoutError:
                continue
            except OSError:
                break
            try:
                conn.settimeout(2.0)
                prompt = conn.recv(512).decode("utf-8", "replace")
                if self._reads < self._max_reads and self._prompt_allowed(prompt):
                    self._reads += 1
                    conn.sendall((self._token + "\n").encode("utf-8"))
            except OSError:
                pass
            finally:
                conn.close()

    def _prompt_allowed(self, prompt: str) -> bool:
        prefix = f"Password for '{self._expected_host_marker}"
        if not prompt.startswith(prefix):
            return False
        rest = prompt[len(prefix) :]
        return rest.startswith("'") or rest.startswith("/")

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        self._stop.set()
        if self._sock is not None:
            try:
                self._sock.close()
            except OSError:
                pass
        if self._thread is not None:
            self._thread.join(timeout=2.0)
        if self._tmp_dir is not None:
            shutil.rmtree(self._tmp_dir, ignore_errors=True)
        self._token = ""


class GitHub:
    """Production-shape fail-closed GitHub connector bound to one repository and branch."""

    def __init__(
        self,
        binding: Binding,
        app_credentials: AppCredentials,
        user_links: Mapping[str, UserLink] | Callable[[str], UserLink | None] | None = None,
        *,
        api_base_url: str = DEFAULT_API_BASE_URL,
        git_base_url: str = DEFAULT_GIT_BASE_URL,
        allow_loopback_http: bool = False,
        transport: HTTPTransport | None = None,
        timeout_seconds: float = DEFAULT_HTTP_TIMEOUT_SECONDS,
        fetch_timeout_seconds: float = DEFAULT_FETCH_TIMEOUT_SECONDS,
        max_response_bytes: int = DEFAULT_MAX_RESPONSE_BYTES,
        git_bin: str | None = None,
        clock: Callable[[], float] = time.time,
    ) -> None:
        if not isinstance(binding, Binding):
            raise TypeError("binding must be a github_sync.Binding")
        if not isinstance(app_credentials, AppCredentials):
            raise TypeError("app_credentials must be a github_sync.AppCredentials")
        if timeout_seconds <= 0 or fetch_timeout_seconds <= 0:
            raise ValueError("timeouts must be positive")
        if type(max_response_bytes) is not int or max_response_bytes <= 0:
            raise ValueError("max_response_bytes must be a positive integer")

        self._binding = binding
        self._app_credentials = app_credentials
        self._user_links = user_links
        self._api_parsed = _validate_base_url(
            api_base_url, name="api_base_url", allow_loopback_http=allow_loopback_http
        )
        self._git_parsed = _validate_base_url(
            git_base_url, name="git_base_url", allow_loopback_http=allow_loopback_http
        )
        self._api_base = api_base_url.rstrip("/")
        self._git_base = git_base_url.rstrip("/")
        self._allow_loopback_http = allow_loopback_http
        self._transport: HTTPTransport = (
            transport
            if transport is not None
            else StrictHTTPTransport(allow_loopback_http=allow_loopback_http)
        )
        self._timeout_seconds = float(timeout_seconds)
        self._fetch_timeout_seconds = float(fetch_timeout_seconds)
        self._max_response_bytes = max_response_bytes
        self._git_bin = git_bin or shutil.which("git") or "git"
        self._clock = clock

        self._lock = threading.Lock()
        self._cached_inst_token: _CachedInstallationToken | None = None
        self._calls_total = 0
        self._calls_by_kind: dict[str, int] = {}
        self._calls_by_endpoint: dict[str, int] = {}
        self._authorize_checks = 0
        self._authorize_allowed = 0
        self._authorize_denied = 0
        self._authorize_errors = 0
        self._tip_checks = 0
        self._fetch_calls = 0
        self._rate_limit_hits = 0
        self._last_rl_limit: int | None = None
        self._last_rl_remaining: int | None = None
        self._last_rl_reset: int | None = None
        self._last_check_latency_ms: float | None = None
        self._total_check_latency_ms = 0.0

    @property
    def binding(self) -> Binding:
        return self._binding

    def invalidate_installation_token(self) -> None:
        """Immediately discard any cached in-memory installation token."""
        with self._lock:
            self._cached_inst_token = None

    fence = invalidate_installation_token

    def metrics_snapshot(self) -> GitHubMetrics:
        with self._lock:
            return GitHubMetrics(
                calls_total=self._calls_total,
                calls_by_kind=dict(self._calls_by_kind),
                calls_by_endpoint=dict(self._calls_by_endpoint),
                authorize_checks=self._authorize_checks,
                authorize_allowed=self._authorize_allowed,
                authorize_denied=self._authorize_denied,
                authorize_errors=self._authorize_errors,
                tip_checks=self._tip_checks,
                fetch_calls=self._fetch_calls,
                rate_limit_hits=self._rate_limit_hits,
                last_rate_limit_limit=self._last_rl_limit,
                last_rate_limit_remaining=self._last_rl_remaining,
                last_rate_limit_reset=self._last_rl_reset,
                last_check_latency_ms=self._last_check_latency_ms,
                total_check_latency_ms=self._total_check_latency_ms,
            )

    def reset_metrics(self) -> None:
        with self._lock:
            self._calls_total = 0
            self._calls_by_kind.clear()
            self._calls_by_endpoint.clear()
            self._authorize_checks = 0
            self._authorize_allowed = 0
            self._authorize_denied = 0
            self._authorize_errors = 0
            self._tip_checks = 0
            self._fetch_calls = 0
            self._rate_limit_hits = 0
            self._last_rl_limit = None
            self._last_rl_remaining = None
            self._last_rl_reset = None
            self._last_check_latency_ms = None
            self._total_check_latency_ms = 0.0

    def tip(self) -> str:
        """Resolve and verify the authoritative 40-hex branch tip via GitHub."""
        with self._lock:
            self._tip_checks += 1
        self._verify_installation(kind="tip")
        inst_token = self._acquire_installation_token(kind="tip")
        try:
            self._fetch_and_verify_repo(inst_token, kind="tip", require_user_pull=False)
            return self._fetch_and_verify_branch(inst_token, kind="tip")
        except GitHubError:
            self.invalidate_installation_token()
            raise

    def authorize(self, subject: str, revision: str) -> None:
        """Verify fresh linked-user GitHub read access to binding and revision.

        Raises PermissionError (GitHubAuthorizationError) on any denial,
        revocation, expiry, identity transfer, missing Contents permission,
        binding mismatch, branch deletion, history rewrite, rate limit, or fault.
        """
        started = time.monotonic()
        with self._lock:
            self._authorize_checks += 1
        try:
            self._authorize_inner(subject, revision)
        except PermissionError:
            elapsed_ms = (time.monotonic() - started) * 1000.0
            with self._lock:
                self._authorize_denied += 1
                self._last_check_latency_ms = elapsed_ms
                self._total_check_latency_ms += elapsed_ms
            raise
        except Exception as exc:
            elapsed_ms = (time.monotonic() - started) * 1000.0
            with self._lock:
                self._authorize_denied += 1
                self._authorize_errors += 1
                self._last_check_latency_ms = elapsed_ms
                self._total_check_latency_ms += elapsed_ms
            raise GitHubAuthorizationError(f"GitHub authorization unavailable: {exc}") from exc
        else:
            elapsed_ms = (time.monotonic() - started) * 1000.0
            with self._lock:
                self._authorize_allowed += 1
                self._last_check_latency_ms = elapsed_ms
                self._total_check_latency_ms += elapsed_ms

    def _authorize_inner(self, subject: str, revision: str) -> None:
        if not isinstance(subject, str) or not subject.strip():
            raise GitHubAuthorizationError("invalid subject")
        try:
            rev = _validate_sha(revision, "revision")
        except ValueError as exc:
            raise GitHubAuthorizationError(str(exc)) from exc

        link = self._resolve_user_link(subject)
        now = self._clock()
        if link.revoked:
            raise GitHubAuthorizationError("linked GitHub identity is revoked")
        if link.expires_at is not None and now >= link.expires_at:
            raise GitHubAuthorizationError("linked GitHub user token is expired")

        # 1. Verify active installation, owner, and exact Contents read permission via App JWT.
        try:
            self._verify_installation(kind="authorize")
        except GitHubError as exc:
            raise GitHubAuthorizationError(f"installation check failed: {exc}") from exc

        # 2. Verify user token resolves to the exact linked numeric GitHub user ID (never email).
        user_resp, user_data = self._api_json(
            "GET",
            "/user",
            token=link.user_token,
            kind="authorize",
            endpoint_label="GET /user",
            expected_statuses=(200,),
        )
        oauth_scopes = user_resp.headers.get("x-oauth-scopes", "").strip()
        if oauth_scopes:
            raise GitHubAuthorizationError("non-App OAuth token rejected")
        if not isinstance(user_data, dict):
            raise GitHubAuthorizationError("unexpected /user response")
        if type(user_data.get("id")) is not int or user_data["id"] != link.github_user_id:
            raise GitHubAuthorizationError("GitHub numeric user identity mismatch")
        if user_data.get("suspended_at") is not None:
            raise GitHubAuthorizationError("GitHub user is suspended")

        # 3. Verify the user token belongs to this App installation with exact Contents read permission.
        self._verify_user_installation_permission(link.user_token)

        # 4. Verify numeric repo ID, owner ID, and user pull permission on the repository.
        try:
            self._fetch_and_verify_repo(link.user_token, kind="authorize", require_user_pull=True)
        except GitHubError as exc:
            raise GitHubAuthorizationError(f"repository check failed: {exc}") from exc

        # 5. Verify bound branch exists and is readable under Contents permission.
        try:
            branch_sha = self._fetch_and_verify_branch(link.user_token, kind="authorize")
        except GitHubError as exc:
            raise GitHubAuthorizationError(f"branch check failed: {exc}") from exc

        # 6. Verify exact published revision is accessible and on the current branch lineage.
        if rev == branch_sha:
            _, commit_data = self._api_json(
                "GET",
                f"/repositories/{self._binding.repo_id}/commits/{rev}",
                token=link.user_token,
                kind="authorize",
                endpoint_label="GET /repositories/:id/commits/:sha",
                expected_statuses=(200,),
            )
            if not isinstance(commit_data, dict) or commit_data.get("sha") != rev:
                raise GitHubAuthorizationError("commit verification mismatch")
        else:
            _, cmp_data = self._api_json(
                "GET",
                f"/repositories/{self._binding.repo_id}/compare/{rev}...{branch_sha}",
                token=link.user_token,
                kind="authorize",
                endpoint_label="GET /repositories/:id/compare/:base...:head",
                expected_statuses=(200,),
            )
            if not isinstance(cmp_data, dict):
                raise GitHubAuthorizationError("unexpected compare response")
            status = cmp_data.get("status")
            behind_by = cmp_data.get("behind_by")
            base_commit = cmp_data.get("base_commit")
            merge_base = cmp_data.get("merge_base_commit")
            if (
                status not in ("identical", "ahead")
                or type(behind_by) is not int
                or behind_by != 0
                or not isinstance(base_commit, dict)
                or base_commit.get("sha") != rev
                or not isinstance(merge_base, dict)
                or merge_base.get("sha") != rev
            ):
                raise GitHubAuthorizationError("published revision is not on current branch lineage")

    def fetch_mirror(
        self,
        mirror_dir: str | Path,
        *,
        expected_revision: str | None = None,
        timeout_seconds: float | None = None,
    ) -> FetchResult:
        """Acquire the bound branch into a private local bare mirror using scoped installation credentials.

        Credentials never enter Git argv, environment variables, .git/config, or logs.
        """
        if expected_revision is not None:
            expected_revision = _validate_sha(expected_revision, "expected_revision")
        fetch_timeout = self._fetch_timeout_seconds if timeout_seconds is None else float(timeout_seconds)
        if fetch_timeout <= 0:
            raise ValueError("timeout_seconds must be positive")

        with self._lock:
            self._fetch_calls += 1

        mirror_path = self._prepare_bare_mirror(Path(mirror_dir))
        self._verify_installation(kind="fetch")
        inst_token = self._acquire_installation_token(kind="fetch")
        try:
            repo_data = self._fetch_and_verify_repo(
                inst_token, kind="fetch", require_user_pull=False
            )
            full_name = _validate_full_name(repo_data.get("full_name"))
            tip_sha = self._fetch_and_verify_branch(inst_token, kind="fetch")
            fetch_url, host_marker = self._build_pinned_git_url(full_name)

            self._run_authenticated_git_fetch(
                mirror_path=mirror_path,
                fetch_url=fetch_url,
                host_marker=host_marker,
                installation_token=inst_token,
                timeout=fetch_timeout,
            )

            fetched_sha = self._git_rev_parse_commit(mirror_path, self._binding.ref)
            if fetched_sha != tip_sha:
                # Re-verify against GitHub once in case a push landed during fetch.
                latest_tip = self._fetch_and_verify_branch(inst_token, kind="fetch")
                if fetched_sha != latest_tip:
                    raise GitHubBindingError(
                        "fetched mirror tip does not match authoritative GitHub branch tip"
                    )

            if expected_revision is not None:
                self._verify_commit_in_mirror_lineage(mirror_path, expected_revision, fetched_sha)
                resolved_rev = expected_revision
            else:
                resolved_rev = fetched_sha

            self._assert_mirror_has_no_secret(mirror_path, inst_token)
            return FetchResult(
                revision=resolved_rev,
                tip=fetched_sha,
                mirror_dir=mirror_path,
                ref=self._binding.ref,
            )
        except GitHubError:
            self.invalidate_installation_token()
            raise

    def _resolve_user_link(self, subject: str) -> UserLink:
        if self._user_links is None:
            raise GitHubAuthorizationError("no user link resolver configured")
        try:
            link = (
                self._user_links(subject)
                if callable(self._user_links)
                else self._user_links.get(subject)
            )
        except Exception as exc:
            raise GitHubAuthorizationError("user link lookup failed") from exc
        if not isinstance(link, UserLink) or link.subject != subject:
            raise GitHubAuthorizationError("subject has no valid linked GitHub identity")
        return link

    def _verify_installation(self, *, kind: str) -> dict[str, Any]:
        app_jwt = self._app_credentials.issue_jwt(now=self._clock())
        _, data = self._api_json(
            "GET",
            f"/app/installations/{self._binding.installation_id}",
            token=app_jwt,
            kind=kind,
            endpoint_label="GET /app/installations/:id",
            expected_statuses=(200,),
        )
        if not isinstance(data, dict):
            raise GitHubBindingError("unexpected installation response")
        if type(data.get("id")) is not int or data["id"] != self._binding.installation_id:
            raise GitHubBindingError("installation ID mismatch")
        if type(data.get("app_id")) is not int or data["app_id"] != self._app_credentials.app_id:
            raise GitHubBindingError("installation app_id mismatch")
        if data.get("suspended_at") is not None:
            raise GitHubBindingError("GitHub App installation is suspended")
        account = data.get("account")
        if not isinstance(account, dict) or type(account.get("id")) is not int:
            raise GitHubBindingError("installation account ID missing")
        if account["id"] != self._binding.owner_id:
            raise GitHubBindingError("installation account owner mismatch")
        self._require_exact_contents_read(data.get("permissions"), context="installation")
        return data

    def _verify_user_installation_permission(self, user_token: str) -> None:
        next_path: str | None = "/user/installations?per_page=100"
        pages = 0
        while next_path is not None:
            pages += 1
            if pages > DEFAULT_MAX_INSTALLATIONS_PAGES:
                raise GitHubAuthorizationError("user installations pagination limit exceeded")
            resp, data = self._api_json(
                "GET",
                next_path,
                token=user_token,
                kind="authorize",
                endpoint_label="GET /user/installations",
                expected_statuses=(200,),
            )
            if not isinstance(data, dict) or not isinstance(data.get("installations"), list):
                raise GitHubAuthorizationError("unexpected /user/installations response")
            for item in data["installations"]:
                if not isinstance(item, dict):
                    continue
                if type(item.get("id")) is int and item["id"] == self._binding.installation_id:
                    if (
                        type(item.get("app_id")) is not int
                        or item["app_id"] != self._app_credentials.app_id
                    ):
                        raise GitHubAuthorizationError("user token app_id mismatch")
                    if item.get("suspended_at") is not None:
                        raise GitHubAuthorizationError("installation is suspended for user")
                    account = item.get("account")
                    if (
                        not isinstance(account, dict)
                        or type(account.get("id")) is not int
                        or account["id"] != self._binding.owner_id
                    ):
                        raise GitHubAuthorizationError("user installation owner mismatch")
                    try:
                        self._require_exact_contents_read(
                            item.get("permissions"), context="user installation token"
                        )
                    except GitHubBindingError as exc:
                        raise GitHubAuthorizationError(str(exc)) from exc
                    return
            next_path = self._parse_safe_next_link(
                resp.headers.get("link"), expected_path="/user/installations"
            )
        raise GitHubAuthorizationError("bound installation not accessible to user token")

    def _parse_safe_next_link(self, link_header: str | None, *, expected_path: str) -> str | None:
        if not link_header:
            return None
        for part in link_header.split(","):
            sections = [s.strip() for s in part.split(";")]
            if len(sections) < 2:
                continue
            if not any(sec == 'rel="next"' for sec in sections[1:]):
                continue
            raw_url = sections[0]
            if not (raw_url.startswith("<") and raw_url.endswith(">")):
                raise GitHubAuthorizationError("malformed Link pagination header")
            candidate = urllib.parse.urlsplit(raw_url[1:-1])
            expected_base_path = self._api_parsed.path.rstrip("/")
            expected_full_path = f"{expected_base_path}{expected_path}"
            if (
                candidate.scheme != self._api_parsed.scheme
                or (candidate.hostname or "").lower() != (self._api_parsed.hostname or "").lower()
                or candidate.port != self._api_parsed.port
                or candidate.path != expected_full_path
            ):
                raise GitHubAuthorizationError("unsafe Link pagination redirect rejected")
            rel = expected_path + (f"?{candidate.query}" if candidate.query else "")
            return rel
        return None

    def _acquire_installation_token(self, *, kind: str) -> str:
        now = self._clock()
        with self._lock:
            cached = self._cached_inst_token
            if cached is not None and now + DEFAULT_TOKEN_REFRESH_SKEW_SECONDS < cached.expires_at:
                return cached.token

        app_jwt = self._app_credentials.issue_jwt(now=now)
        req_body = json.dumps(
            {
                "repository_ids": [self._binding.repo_id],
                "permissions": {"contents": "read"},
            },
            separators=(",", ":"),
        ).encode("utf-8")
        _, data = self._api_json(
            "POST",
            f"/app/installations/{self._binding.installation_id}/access_tokens",
            token=app_jwt,
            kind=kind,
            endpoint_label="POST /app/installations/:id/access_tokens",
            body=req_body,
            expected_statuses=(201,),
        )
        if not isinstance(data, dict):
            raise GitHubUnavailableError("unexpected installation access token response")
        token = data.get("token")
        if not isinstance(token, str) or not token.strip() or any(c in token for c in "\r\n\x00"):
            raise GitHubUnavailableError("missing or invalid installation access token")
        try:
            expires_at = _parse_iso8601_utc(data.get("expires_at"))
        except ValueError as exc:
            raise GitHubUnavailableError("invalid installation token expires_at") from exc
        if expires_at <= now:
            raise GitHubUnavailableError("installation token is already expired")

        perms = data.get("permissions")
        self._require_exact_contents_read(perms, context="installation token", forbid_elevated=True)

        repos = data.get("repositories")
        if repos is not None:
            if not isinstance(repos, list) or len(repos) != 1 or not isinstance(repos[0], dict):
                raise GitHubBindingError("installation token is not scoped to the single bound repository")
            repo0 = repos[0]
            owner0 = repo0.get("owner")
            if (
                type(repo0.get("id")) is not int
                or repo0["id"] != self._binding.repo_id
                or not isinstance(owner0, dict)
                or type(owner0.get("id")) is not int
                or owner0["id"] != self._binding.owner_id
            ):
                raise GitHubBindingError("installation token repository scope mismatch")

        with self._lock:
            self._cached_inst_token = _CachedInstallationToken(token=token, expires_at=expires_at)
        return token

    @staticmethod
    def _require_exact_contents_read(
        permissions: Any,
        *,
        context: str,
        forbid_elevated: bool = False,
    ) -> None:
        if not isinstance(permissions, dict):
            raise GitHubBindingError(f"{context} permissions missing")
        if permissions.get("contents") != "read":
            raise GitHubBindingError(f"{context} lacks exact contents=read permission")
        if forbid_elevated:
            for key, val in permissions.items():
                if not isinstance(key, str) or val != "read":
                    raise GitHubBindingError(f"{context} returned unexpected permission scope")

    def _fetch_and_verify_repo(
        self,
        token: str,
        *,
        kind: str,
        require_user_pull: bool,
    ) -> dict[str, Any]:
        _, data = self._api_json(
            "GET",
            f"/repositories/{self._binding.repo_id}",
            token=token,
            kind=kind,
            endpoint_label="GET /repositories/:id",
            expected_statuses=(200,),
        )
        if not isinstance(data, dict):
            raise GitHubBindingError("unexpected repository response")
        if type(data.get("id")) is not int or data["id"] != self._binding.repo_id:
            raise GitHubBindingError("repository numeric ID mismatch")
        owner = data.get("owner")
        if (
            not isinstance(owner, dict)
            or type(owner.get("id")) is not int
            or owner["id"] != self._binding.owner_id
        ):
            raise GitHubBindingError("repository numeric owner ID mismatch")
        if data.get("disabled") is True:
            raise GitHubBindingError("repository is disabled")
        if require_user_pull:
            perms = data.get("permissions")
            if not isinstance(perms, dict) or perms.get("pull") is not True:
                raise GitHubAuthorizationError("user lacks pull permission on repository")
        return data

    def _fetch_and_verify_branch(self, token: str, *, kind: str) -> str:
        quoted_branch = urllib.parse.quote(self._binding.branch, safe="/")
        _, data = self._api_json(
            "GET",
            f"/repositories/{self._binding.repo_id}/branches/{quoted_branch}",
            token=token,
            kind=kind,
            endpoint_label="GET /repositories/:id/branches/:branch",
            expected_statuses=(200,),
        )
        if not isinstance(data, dict) or data.get("name") != self._binding.branch:
            raise GitHubBindingError("branch name mismatch")
        commit = data.get("commit")
        if not isinstance(commit, dict):
            raise GitHubBindingError("branch commit payload missing")
        try:
            return _validate_sha(commit.get("sha"), "branch tip sha")
        except ValueError as exc:
            raise GitHubBindingError(str(exc)) from exc

    def _api_json(
        self,
        method: str,
        path: str,
        *,
        token: str,
        kind: str,
        endpoint_label: str,
        body: bytes | None = None,
        expected_statuses: tuple[int, ...] = (200,),
    ) -> tuple[HTTPResponse, Any]:
        url = f"{self._api_base}{path}"
        headers = {
            "Accept": "application/vnd.github+json",
            "Authorization": f"Bearer {token}",
            "X-GitHub-Api-Version": GITHUB_API_VERSION,
            "User-Agent": "rhizome-cloudproto-github-sync/1",
        }
        if body is not None:
            headers["Content-Type"] = "application/json"

        with self._lock:
            self._calls_total += 1
            self._calls_by_kind[kind] = self._calls_by_kind.get(kind, 0) + 1
            self._calls_by_endpoint[endpoint_label] = (
                self._calls_by_endpoint.get(endpoint_label, 0) + 1
            )

        resp = self._transport.request(
            method,
            url,
            headers,
            body,
            self._timeout_seconds,
            self._max_response_bytes,
        )
        self._record_rate_limit_headers(resp.status, resp.headers)

        if resp.status == 429 or (
            resp.status == 403 and resp.headers.get("x-ratelimit-remaining") == "0"
        ):
            retry_after = self._parse_optional_float(resp.headers.get("retry-after"))
            reset_epoch = self._parse_optional_int(resp.headers.get("x-ratelimit-reset"))
            raise GitHubRateLimitError(
                f"GitHub API rate limit exceeded ({resp.status})",
                retry_after=retry_after,
                reset_epoch=reset_epoch,
            )

        if 300 <= resp.status < 400:
            raise GitHubUnavailableError(f"unexpected GitHub API redirect ({resp.status})")
        if resp.status in (401, 403):
            raise GitHubAuthorizationError(f"GitHub API denied request ({resp.status})")
        if resp.status == 404:
            raise GitHubBindingError("GitHub resource not found (404)")
        if resp.status not in expected_statuses:
            raise GitHubUnavailableError(f"unexpected GitHub API status ({resp.status})")

        try:
            payload = _strict_json_loads(resp.body)
        except ValueError as exc:
            raise GitHubUnavailableError(f"malformed GitHub JSON response: {exc}") from exc
        return resp, payload

    def _record_rate_limit_headers(self, status: int, headers: Mapping[str, str]) -> None:
        limit = self._parse_optional_int(headers.get("x-ratelimit-limit"))
        remaining = self._parse_optional_int(headers.get("x-ratelimit-remaining"))
        reset = self._parse_optional_int(headers.get("x-ratelimit-reset"))
        hit = status == 429 or (status == 403 and remaining == 0)
        with self._lock:
            if limit is not None:
                self._last_rl_limit = limit
            if remaining is not None:
                self._last_rl_remaining = remaining
            if reset is not None:
                self._last_rl_reset = reset
            if hit:
                self._rate_limit_hits += 1

    @staticmethod
    def _parse_optional_int(raw: str | None) -> int | None:
        if raw is None:
            return None
        try:
            return int(raw.strip())
        except ValueError:
            return None

    @staticmethod
    def _parse_optional_float(raw: str | None) -> float | None:
        if raw is None:
            return None
        try:
            val = float(raw.strip())
            return val if val >= 0 else None
        except ValueError:
            return None

    def _build_pinned_git_url(self, full_name: str) -> tuple[str, str]:
        scheme = self._git_parsed.scheme
        netloc = self._git_parsed.netloc
        base_path = self._git_parsed.path.rstrip("/")
        url = f"{scheme}://x-access-token@{netloc}{base_path}/{full_name}.git"
        host_marker = f"{scheme}://x-access-token@{netloc}"
        return url, host_marker

    def _hardened_git_env(
        self,
        *,
        home_dir: str,
        askpass_script: Path | None = None,
    ) -> dict[str, str]:
        allowed_protocol = "http:https" if self._allow_loopback_http else "https"
        env = {
            "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
            "HOME": home_dir,
            "XDG_CONFIG_HOME": home_dir,
            "LC_ALL": "C",
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": "/dev/null",
            "GIT_TERMINAL_PROMPT": "0",
            "GIT_SSH_COMMAND": "/usr/bin/false",
            "GIT_ALLOW_PROTOCOL": allowed_protocol,
        }
        if askpass_script is not None:
            env["GIT_ASKPASS"] = str(askpass_script)
        return env

    @staticmethod
    def _hardened_git_config_args() -> list[str]:
        return [
            "-c", "core.hooksPath=/dev/null",
            "-c", "core.symlinks=false",
            "-c", "core.fsmonitor=false",
            "-c", "credential.helper=",
            "-c", "submodule.recurse=false",
            "-c", "fetch.recurseSubmodules=false",
            "-c", "filter.lfs.process=",
            "-c", "filter.lfs.smudge=",
            "-c", "filter.lfs.clean=",
            "-c", "gc.auto=0",
            "-c", "maintenance.auto=false",
            "-c", "transfer.fsckObjects=true",
            "-c", "fetch.fsckObjects=true",
            "-c", "receive.fsckObjects=true",
            "-c", "http.followRedirects=false",
            "-c", "protocol.ext.allow=never",
            "-c", "protocol.file.allow=never",
            "-c", "protocol.ssh.allow=never",
            "-c", "uploadpack.allowFilter=false",
        ]

    def _prepare_bare_mirror(self, mirror_path: Path) -> Path:
        if mirror_path.is_symlink():
            raise GitHubBindingError("mirror_dir must not be a symlink")
        if mirror_path.exists():
            if not mirror_path.is_dir():
                raise GitHubBindingError("mirror_dir exists and is not a directory")
            os.chmod(mirror_path, 0o700)
            if not (mirror_path / "HEAD").is_file():
                raise GitHubBindingError("existing mirror_dir is not a bare Git repository")
            is_bare = self._run_local_git(mirror_path, ["rev-parse", "--is-bare-repository"]).strip()
            if is_bare != "true":
                raise GitHubBindingError("mirror_dir must be a bare Git repository")
            return mirror_path.resolve()

        mirror_path.mkdir(parents=True, mode=0o700, exist_ok=False)
        os.chmod(mirror_path, 0o700)
        with tempfile.TemporaryDirectory(prefix="rzm-git-home-") as home_dir:
            os.chmod(home_dir, 0o700)
            cmd = [
                self._git_bin,
                *self._hardened_git_config_args(),
                "init",
                "--bare",
                "--quiet",
                str(mirror_path),
            ]
            proc = subprocess.run(
                cmd,
                env=self._hardened_git_env(home_dir=home_dir),
                capture_output=True,
                text=True,
                timeout=self._fetch_timeout_seconds,
                check=False,
            )
            if proc.returncode != 0:
                raise GitHubUnavailableError(f"git init --bare failed: {proc.stderr.strip()}")
        return mirror_path.resolve()

    def _run_authenticated_git_fetch(
        self,
        *,
        mirror_path: Path,
        fetch_url: str,
        host_marker: str,
        installation_token: str,
        timeout: float,
    ) -> None:
        refspec = f"+{self._binding.ref}:{self._binding.ref}"
        with tempfile.TemporaryDirectory(prefix="rzm-git-home-") as home_dir:
            os.chmod(home_dir, 0o700)
            with _AskPassSocketServer(installation_token, host_marker) as askpass:
                assert askpass.script_path is not None
                cmd = [
                    self._git_bin,
                    "--git-dir",
                    str(mirror_path),
                    *self._hardened_git_config_args(),
                    "fetch",
                    "--no-tags",
                    "--quiet",
                    fetch_url,
                    refspec,
                ]
                try:
                    proc = subprocess.run(
                        cmd,
                        env=self._hardened_git_env(
                            home_dir=home_dir, askpass_script=askpass.script_path
                        ),
                        capture_output=True,
                        text=True,
                        timeout=timeout,
                        check=False,
                    )
                except subprocess.TimeoutExpired as exc:
                    raise GitHubUnavailableError("git fetch into bare mirror timed out") from exc
                if proc.returncode != 0:
                    err = _redact_secrets(proc.stderr.strip(), (installation_token,))
                    raise GitHubUnavailableError(f"git fetch into bare mirror failed: {err}")

    def _run_local_git(self, mirror_path: Path, args: list[str]) -> str:
        with tempfile.TemporaryDirectory(prefix="rzm-git-home-") as home_dir:
            os.chmod(home_dir, 0o700)
            cmd = [
                self._git_bin,
                "--git-dir",
                str(mirror_path),
                *self._hardened_git_config_args(),
                *args,
            ]
            proc = subprocess.run(
                cmd,
                env=self._hardened_git_env(home_dir=home_dir),
                capture_output=True,
                text=True,
                timeout=self._fetch_timeout_seconds,
                check=False,
            )
            if proc.returncode != 0:
                raise GitHubUnavailableError(f"git command failed: {proc.stderr.strip()}")
            return proc.stdout

    def _git_rev_parse_commit(self, mirror_path: Path, ref: str) -> str:
        out = self._run_local_git(mirror_path, ["rev-parse", "--verify", f"{ref}^{{commit}}"]).strip()
        try:
            return _validate_sha(out, "fetched commit")
        except ValueError as exc:
            raise GitHubBindingError(str(exc)) from exc

    def _verify_commit_in_mirror_lineage(
        self, mirror_path: Path, expected_revision: str, fetched_tip: str
    ) -> None:
        obj_type = self._run_local_git(mirror_path, ["cat-file", "-t", expected_revision]).strip()
        if obj_type != "commit":
            raise GitHubBindingError("expected revision is not a commit object in mirror")
        with tempfile.TemporaryDirectory(prefix="rzm-git-home-") as home_dir:
            os.chmod(home_dir, 0o700)
            proc = subprocess.run(
                [
                    self._git_bin,
                    "--git-dir",
                    str(mirror_path),
                    *self._hardened_git_config_args(),
                    "merge-base",
                    "--is-ancestor",
                    expected_revision,
                    fetched_tip,
                ],
                env=self._hardened_git_env(home_dir=home_dir),
                capture_output=True,
                text=True,
                timeout=self._fetch_timeout_seconds,
                check=False,
            )
            if proc.returncode != 0:
                raise GitHubBindingError("expected revision is not an ancestor of fetched tip")

    @staticmethod
    def _assert_mirror_has_no_secret(mirror_path: Path, secret: str) -> None:
        config_path = mirror_path / "config"
        if config_path.is_file():
            raw = config_path.read_text(encoding="utf-8", errors="replace")
            if secret and secret in raw:
                raise GitHubUnavailableError("credential leakage detected in mirror config")
            mode = stat.S_IMODE(mirror_path.stat().st_mode)
            if mode & 0o077:
                os.chmod(mirror_path, 0o700)

    def __repr__(self) -> str:
        return (
            f"GitHub(binding={self._binding!r}, app_id={self._app_credentials.app_id}, "
            f"api_base_url={self._api_base!r})"
        )

    __str__ = __repr__


def _normalize_webhook_headers(headers: Mapping[str, Any]) -> dict[str, str] | None:
    """Case-insensitively normalize headers; return None on duplicate critical headers."""
    normalized: dict[str, str] = {}
    for raw_key, raw_val in headers.items():
        if not isinstance(raw_key, str):
            return None
        key = raw_key.strip().lower()
        if isinstance(raw_val, list):
            if len(raw_val) != 1 or not isinstance(raw_val[0], str):
                if key in CRITICAL_WEBHOOK_HEADERS:
                    return None
                continue
            val = raw_val[0]
        elif isinstance(raw_val, str):
            val = raw_val
        else:
            if key in CRITICAL_WEBHOOK_HEADERS:
                return None
            continue
        if key in normalized and key in CRITICAL_WEBHOOK_HEADERS:
            return None
        if len(val) > 4096 or any(c in val for c in ("\r", "\n", "\x00")):
            if key in CRITICAL_WEBHOOK_HEADERS:
                return None
            continue
        normalized[key] = val.strip()
    return normalized


def _extract_opt_positive_int(obj: Any, key: str) -> tuple[bool, int | None]:
    """Return (valid, value) where value is None only if key is absent."""
    if not isinstance(obj, dict):
        return False, None
    if key not in obj or obj[key] is None:
        return True, None
    val = obj[key]
    if type(val) is not int or val <= 0:
        return False, None
    return True, val


def _extract_req_positive_int(obj: Any, key: str) -> int | None:
    if not isinstance(obj, dict):
        return None
    val = obj.get(key)
    if type(val) is not int or val <= 0:
        return None
    return val


USER_SIGNALS = frozenset({KIND_MEMBER_REMOVED, KIND_MEMBER_EDITED,
                          KIND_MEMBERSHIP_REMOVED, KIND_ORG_MEMBER_REMOVED, KIND_APP_AUTH_REVOKED})


class Webhook:
    """Strict GitHub webhook verifier and dispatcher for one Binding.

    Verifies bounded raw-body HMAC-SHA256 signature BEFORE parsing JSON.
    Calls ``enqueue(delivery_id, kind)`` durably for matching events and
    ``fence()`` immediately for access removal, transfer, suspension, or
    branch deletion/rewrite signals. Never acknowledges 2xx on intake failure.
    """

    def __init__(
        self,
        binding: Binding,
        secret: bytes,
        enqueue: Callable[..., Any],
        fence: Callable[[], Any] | None,
        *,
        max_body_bytes: int = DEFAULT_MAX_WEBHOOK_BODY_BYTES,
        max_json_depth: int = DEFAULT_MAX_JSON_DEPTH,
    ) -> None:
        if not isinstance(binding, Binding):
            raise TypeError("binding must be a github_sync.Binding")
        if not isinstance(secret, (bytes, bytearray)) or len(secret) == 0:
            raise ValueError("secret must be non-empty bytes")
        if not callable(enqueue):
            raise TypeError("enqueue must be callable")
        if fence is not None and not callable(fence):
            raise TypeError("fence must be callable")
        if type(max_body_bytes) is not int or max_body_bytes <= 0:
            raise ValueError("max_body_bytes must be a positive integer")
        if type(max_json_depth) is not int or max_json_depth <= 0:
            raise ValueError("max_json_depth must be a positive integer")

        self._binding = binding
        self._secret = bytes(secret)
        self._enqueue = enqueue
        self._fence = fence
        self._max_body_bytes = max_body_bytes
        self._max_json_depth = max_json_depth

    @property
    def binding(self) -> Binding:
        return self._binding

    @property
    def max_body_bytes(self) -> int:
        return self._max_body_bytes

    def __call__(self, headers: Mapping[str, Any], body: bytes) -> int:
        if not isinstance(body, (bytes, bytearray)):
            raise TypeError("body must be bytes")
        raw_body = bytes(body)
        if len(raw_body) == 0:
            return 400
        if len(raw_body) > self._max_body_bytes:
            return 413

        norm_headers = _normalize_webhook_headers(headers)
        if norm_headers is None:
            return 400

        # Verify HMAC-SHA256 on raw body bytes BEFORE JSON parsing.
        signature = norm_headers.get("x-hub-signature-256", "")
        if not SIG256_RE.fullmatch(signature):
            return 401
        expected_sig = "sha256=" + hmac.new(self._secret, raw_body, hashlib.sha256).hexdigest()
        if not hmac.compare_digest(expected_sig, signature):
            return 401

        content_type = norm_headers.get("content-type")
        if content_type is not None:
            media_type = content_type.split(";", 1)[0].strip().lower()
            if media_type != "application/json":
                return 415

        event = norm_headers.get("x-github-event", "")
        delivery_id = norm_headers.get("x-github-delivery", "")
        if not EVENT_NAME_RE.fullmatch(event) or not DELIVERY_ID_RE.fullmatch(delivery_id):
            return 400

        try:
            payload = _strict_json_loads(raw_body, max_depth=self._max_json_depth)
        except ValueError:
            return 400
        if not isinstance(payload, dict):
            return 400

        decision = self._classify(event, payload)
        if decision == "bad_request":
            return 400
        if decision == "ping":
            return 200
        if decision == "ignore":
            return 204

        kind, should_fence = decision
        try:
            if self._fence is None:
                # A local journal can consume the delivery and fence in one transaction.
                target = payload.get("member")
                if kind == KIND_APP_AUTH_REVOKED:
                    target = payload.get("sender")
                if kind == KIND_ORG_MEMBER_REMOVED and isinstance(payload.get("membership"), dict):
                    target = payload["membership"].get("user")
                user_id = _extract_req_positive_int(target, "id") if kind in USER_SIGNALS else None
                self._enqueue(delivery_id, kind, user_id)
            else:
                if should_fence:
                    self._fence()
                self._enqueue(delivery_id, kind)
        except Exception:
            return 503
        return 202

    def _classify(self, event: str, payload: dict[str, Any]) -> str | tuple[str, bool]:
        if event == "ping":
            return "ping"
        if event == "push":
            return self._classify_push(payload)
        if event in ("delete", "create"):
            return self._classify_ref_lifecycle(event, payload)
        if event == "installation":
            return self._classify_installation(payload)
        if event == "installation_repositories":
            return self._classify_installation_repositories(payload)
        if event == "repository":
            return self._classify_repository(payload)
        if event == "member":
            return self._classify_member(payload)
        if event == "membership":
            return self._classify_membership(payload)
        if event == "organization":
            return self._classify_organization(payload)
        if event == "team":
            return self._classify_team(payload)
        if event == "github_app_authorization":
            return self._classify_app_auth(payload)
        if event == "meta":
            return self._classify_meta(payload)
        return "ignore"

    def _extract_binding_ids(
        self, payload: dict[str, Any], *, require_repo: bool = True
    ) -> tuple[int, int | None, int | None] | None:
        inst_id = _extract_req_positive_int(payload.get("installation"), "id")
        if inst_id is None:
            return None
        if not require_repo:
            return inst_id, None, None
        repo = payload.get("repository")
        repo_id = _extract_req_positive_int(repo, "id")
        if repo_id is None:
            return None
        owner_id = _extract_req_positive_int(repo.get("owner") if isinstance(repo, dict) else None, "id")
        if owner_id is None:
            return None
        return inst_id, owner_id, repo_id

    def _classify_push(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        ids = self._extract_binding_ids(payload, require_repo=True)
        if ids is None:
            return "bad_request"
        ref = payload.get("ref")
        if not isinstance(ref, str) or not ref:
            return "bad_request"
        deleted = payload.get("deleted", False)
        forced = payload.get("forced", False)
        if not isinstance(deleted, bool) or not isinstance(forced, bool):
            return "bad_request"
        after = payload.get("after")
        if after is not None and (not isinstance(after, str) or not HEX40_RE.fullmatch(after)):
            return "bad_request"

        inst_id, owner_id, repo_id = ids
        if (
            inst_id != self._binding.installation_id
            or owner_id != self._binding.owner_id
            or repo_id != self._binding.repo_id
            or ref != self._binding.ref
        ):
            return "ignore"

        if deleted or after == ZERO_SHA:
            return (KIND_BRANCH_DELETED, True)
        if forced:
            return (KIND_PUSH_FORCED, True)
        return (KIND_PUSH, False)

    def _classify_ref_lifecycle(
        self, event: str, payload: dict[str, Any]
    ) -> str | tuple[str, bool]:
        ids = self._extract_binding_ids(payload, require_repo=True)
        if ids is None:
            return "bad_request"
        ref_type = payload.get("ref_type")
        ref = payload.get("ref")
        if not isinstance(ref_type, str) or not isinstance(ref, str) or not ref:
            return "bad_request"
        inst_id, owner_id, repo_id = ids
        if (
            inst_id != self._binding.installation_id
            or owner_id != self._binding.owner_id
            or repo_id != self._binding.repo_id
            or ref_type != "branch"
            or ref != self._binding.branch
        ):
            return "ignore"
        if event == "delete":
            return (KIND_BRANCH_DELETED, True)
        return (KIND_BRANCH_CREATED, False)

    def _classify_installation(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        action = payload.get("action")
        if not isinstance(action, str) or not action:
            return "bad_request"
        inst = payload.get("installation")
        inst_id = _extract_req_positive_int(inst, "id")
        if inst_id is None:
            return "bad_request"
        valid_acct, acct_id = _extract_opt_positive_int(
            inst.get("account") if isinstance(inst, dict) else None, "id"
        )
        if not valid_acct:
            return "bad_request"
        if inst_id != self._binding.installation_id:
            return "ignore"
        if acct_id is not None and acct_id != self._binding.owner_id:
            return (KIND_INSTALLATION_DELETED, True)
        if action == "deleted":
            return (KIND_INSTALLATION_DELETED, True)
        if action == "suspend":
            return (KIND_INSTALLATION_SUSPEND, True)
        if action == "new_permissions_accepted":
            return (KIND_INSTALLATION_PERMISSIONS, True)
        if action == "unsuspend":
            return (KIND_INSTALLATION_UNSUSPEND, False)
        if action == "created":
            return (KIND_INSTALLATION_CREATED, False)
        return "ignore"

    def _classify_installation_repositories(
        self, payload: dict[str, Any]
    ) -> str | tuple[str, bool]:
        action = payload.get("action")
        if not isinstance(action, str) or not action:
            return "bad_request"
        inst_id = _extract_req_positive_int(payload.get("installation"), "id")
        if inst_id is None:
            return "bad_request"
        if action == "removed":
            repos = payload.get("repositories_removed")
        elif action == "added":
            repos = payload.get("repositories_added")
        else:
            return "ignore"
        if not isinstance(repos, list):
            return "bad_request"
        matched = False
        for item in repos:
            rid = _extract_req_positive_int(item, "id")
            if rid is None:
                return "bad_request"
            if rid == self._binding.repo_id:
                matched = True
        if inst_id != self._binding.installation_id or not matched:
            return "ignore"
        if action == "removed":
            return (KIND_INSTALLATION_REPO_REMOVED, True)
        return (KIND_INSTALLATION_REPO_ADDED, False)

    def _classify_repository(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        action = payload.get("action")
        if not isinstance(action, str) or not action:
            return "bad_request"
        ids = self._extract_binding_ids(payload, require_repo=True)
        if ids is None:
            return "bad_request"
        inst_id, owner_id, repo_id = ids
        if repo_id != self._binding.repo_id:
            return "ignore"

        if action == "transferred":
            # On transfer, repository.owner.id is the NEW owner; match either
            # installation+repo or previous owner in changes.owner.from.
            prev_owner_id = self._extract_transfer_previous_owner(payload)
            if (
                inst_id == self._binding.installation_id
                or owner_id == self._binding.owner_id
                or prev_owner_id == self._binding.owner_id
            ):
                return (KIND_REPO_TRANSFERRED, True)
            return "ignore"

        if inst_id != self._binding.installation_id or owner_id != self._binding.owner_id:
            return "ignore"

        if action == "deleted":
            return (KIND_REPO_DELETED, True)
        if action == "privatized":
            return (KIND_REPO_PRIVATIZED, True)
        if action == "renamed":
            return (KIND_REPO_RENAMED, False)
        if action == "archived":
            return (KIND_REPO_ARCHIVED, False)
        if action == "unarchived":
            return (KIND_REPO_UNARCHIVED, False)
        if action == "publicized":
            return (KIND_REPO_PUBLICIZED, False)
        return "ignore"

    @staticmethod
    def _extract_transfer_previous_owner(payload: dict[str, Any]) -> int | None:
        changes = payload.get("changes")
        if not isinstance(changes, dict):
            return None
        owner_chg = changes.get("owner")
        if not isinstance(owner_chg, dict):
            return None
        frm = owner_chg.get("from")
        if not isinstance(frm, dict):
            return None
        for key in ("organization", "user"):
            pid = _extract_req_positive_int(frm.get(key), "id")
            if pid is not None:
                return pid
        return None

    def _classify_member(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        action = payload.get("action")
        if not isinstance(action, str) or not action:
            return "bad_request"
        ids = self._extract_binding_ids(payload, require_repo=True)
        if ids is None:
            return "bad_request"
        inst_id, owner_id, repo_id = ids
        if (
            inst_id != self._binding.installation_id
            or owner_id != self._binding.owner_id
            or repo_id != self._binding.repo_id
        ):
            return "ignore"
        if action == "removed":
            return (KIND_MEMBER_REMOVED, True)
        if action == "edited":
            return (KIND_MEMBER_EDITED, True)
        return "ignore"

    def _classify_membership(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        action = payload.get("action")
        if not isinstance(action, str) or not action:
            return "bad_request"
        inst_id = _extract_req_positive_int(payload.get("installation"), "id")
        org_id = _extract_req_positive_int(payload.get("organization"), "id")
        if inst_id is None or org_id is None:
            return "bad_request"
        if inst_id != self._binding.installation_id or org_id != self._binding.owner_id:
            return "ignore"
        if action == "removed":
            return (KIND_MEMBERSHIP_REMOVED, True)
        return "ignore"

    def _classify_organization(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        action = payload.get("action")
        if not isinstance(action, str) or not action:
            return "bad_request"
        inst_id = _extract_req_positive_int(payload.get("installation"), "id")
        org_id = _extract_req_positive_int(payload.get("organization"), "id")
        if inst_id is None or org_id is None:
            return "bad_request"
        if inst_id != self._binding.installation_id or org_id != self._binding.owner_id:
            return "ignore"
        if action == "member_removed":
            return (KIND_ORG_MEMBER_REMOVED, True)
        return "ignore"

    def _classify_team(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        action = payload.get("action")
        if not isinstance(action, str) or not action:
            return "bad_request"
        inst_id = _extract_req_positive_int(payload.get("installation"), "id")
        org_id = _extract_req_positive_int(payload.get("organization"), "id")
        if inst_id is None or org_id is None:
            return "bad_request"
        repo = payload.get("repository")
        if repo is not None:
            repo_id = _extract_req_positive_int(repo, "id")
            repo_owner_id = _extract_req_positive_int(
                repo.get("owner") if isinstance(repo, dict) else None, "id"
            )
            if repo_id is None or repo_owner_id is None:
                return "bad_request"
            if repo_id != self._binding.repo_id or repo_owner_id != self._binding.owner_id:
                return "ignore"
        if inst_id != self._binding.installation_id or org_id != self._binding.owner_id:
            return "ignore"
        if action == "removed_from_repository":
            return (KIND_TEAM_REMOVED_FROM_REPO, True)
        if action == "edited":
            return (KIND_TEAM_EDITED, True)
        if action == "deleted":
            return (KIND_TEAM_DELETED, True)
        return "ignore"

    def _classify_app_auth(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        action = payload.get("action")
        sender_id = _extract_req_positive_int(payload.get("sender"), "id")
        if not isinstance(action, str) or not action or sender_id is None:
            return "bad_request"
        if action == "revoked":
            return (KIND_APP_AUTH_REVOKED, True)
        return "ignore"

    def _classify_meta(self, payload: dict[str, Any]) -> str | tuple[str, bool]:
        action = payload.get("action")
        if not isinstance(action, str) or not action:
            return "bad_request"
        if action == "deleted":
            return (KIND_META_DELETED, True)
        return "ignore"

    def __repr__(self) -> str:
        return f"Webhook(binding={self._binding!r}, max_body_bytes={self._max_body_bytes})"

    __str__ = __repr__


@dataclass(frozen=True, slots=True)
class QueueEnvelope:
    """Opaque routing metadata queued between webhook ingress and the controller."""

    version: int
    delivery_id: str
    kind: str
    binding_key: str
    fence: bool
    received_at: int

    def __post_init__(self) -> None:
        if type(self.version) is not int or self.version != ENVELOPE_VERSION:
            raise ValueError("unsupported QueueEnvelope version")
        if not isinstance(self.delivery_id, str) or not DELIVERY_ID_RE.fullmatch(self.delivery_id):
            raise ValueError("invalid delivery_id")
        if not isinstance(self.kind, str) or self.kind not in VALID_ENVELOPE_KINDS:
            raise ValueError("unsupported QueueEnvelope kind")
        if not isinstance(self.binding_key, str) or not re.fullmatch(r"\A[0-9a-f]{32}\Z", self.binding_key):
            raise ValueError("invalid binding_key")
        if not isinstance(self.fence, bool):
            raise ValueError("fence must be a bool")
        _strict_non_negative_int(self.received_at, "received_at")

    def to_json(self) -> str:
        return json.dumps(
            {
                "v": self.version,
                "delivery_id": self.delivery_id,
                "kind": self.kind,
                "binding_key": self.binding_key,
                "fence": self.fence,
                "received_at": self.received_at,
            },
            separators=(",", ":"),
            sort_keys=True,
        )

    @classmethod
    def from_json(cls, raw: str | bytes, *, expected_binding_key: str) -> QueueEnvelope:
        raw_bytes = raw.encode("utf-8") if isinstance(raw, str) else raw
        if not isinstance(raw_bytes, bytes) or len(raw_bytes) > 4096:
            raise ValueError("queue envelope exceeds size limit")
        data = _strict_json_loads(raw_bytes, max_depth=4)
        expected_keys = frozenset({"v", "delivery_id", "kind", "binding_key", "fence", "received_at"})
        if not isinstance(data, dict) or frozenset(data.keys()) != expected_keys:
            raise ValueError("queue envelope schema mismatch")
        env = cls(
            version=data["v"],
            delivery_id=data["delivery_id"],
            kind=data["kind"],
            binding_key=data["binding_key"],
            fence=data["fence"],
            received_at=data["received_at"],
        )
        if not hmac.compare_digest(env.binding_key, expected_binding_key):
            raise ValueError("queue envelope binding_key mismatch")
        return env


class SQSEnqueueAdapter:
    """Durable, idempotent SQS FIFO enqueue adapter carrying only opaque routing metadata."""

    def __init__(
        self,
        sqs_client: Any,
        queue_url: str,
        binding: Binding,
        *,
        clock: Callable[[], float] = time.time,
    ) -> None:
        if not isinstance(queue_url, str) or not queue_url.endswith(".fifo"):
            raise ValueError("queue_url must target an SQS FIFO queue (.fifo)")
        if not isinstance(binding, Binding):
            raise TypeError("binding must be a github_sync.Binding")
        self._sqs = sqs_client
        self._queue_url = queue_url
        self._binding = binding
        self._binding_key = binding.opaque_key()
        self._clock = clock

    def __call__(self, delivery_id: str, kind: str) -> str:
        envelope = QueueEnvelope(
            version=ENVELOPE_VERSION,
            delivery_id=delivery_id,
            kind=kind,
            binding_key=self._binding_key,
            fence=is_fence_kind(kind),
            received_at=int(self._clock()),
        )
        body = envelope.to_json()
        dedup_id = hashlib.sha256(
            f"{self._binding_key}:{delivery_id}".encode("utf-8")
        ).hexdigest()
        resp = self._sqs.send_message(
            QueueUrl=self._queue_url,
            MessageBody=body,
            MessageGroupId=self._binding_key,
            MessageDeduplicationId=dedup_id,
        )
        if not isinstance(resp, Mapping):
            raise RuntimeError("SQS send_message returned unexpected response")
        msg_id = resp.get("MessageId")
        if not isinstance(msg_id, str) or not msg_id:
            raise RuntimeError("SQS send_message did not return MessageId")
        returned_md5 = resp.get("MD5OfMessageBody")
        if returned_md5 is not None:
            expected_md5 = hashlib.md5(body.encode("utf-8"), usedforsecurity=False).hexdigest()
            if not hmac.compare_digest(str(returned_md5), expected_md5):
                raise RuntimeError("SQS MD5OfMessageBody mismatch")
        return msg_id


class SQSConsumerAdapter:
    """Strict SQS consumer that validates opaque envelopes and deletes only after durable handling."""

    def __init__(
        self,
        sqs_client: Any,
        queue_url: str,
        binding: Binding,
        on_event: Callable[[str, str], Any],
        fence: Callable[[], Any] | None,
        *,
        max_messages: int = 10,
        wait_time_seconds: int = 0,
    ) -> None:
        if not isinstance(queue_url, str) or not queue_url.endswith(".fifo"):
            raise ValueError("queue_url must target an SQS FIFO queue (.fifo)")
        if not isinstance(binding, Binding):
            raise TypeError("binding must be a github_sync.Binding")
        if not callable(on_event) or (fence is not None and not callable(fence)):
            raise TypeError("on_event and fence must be callable")
        if type(max_messages) is not int or not (1 <= max_messages <= 10):
            raise ValueError("max_messages must be between 1 and 10")
        if type(wait_time_seconds) is not int or not (0 <= wait_time_seconds <= 20):
            raise ValueError("wait_time_seconds must be between 0 and 20")
        self._sqs = sqs_client
        self._queue_url = queue_url
        self._binding = binding
        self._binding_key = binding.opaque_key()
        self._on_event = on_event
        self._fence = fence
        self._max_messages = max_messages
        self._wait_time_seconds = wait_time_seconds

    def process_message(self, message: Mapping[str, Any]) -> QueueEnvelope:
        body = message.get("Body")
        receipt = message.get("ReceiptHandle")
        if not isinstance(body, str) or not isinstance(receipt, str) or not receipt:
            raise ValueError("malformed SQS message")
        envelope = QueueEnvelope.from_json(body, expected_binding_key=self._binding_key)
        if self._fence is not None and (envelope.fence or is_fence_kind(envelope.kind)):
            self._fence()
        self._on_event(envelope.delivery_id, envelope.kind)
        self._sqs.delete_message(QueueUrl=self._queue_url, ReceiptHandle=receipt)
        return envelope

    def poll_once(self) -> int:
        resp = self._sqs.receive_message(
            QueueUrl=self._queue_url,
            MaxNumberOfMessages=self._max_messages,
            WaitTimeSeconds=self._wait_time_seconds,
        )
        messages = resp.get("Messages") if isinstance(resp, Mapping) else None
        if not messages:
            return 0
        processed = 0
        for msg in messages:
            try:
                self.process_message(msg)
                processed += 1
            except Exception:
                # Leave message unacknowledged for SQS retry / DLQ redrive.
                continue
        return processed


class LambdaWebhookAdapter:
    """AWS API Gateway HTTP API v2 / Lambda Function URL adapter for Webhook."""

    def __init__(
        self,
        webhook: Webhook,
        *,
        expected_path: str | None = "/webhook",
    ) -> None:
        if not isinstance(webhook, Webhook):
            raise TypeError("webhook must be a github_sync.Webhook")
        self._webhook = webhook
        self._expected_path = expected_path

    def handle_event(self, event: Mapping[str, Any]) -> dict[str, Any]:
        if not isinstance(event, Mapping):
            return self._response(400)
        method, path = self._extract_method_and_path(event)
        if method is None:
            return self._response(400)
        if method.upper() != "POST":
            return self._response(405)
        if self._expected_path is not None and path != self._expected_path:
            return self._response(404)

        headers = self._extract_headers(event)
        if headers is None:
            return self._response(400)

        raw_body = event.get("body")
        if raw_body is None:
            return self._response(400)
        is_b64 = event.get("isBase64Encoded", False)
        if not isinstance(is_b64, bool):
            return self._response(400)
        if not isinstance(raw_body, str):
            return self._response(400)

        max_bytes = self._webhook.max_body_bytes
        if is_b64:
            # Bound base64 string size BEFORE decoding.
            max_b64_len = ((max_bytes + 2) // 3) * 4 + 64
            if len(raw_body) > max_b64_len:
                return self._response(413)
            try:
                body_bytes = base64.b64decode(raw_body.encode("ascii"), validate=True)
            except Exception:
                return self._response(400)
        else:
            if len(raw_body) > max_bytes:
                return self._response(413)
            body_bytes = raw_body.encode("utf-8")

        status = self._webhook(headers, body_bytes)
        return self._response(status)

    @staticmethod
    def _extract_method_and_path(event: Mapping[str, Any]) -> tuple[str | None, str | None]:
        req_ctx = event.get("requestContext")
        if isinstance(req_ctx, Mapping) and isinstance(req_ctx.get("http"), Mapping):
            http_ctx = req_ctx["http"]
            method = http_ctx.get("method")
            path = event.get("rawPath") or http_ctx.get("path")
            return (
                method if isinstance(method, str) else None,
                path if isinstance(path, str) else None,
            )
        method = event.get("httpMethod")
        path = event.get("path")
        return (
            method if isinstance(method, str) else None,
            path if isinstance(path, str) else None,
        )

    @staticmethod
    def _extract_headers(event: Mapping[str, Any]) -> dict[str, Any] | None:
        multi = event.get("multiValueHeaders")
        if isinstance(multi, Mapping):
            combined: dict[str, Any] = {}
            for k, v in multi.items():
                if not isinstance(k, str) or not isinstance(v, list):
                    return None
                low = k.strip().lower()
                if low in CRITICAL_WEBHOOK_HEADERS and len(v) != 1:
                    return None
                combined[k] = v
            return combined
        single = event.get("headers")
        if not isinstance(single, Mapping):
            return None
        return dict(single)

    @staticmethod
    def _response(status: int) -> dict[str, Any]:
        return {
            "statusCode": status,
            "headers": {
                "content-type": "application/json",
                "cache-control": "no-store",
            },
            "body": json.dumps({"status": status}, separators=(",", ":")),
        }


class HTTPWebhookServer:
    """Bounded local/VPC HTTP server adapter for Webhook (POST /webhook)."""

    def __init__(
        self,
        webhook: Webhook,
        *,
        host: str = "127.0.0.1",
        port: int = 0,
        path: str = "/webhook",
        request_timeout_seconds: float = 5.0,
    ) -> None:
        if not isinstance(webhook, Webhook):
            raise TypeError("webhook must be a github_sync.Webhook")
        self._webhook = webhook
        self._host = host
        self._requested_port = port
        self._path = path
        self._request_timeout_seconds = request_timeout_seconds
        self._server: ThreadingHTTPServer | None = None
        self._thread: threading.Thread | None = None

    @property
    def address(self) -> tuple[str, int]:
        if self._server is None:
            raise RuntimeError("HTTPWebhookServer is not running")
        host, port = self._server.server_address[:2]
        return str(host), int(port)

    @property
    def url(self) -> str:
        host, port = self.address
        return f"http://{host}:{port}{self._path}"

    def start(self) -> HTTPWebhookServer:
        if self._server is not None:
            return self
        webhook = self._webhook
        expected_path = self._path
        req_timeout = self._request_timeout_seconds

        class _Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def setup(self) -> None:
                super().setup()
                self.connection.settimeout(req_timeout)

            def _send_status(self, code: int) -> None:
                body = json.dumps({"status": code}, separators=(",", ":")).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Cache-Control", "no-store")
                self.send_header("Content-Length", str(len(body)))
                self.send_header("Connection", "close")
                self.end_headers()
                self.wfile.write(body)

            def do_POST(self) -> None:
                parsed = urllib.parse.urlsplit(self.path)
                if parsed.path != expected_path:
                    self._send_status(404)
                    return
                if self.headers.get("Transfer-Encoding"):
                    self._send_status(400)
                    return
                raw_cl = self.headers.get("Content-Length")
                if raw_cl is None:
                    self._send_status(411)
                    return
                try:
                    content_length = int(raw_cl.strip())
                except ValueError:
                    self._send_status(400)
                    return
                if content_length <= 0:
                    self._send_status(400)
                    return
                if content_length > webhook.max_body_bytes:
                    self._send_status(413)
                    return

                # Preserve duplicate header detection across raw header pairs.
                header_map: dict[str, list[str]] = {}
                for k, v in self.headers.items():
                    low = k.lower()
                    header_map.setdefault(low, []).append(v)

                try:
                    body = self.rfile.read(content_length)
                except (TimeoutError, OSError):
                    self._send_status(408)
                    return
                if len(body) != content_length:
                    self._send_status(400)
                    return

                status = webhook(header_map, body)
                self._send_status(status)

            def _reject_method(self) -> None:
                self._send_status(405)

            do_GET = _reject_method
            do_PUT = _reject_method
            do_PATCH = _reject_method
            do_DELETE = _reject_method
            do_HEAD = _reject_method
            do_OPTIONS = _reject_method

            def log_message(self, format: str, *args: Any) -> None:
                # Never log webhook headers or payloads.
                return

        server = ThreadingHTTPServer((self._host, self._requested_port), _Handler)
        server.daemon_threads = True
        self._server = server
        self._thread = threading.Thread(target=server.serve_forever, daemon=True)
        self._thread.start()
        return self

    def close(self) -> None:
        if self._server is not None:
            self._server.shutdown()
            self._server.server_close()
            self._server = None
        if self._thread is not None:
            self._thread.join(timeout=2.0)
            self._thread = None

    def __enter__(self) -> HTTPWebhookServer:
        return self.start()

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        self.close()
