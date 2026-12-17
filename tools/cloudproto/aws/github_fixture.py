"""Strict in-memory and loopback GitHub API + Git Smart HTTP test fixture.

Works with the production ``github_sync.GitHub`` client without bypassing
cryptographic App JWT verification, scoped installation tokens, numeric user
identity, exact Contents permission checks, branch ancestry, or Git Smart HTTP
authentication. Uses disposable local bare Git repositories only.
"""

from __future__ import annotations

import base64
import gzip
import hashlib
import hmac
import json
import os
import secrets
import shutil
import subprocess
import tempfile
import threading
import time
import urllib.parse
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from datetime import UTC, datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Self

from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import padding, rsa
from github_sync import (
    HEX40_RE,
    AppCredentials,
    Binding,
    GitHub,
    HTTPResponse,
    HTTPTransport,
    UserLink,
)


def _b64url_decode(segment: str) -> bytes:
    pad = "=" * ((4 - len(segment) % 4) % 4)
    return base64.urlsafe_b64decode((segment + pad).encode("ascii"))


def _iso_utc(epoch: float) -> str:
    return datetime.fromtimestamp(epoch, tz=UTC).strftime("%Y-%m-%dT%H:%M:%SZ")


def _pkt_line(payload: bytes) -> bytes:
    return f"{len(payload) + 4:04x}".encode("ascii") + payload


def _clean_git_env(home_dir: str) -> dict[str, str]:
    return {
        "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
        "HOME": home_dir,
        "XDG_CONFIG_HOME": home_dir,
        "LC_ALL": "C",
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_CONFIG_GLOBAL": "/dev/null",
        "GIT_TERMINAL_PROMPT": "0",
        "GIT_AUTHOR_NAME": "Rhizome Fixture",
        "GIT_AUTHOR_EMAIL": "fixture@example.invalid",
        "GIT_COMMITTER_NAME": "Rhizome Fixture",
        "GIT_COMMITTER_EMAIL": "fixture@example.invalid",
    }


def create_local_bare_origin(
    origin_dir: str | Path,
    *,
    branch: str = "main",
    files: Mapping[str, str | bytes] | None = None,
    message: str = "initial commit",
    git_bin: str | None = None,
) -> tuple[Path, str]:
    """Create a disposable local bare Git origin with one verified commit on ``branch``."""
    git = git_bin or shutil.which("git") or "git"
    bare = Path(origin_dir)
    bare.mkdir(parents=True, mode=0o700, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="rzm-origin-build-") as tmp:
        home = os.path.join(tmp, "home")
        work = os.path.join(tmp, "work")
        os.makedirs(home, mode=0o700)
        os.makedirs(work, mode=0o700)
        env = _clean_git_env(home)
        subprocess.run([git, "init", "--bare", "--quiet", str(bare)], env=env, check=True)
        subprocess.run([git, "init", "--quiet", work], env=env, check=True)
        subprocess.run([git, "-C", work, "checkout", "-q", "-b", branch], env=env, check=True)
        initial_files = files if files is not None else {"README.md": "# Synthetic Vault\n"}
        for rel_path, content in initial_files.items():
            dest = Path(work) / rel_path
            dest.parent.mkdir(parents=True, exist_ok=True)
            if isinstance(content, bytes):
                dest.write_bytes(content)
            else:
                dest.write_text(content, encoding="utf-8")
        subprocess.run([git, "-C", work, "add", "-A"], env=env, check=True)
        subprocess.run([git, "-C", work, "commit", "-q", "-m", message], env=env, check=True)
        sha = subprocess.check_output(
            [git, "-C", work, "rev-parse", "HEAD"], env=env, text=True
        ).strip()
        subprocess.run(
            [git, "-C", work, "push", "-q", str(bare), f"HEAD:refs/heads/{branch}"],
            env=env,
            check=True,
        )
        subprocess.run(
            [git, "--git-dir", str(bare), "symbolic-ref", "HEAD", f"refs/heads/{branch}"],
            env=env,
            check=True,
        )
    return bare.resolve(), sha


def commit_to_origin(
    origin_dir: str | Path,
    *,
    branch: str = "main",
    files: Mapping[str, str | bytes] | None = None,
    delete_files: tuple[str, ...] = (),
    message: str = "update",
    force: bool = False,
    orphan: bool = False,
    git_bin: str | None = None,
) -> str:
    """Push a real fast-forward or rewritten commit to a disposable local bare Git origin."""
    git = git_bin or shutil.which("git") or "git"
    bare = Path(origin_dir).resolve()
    with tempfile.TemporaryDirectory(prefix="rzm-origin-push-") as tmp:
        home = os.path.join(tmp, "home")
        work = os.path.join(tmp, "work")
        os.makedirs(home, mode=0o700)
        env = _clean_git_env(home)
        if orphan:
            os.makedirs(work, mode=0o700)
            subprocess.run([git, "init", "--quiet", work], env=env, check=True)
            subprocess.run([git, "-C", work, "checkout", "-q", "-b", branch], env=env, check=True)
        else:
            subprocess.run(
                [git, "clone", "--quiet", "--branch", branch, str(bare), work],
                env=env,
                check=True,
            )
        for rel_path in delete_files:
            target = Path(work) / rel_path
            if target.exists():
                target.unlink()
        for rel_path, content in (files or {}).items():
            dest = Path(work) / rel_path
            dest.parent.mkdir(parents=True, exist_ok=True)
            if isinstance(content, bytes):
                dest.write_bytes(content)
            else:
                dest.write_text(content, encoding="utf-8")
        subprocess.run([git, "-C", work, "add", "-A"], env=env, check=True)
        subprocess.run(
            [git, "-C", work, "commit", "-q", "--allow-empty", "-m", message],
            env=env,
            check=True,
        )
        sha = subprocess.check_output(
            [git, "-C", work, "rev-parse", "HEAD"], env=env, text=True
        ).strip()
        push_args = [git, "-C", work, "push", "-q"]
        if force or orphan:
            push_args.append("--force")
        push_args.extend([str(bare), f"HEAD:refs/heads/{branch}"])
        subprocess.run(push_args, env=env, check=True)
    return sha


@dataclass(slots=True)
class _FixtureUser:
    subject: str
    linked_github_user_id: int
    actual_github_user_id: int
    token: str = field(repr=False)
    pull: bool = True
    contents_permission: str | None = "read"
    suspended: bool = False
    token_revoked: bool = False
    token_expired: bool = False
    local_revoked: bool = False
    local_expires_at: float | None = None
    in_installation: bool = True
    app_id: int = 1001
    oauth_scopes: str | None = None
    login: str = "user"


@dataclass(slots=True)
class _MintedInstallationToken:
    token: str = field(repr=False)
    installation_id: int
    repo_ids: frozenset[int]
    permissions: dict[str, str]
    expires_at: float
    revoked: bool = False


@dataclass(slots=True)
class _FaultRule:
    endpoint_prefix: str | None
    status: int
    body: bytes
    headers: dict[str, str]
    remaining_count: int | None
    delay_seconds: float


class _InMemoryTransport:
    """In-memory HTTPTransport backed directly by GitHubFixture._dispatch."""

    def __init__(self, fixture: GitHubFixture) -> None:
        self._fixture = fixture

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
        target = parsed.path or "/"
        if parsed.query:
            target = f"{target}?{parsed.query}"
        resp = self._fixture._dispatch_api(method, target, headers, body or b"")
        if len(resp.body) > max_response_bytes:
            from github_sync import GitHubUnavailableError

            raise GitHubUnavailableError("GitHub response exceeded byte limit")
        return resp


class GitHubFixture:
    """Reusable strict GitHub API + Git Smart HTTP fixture for parent integration.

    Supports both zero-socket in-memory mode (via ``fixture.client()``) and
    loopback HTTP mode (via ``with fixture:`` or ``fixture.start()``) with
    real authenticated ``git fetch`` against a disposable local bare Git origin.
    """

    def __init__(
        self,
        binding: Binding,
        *,
        app_id: int = 1001,
        owner_login: str = "acme",
        repo_name: str = "vault",
        head: str | None = None,
        origin_dir: str | Path | None = None,
        follow_origin: bool = True,
        webhook_secret: bytes | None = None,
        rate_limit: int = 5000,
        git_bin: str | None = None,
        clock: Callable[[], float] = time.time,
    ) -> None:
        if not isinstance(binding, Binding):
            raise TypeError("binding must be a github_sync.Binding")
        self._binding = binding
        self._app_id = app_id
        self._owner_login = owner_login
        self._repo_name = repo_name
        self._clock = clock
        self._git_bin = git_bin or shutil.which("git") or "git"
        self._lock = threading.RLock()

        # Generate an ephemeral RSA keypair in memory (never hardcoded).
        self._rsa_private = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        self._rsa_public = self._rsa_private.public_key()
        pem = self._rsa_private.private_bytes(
            encoding=serialization.Encoding.PEM,
            format=serialization.PrivateFormat.PKCS8,
            encryption_algorithm=serialization.NoEncryption(),
        )
        self._app_credentials = AppCredentials(app_id=app_id, private_key_pem=pem)
        self._webhook_secret = (
            bytes(webhook_secret) if webhook_secret is not None else secrets.token_bytes(32)
        )

        # Mutable GitHub state protected by self._lock.
        self._current_owner_id = binding.owner_id
        self._installation_deleted = False
        self._installation_suspended = False
        self._installation_contents_permission: str | None = "read"
        self._installation_repos: set[int] = {binding.repo_id}
        self._repo_deleted = False
        self._repo_disabled = False

        self._origin_dir: Path | None = None
        self._follow_origin = follow_origin
        self._head: str | None = None
        self._branch_deleted = False
        self._branch_deleted_override = False
        # Ordered lineage history for in-memory ancestry checks: oldest -> newest.
        self._lineage: list[str] = []
        self._known_commits: set[str] = set()

        if origin_dir is not None:
            self.attach_origin(origin_dir, follow_origin=follow_origin)
        if head is not None:
            self.set_head(head, force=True)
        elif self._origin_dir is None:
            initial = hashlib.sha1(
                f"init:{binding.installation_id}:{binding.owner_id}:{binding.repo_id}:{binding.branch}".encode()
            ).hexdigest()
            self._head = initial
            self._lineage = [initial]
            self._known_commits = {initial}

        self._users: dict[str, _FixtureUser] = {}
        self._users_by_token: dict[str, _FixtureUser] = {}
        self._inst_tokens: dict[str, _MintedInstallationToken] = {}
        self._minted_token_permissions_override: dict[str, str] | None = None
        self._minted_token_repos_override: list[dict[str, Any]] | None = None
        self._extra_installations: list[dict[str, Any]] = []
        self._installations_page_size: int = 100
        self._malicious_next_link: str | None = None

        self._rate_limit_limit = rate_limit
        self._rate_limit_remaining = rate_limit
        self._rate_limit_reset = int(clock()) + 3600
        self._faults: list[_FaultRule] = []
        self._request_log: list[tuple[str, str, str, int]] = []

        self._server: ThreadingHTTPServer | None = None
        self._thread: threading.Thread | None = None

    @property
    def binding(self) -> Binding:
        return self._binding

    @property
    def app_credentials(self) -> AppCredentials:
        return self._app_credentials

    @property
    def webhook_secret(self) -> bytes:
        return self._webhook_secret

    @property
    def full_name(self) -> str:
        return f"{self._owner_login}/{self._repo_name}"

    @property
    def api_base_url(self) -> str:
        if self._server is None:
            return "https://api.github.invalid"
        host, port = self._server.server_address[:2]
        return f"http://{host}:{port}"

    @property
    def git_base_url(self) -> str:
        if self._server is None:
            return "https://github.invalid"
        host, port = self._server.server_address[:2]
        return f"http://{host}:{port}/git"

    @property
    def request_log(self) -> list[tuple[str, str, str, int]]:
        with self._lock:
            return list(self._request_log)

    def clear_request_log(self) -> None:
        with self._lock:
            self._request_log.clear()

    def in_memory_transport(self) -> HTTPTransport:
        return _InMemoryTransport(self)

    def client(self, **overrides: Any) -> GitHub:
        """Build a genuine ``github_sync.GitHub`` pointed at this fixture."""
        kwargs: dict[str, Any] = {
            "binding": self._binding,
            "app_credentials": self._app_credentials,
            "user_links": self.get_user_link,
            "clock": self._clock,
        }
        if self._server is not None:
            kwargs["api_base_url"] = self.api_base_url
            kwargs["git_base_url"] = self.git_base_url
            kwargs["allow_loopback_http"] = True
        else:
            kwargs["api_base_url"] = "https://api.github.invalid"
            kwargs["git_base_url"] = "https://github.invalid"
            kwargs["transport"] = self.in_memory_transport()
        kwargs.update(overrides)
        return GitHub(**kwargs)

    # --- Mutable head, branch, and local bare Git origin helpers ---

    def attach_origin(self, origin_dir: str | Path, *, follow_origin: bool = True) -> None:
        origin_path = Path(origin_dir).resolve()
        if not (origin_path / "HEAD").is_file():
            raise ValueError("origin_dir must be a bare Git repository")
        with self._lock:
            self._origin_dir = origin_path
            self._follow_origin = follow_origin
            self._sync_head_from_origin_locked()

    def _sync_head_from_origin_locked(self) -> None:
        if self._origin_dir is None:
            return
        with tempfile.TemporaryDirectory(prefix="rzm-fix-git-") as home:
            proc = subprocess.run(
                [
                    self._git_bin,
                    "--git-dir",
                    str(self._origin_dir),
                    "rev-parse",
                    "--verify",
                    f"{self._binding.ref}^{{commit}}",
                ],
                env=_clean_git_env(home),
                capture_output=True,
                text=True,
                check=False,
            )
            if proc.returncode == 0:
                sha = proc.stdout.strip()
                if HEX40_RE.fullmatch(sha):
                    self._head = sha
                    self._branch_deleted = False
                    self._known_commits.add(sha)
                    if sha not in self._lineage:
                        self._lineage.append(sha)
            else:
                self._head = None
                self._branch_deleted = True

    @property
    def head(self) -> str | None:
        with self._lock:
            if (
                self._origin_dir is not None
                and self._follow_origin
                and not self._branch_deleted_override
            ):
                self._sync_head_from_origin_locked()
            return None if (self._branch_deleted or self._branch_deleted_override) else self._head

    def set_head(self, sha: str, *, force: bool = False) -> None:
        """Advance head (fast-forward when force=False, rewrite lineage when force=True)."""
        if not isinstance(sha, str) or not HEX40_RE.fullmatch(sha):
            raise ValueError("sha must be a 40-char lowercase hex string")
        with self._lock:
            self._head = sha
            self._branch_deleted = False
            self._branch_deleted_override = False
            self._known_commits.add(sha)
            if force or not self._lineage:
                self._lineage = [sha]
            elif self._lineage[-1] != sha:
                self._lineage.append(sha)

    def delete_branch(self) -> None:
        with self._lock:
            self._branch_deleted = True
            self._branch_deleted_override = True
            self._head = None

    def restore_branch(self, sha: str) -> None:
        self.set_head(sha, force=True)

    # --- Mutable user link, permissions, and revocation helpers ---

    def add_user(
        self,
        subject: str,
        github_user_id: int,
        *,
        pull: bool = True,
        contents: str | None = "read",
        expires_at: float | None = None,
        revoked: bool = False,
        suspended: bool = False,
        app_id: int | None = None,
        oauth_scopes: str | None = None,
        login: str | None = None,
    ) -> UserLink:
        token = f"rzm-usr-{secrets.token_hex(20)}"
        user = _FixtureUser(
            subject=subject,
            linked_github_user_id=github_user_id,
            actual_github_user_id=github_user_id,
            token=token,
            pull=pull,
            contents_permission=contents,
            suspended=suspended,
            local_revoked=revoked,
            local_expires_at=expires_at,
            app_id=self._app_id if app_id is None else app_id,
            oauth_scopes=oauth_scopes,
            login=login or f"user-{github_user_id}",
        )
        with self._lock:
            old = self._users.get(subject)
            if old is not None:
                self._users_by_token.pop(old.token, None)
            self._users[subject] = user
            self._users_by_token[token] = user
            return self._make_user_link_locked(user)

    def _make_user_link_locked(self, user: _FixtureUser) -> UserLink:
        return UserLink(
            subject=user.subject,
            github_user_id=user.linked_github_user_id,
            user_token=user.token,
            expires_at=user.local_expires_at,
            revoked=user.local_revoked,
        )

    def get_user_link(self, subject: str) -> UserLink | None:
        with self._lock:
            user = self._users.get(subject)
            return None if user is None else self._make_user_link_locked(user)

    def set_user_permission(
        self,
        subject: str,
        *,
        pull: bool | None = None,
        contents: Any = ...,
        suspended: bool | None = None,
        in_installation: bool | None = None,
        local_revoked: bool | None = None,
    ) -> None:
        with self._lock:
            user = self._users[subject]
            if pull is not None:
                user.pull = pull
            if contents is not ...:
                user.contents_permission = contents
            if suspended is not None:
                user.suspended = suspended
            if in_installation is not None:
                user.in_installation = in_installation
            if local_revoked is not None:
                user.local_revoked = local_revoked

    def revoke_user(self, subject: str, *, mode: str = "github") -> None:
        """Revoke a user's access via github repo removal, token revocation, app auth, or local link."""
        with self._lock:
            user = self._users[subject]
            if mode == "github":
                user.pull = False
            elif mode == "token":
                user.token_revoked = True
            elif mode == "app_auth":
                user.in_installation = False
            elif mode == "local":
                user.local_revoked = True
            else:
                raise ValueError(f"unsupported revoke mode: {mode}")

    def transfer_user_identity(self, subject: str, new_github_user_id: int) -> None:
        """Simulate identity swap where the token resolves to a different numeric GitHub ID."""
        with self._lock:
            self._users[subject].actual_github_user_id = new_github_user_id

    def expire_user_token(self, subject: str) -> None:
        with self._lock:
            self._users[subject].token_expired = True

    def set_user_oauth_scopes(self, subject: str, scopes: str | None) -> None:
        with self._lock:
            self._users[subject].oauth_scopes = scopes

    # --- Mutable installation / repo state helpers ---

    def suspend_installation(self) -> None:
        with self._lock:
            self._installation_suspended = True

    def unsuspend_installation(self) -> None:
        with self._lock:
            self._installation_suspended = False

    def delete_installation(self) -> None:
        with self._lock:
            self._installation_deleted = True

    def set_installation_contents_permission(self, permission: str | None) -> None:
        with self._lock:
            self._installation_contents_permission = permission

    def remove_repo_from_installation(self) -> None:
        with self._lock:
            self._installation_repos.discard(self._binding.repo_id)

    def add_repo_to_installation(self) -> None:
        with self._lock:
            self._installation_repos.add(self._binding.repo_id)

    def transfer_repo(self, new_owner_id: int) -> None:
        with self._lock:
            self._current_owner_id = new_owner_id

    def delete_repo(self) -> None:
        with self._lock:
            self._repo_deleted = True

    def disable_repo(self, disabled: bool = True) -> None:
        with self._lock:
            self._repo_disabled = disabled

    def revoke_installation_tokens(self) -> None:
        with self._lock:
            for item in self._inst_tokens.values():
                item.revoked = True

    def set_minted_token_override(
        self,
        *,
        permissions: dict[str, str] | None = None,
        repositories: list[dict[str, Any]] | None = None,
    ) -> None:
        """Test helper to inject malformed/overprivileged installation token responses."""
        with self._lock:
            self._minted_token_permissions_override = permissions
            self._minted_token_repos_override = repositories

    def configure_installations_pagination(
        self,
        *,
        extra_installations: list[dict[str, Any]] | None = None,
        page_size: int = 100,
        malicious_next_link: str | None = None,
    ) -> None:
        with self._lock:
            self._extra_installations = list(extra_installations or [])
            self._installations_page_size = page_size
            self._malicious_next_link = malicious_next_link

    # --- Fault & rate-limit injection ---

    def set_rate_limit(
        self,
        limit: int,
        remaining: int,
        reset_epoch: int | None = None,
    ) -> None:
        with self._lock:
            self._rate_limit_limit = limit
            self._rate_limit_remaining = remaining
            if reset_epoch is not None:
                self._rate_limit_reset = reset_epoch

    def inject_fault(
        self,
        endpoint_prefix: str | None = None,
        *,
        status: int = 500,
        body: bytes = b'{"message":"injected fault"}',
        headers: Mapping[str, str] | None = None,
        count: int | None = None,
        delay_seconds: float = 0.0,
    ) -> None:
        with self._lock:
            self._faults.append(
                _FaultRule(
                    endpoint_prefix=endpoint_prefix,
                    status=status,
                    body=body,
                    headers={k.lower(): v for k, v in (headers or {}).items()},
                    remaining_count=count,
                    delay_seconds=delay_seconds,
                )
            )

    def clear_faults(self) -> None:
        with self._lock:
            self._faults.clear()

    # --- Webhook payload builders and HMAC-SHA256 signer ---

    def sign_webhook(
        self,
        event: str,
        payload: Mapping[str, Any],
        *,
        delivery_id: str | None = None,
        secret: bytes | None = None,
        content_type: str = "application/json",
    ) -> tuple[dict[str, str], bytes]:
        raw_body = json.dumps(payload, separators=(",", ":"), sort_keys=True).encode("utf-8")
        sig_secret = self._webhook_secret if secret is None else secret
        sig = "sha256=" + hmac.new(sig_secret, raw_body, hashlib.sha256).hexdigest()
        headers = {
            "Content-Type": content_type,
            "X-GitHub-Event": event,
            "X-GitHub-Delivery": delivery_id or f"del-{secrets.token_hex(8)}",
            "X-Hub-Signature-256": sig,
        }
        return headers, raw_body

    def make_push_webhook(
        self,
        before: str,
        after: str,
        *,
        forced: bool = False,
        deleted: bool = False,
        branch: str | None = None,
        delivery_id: str | None = None,
        installation_id: int | None = None,
        owner_id: int | None = None,
        repo_id: int | None = None,
    ) -> tuple[dict[str, str], bytes]:
        ref_branch = self._binding.branch if branch is None else branch
        payload = {
            "ref": f"refs/heads/{ref_branch}",
            "before": before,
            "after": after,
            "forced": forced,
            "deleted": deleted,
            "installation": {
                "id": self._binding.installation_id if installation_id is None else installation_id
            },
            "repository": {
                "id": self._binding.repo_id if repo_id is None else repo_id,
                "owner": {
                    "id": self._binding.owner_id if owner_id is None else owner_id,
                },
            },
        }
        return self.sign_webhook("push", payload, delivery_id=delivery_id)

    # --- Loopback HTTP server lifecycle ---

    def start(self) -> GitHubFixture:
        if self._server is not None:
            return self
        fixture = self

        class _Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def _read_body(self) -> bytes:
                te = (self.headers.get("Transfer-Encoding") or "").lower()
                if "chunked" in te:
                    chunks: list[bytes] = []
                    while True:
                        line = self.rfile.readline()
                        if not line:
                            break
                        size = int(line.split(b";", 1)[0].strip(), 16)
                        if size == 0:
                            # Consume trailing CRLF after final zero chunk.
                            self.rfile.readline()
                            break
                        chunks.append(self.rfile.read(size))
                        self.rfile.read(2)
                    return b"".join(chunks)
                raw_cl = self.headers.get("Content-Length")
                if raw_cl is not None:
                    length = int(raw_cl)
                    if length > 0:
                        return self.rfile.read(length)
                return b""

            def _handle(self, method: str) -> None:
                body = self._read_body()
                headers = {k.lower(): v for k, v in self.headers.items()}
                if self.path.startswith("/git/"):
                    resp = fixture._dispatch_git_http(method, self.path, headers, body)
                else:
                    resp = fixture._dispatch_api(method, self.path, headers, body)
                self.send_response(resp.status)
                for hk, hv in resp.headers.items():
                    self.send_header(hk, hv)
                self.send_header("Content-Length", str(len(resp.body)))
                self.send_header("Connection", "close")
                self.end_headers()
                self.wfile.write(resp.body)

            def do_GET(self) -> None:
                self._handle("GET")

            def do_POST(self) -> None:
                self._handle("POST")

            def log_message(self, format: str, *args: Any) -> None:
                return

        server = ThreadingHTTPServer(("127.0.0.1", 0), _Handler)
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

    def __enter__(self) -> Self:
        return self.start()

    def __exit__(self, exc_type: object, exc: object, tb: object) -> None:
        self.close()

    # --- Internal strict GitHub REST API dispatcher ---

    def _base_headers_locked(self) -> dict[str, str]:
        return {
            "content-type": "application/json",
            "x-ratelimit-limit": str(self._rate_limit_limit),
            "x-ratelimit-remaining": str(max(0, self._rate_limit_remaining)),
            "x-ratelimit-reset": str(self._rate_limit_reset),
        }

    def _json_resp_locked(
        self,
        status: int,
        payload: Any,
        *,
        extra_headers: Mapping[str, str] | None = None,
    ) -> HTTPResponse:
        headers = self._base_headers_locked()
        if extra_headers:
            headers.update({k.lower(): v for k, v in extra_headers.items()})
        return HTTPResponse(
            status=status,
            headers=headers,
            body=json.dumps(payload, separators=(",", ":")).encode("utf-8"),
        )

    def _check_fault_locked(self, path: str) -> _FaultRule | None:
        for idx, rule in enumerate(self._faults):
            if rule.endpoint_prefix is None or path.startswith(rule.endpoint_prefix):
                if rule.remaining_count is not None:
                    rule.remaining_count -= 1
                    if rule.remaining_count <= 0:
                        self._faults.pop(idx)
                return rule
        return None

    def _dispatch_api(
        self,
        method: str,
        raw_target: str,
        headers: Mapping[str, str],
        body: bytes,
    ) -> HTTPResponse:
        parsed = urllib.parse.urlsplit(raw_target)
        path = parsed.path
        query = urllib.parse.parse_qs(parsed.query)
        norm_headers = {k.lower(): v for k, v in headers.items()}

        delay = 0.0
        with self._lock:
            fault = self._check_fault_locked(path)
            if fault is not None:
                delay = fault.delay_seconds
        if delay > 0:
            time.sleep(delay)

        with self._lock:
            if fault is not None:
                resp_headers = self._base_headers_locked()
                resp_headers.update(fault.headers)
                self._request_log.append((method, path, "fault", fault.status))
                return HTTPResponse(status=fault.status, headers=resp_headers, body=fault.body)

            if self._rate_limit_remaining <= 0:
                self._request_log.append((method, path, "rate_limited", 429))
                return self._json_resp_locked(
                    429,
                    {"message": "API rate limit exceeded"},
                    extra_headers={"retry-after": "60"},
                )
            self._rate_limit_remaining -= 1

            auth_header = norm_headers.get("authorization", "")
            auth_kind, principal = self._authenticate_bearer_locked(auth_header)
            if auth_kind == "none":
                self._request_log.append((method, path, "unauthenticated", 401))
                return self._json_resp_locked(401, {"message": "Bad credentials"})

            resp = self._route_api_locked(method, path, query, body, auth_kind, principal)
            self._request_log.append((method, path, auth_kind, resp.status))
            return resp

    def _authenticate_bearer_locked(self, auth_header: str) -> tuple[str, Any]:
        if not auth_header.startswith("Bearer "):
            return "none", None
        token = auth_header[len("Bearer ") :].strip()
        if not token:
            return "none", None

        # 1. Check App RS256 JWT (3 dot-separated segments).
        if token.count(".") == 2:
            if self._verify_app_jwt_locked(token):
                return "app_jwt", self._app_id
            return "none", None

        # 2. Check minted installation token.
        inst_tok = self._inst_tokens.get(token)
        if inst_tok is not None:
            if inst_tok.revoked or self._clock() >= inst_tok.expires_at:
                return "none", None
            return "installation", inst_tok

        # 3. Check user token.
        user = self._users_by_token.get(token)
        if user is not None:
            if user.token_revoked or user.token_expired:
                return "none", None
            return "user", user

        return "none", None

    def _verify_app_jwt_locked(self, jwt_str: str) -> bool:
        try:
            head_b64, pay_b64, sig_b64 = jwt_str.split(".")
            header = json.loads(_b64url_decode(head_b64).decode("utf-8"))
            payload = json.loads(_b64url_decode(pay_b64).decode("utf-8"))
            sig = _b64url_decode(sig_b64)
            if header.get("alg") != "RS256" or header.get("typ") != "JWT":
                return False
            if str(payload.get("iss")) != str(self._app_id):
                return False
            iat = payload.get("iat")
            exp = payload.get("exp")
            if type(iat) is not int or type(exp) is not int:
                return False
            now = int(self._clock())
            if iat > now + 60 or exp <= now or (exp - iat) > 660:
                return False
            signing_input = f"{head_b64}.{pay_b64}".encode("ascii")
            self._rsa_public.verify(sig, signing_input, padding.PKCS1v15(), hashes.SHA256())
            return True
        except (InvalidSignature, ValueError, TypeError, AttributeError, RecursionError):
            return False

    def _installation_payload_locked(self, *, permissions: dict[str, str] | None = None) -> dict[str, Any]:
        if permissions is None:
            perms: dict[str, str] = {"metadata": "read"}
            if self._installation_contents_permission is not None:
                perms["contents"] = self._installation_contents_permission
        else:
            perms = dict(permissions)
        return {
            "id": self._binding.installation_id,
            "app_id": self._app_id,
            "account": {"id": self._binding.owner_id, "login": self._owner_login},
            "suspended_at": _iso_utc(self._clock()) if self._installation_suspended else None,
            "permissions": perms,
        }

    def _route_api_locked(
        self,
        method: str,
        path: str,
        query: dict[str, list[str]],
        body: bytes,
        auth_kind: str,
        principal: Any,
    ) -> HTTPResponse:
        # GET /app/installations/{installation_id}
        inst_prefix = "/app/installations/"
        if path.startswith(inst_prefix):
            rest = path[len(inst_prefix) :]
            if method == "GET" and "/" not in rest:
                if auth_kind != "app_jwt":
                    return self._json_resp_locked(403, {"message": "App JWT required"})
                if rest != str(self._binding.installation_id) or self._installation_deleted:
                    return self._json_resp_locked(404, {"message": "Not Found"})
                return self._json_resp_locked(200, self._installation_payload_locked())
            if method == "POST" and rest.endswith("/access_tokens"):
                if auth_kind != "app_jwt":
                    return self._json_resp_locked(403, {"message": "App JWT required"})
                req_id = rest[: -len("/access_tokens")]
                return self._handle_mint_installation_token_locked(req_id, body)
            return self._json_resp_locked(404, {"message": "Not Found"})

        # GET /user
        if method == "GET" and path == "/user":
            if auth_kind != "user":
                return self._json_resp_locked(403, {"message": "User token required"})
            user: _FixtureUser = principal
            extra = {"x-oauth-scopes": user.oauth_scopes} if user.oauth_scopes else None
            return self._json_resp_locked(
                200,
                {
                    "id": user.actual_github_user_id,
                    "login": user.login,
                    "suspended_at": _iso_utc(self._clock()) if user.suspended else None,
                },
                extra_headers=extra,
            )

        # GET /user/installations
        if method == "GET" and path == "/user/installations":
            if auth_kind != "user":
                return self._json_resp_locked(403, {"message": "User token required"})
            user = principal
            if user.oauth_scopes:
                return self._json_resp_locked(403, {"message": "GitHub App user token required"})
            return self._handle_user_installations_locked(user, query)

        # /repositories/{repo_id}...
        repo_prefix = "/repositories/"
        if method == "GET" and path.startswith(repo_prefix):
            return self._handle_repository_routes_locked(
                path[len(repo_prefix) :], auth_kind, principal
            )

        return self._json_resp_locked(404, {"message": "Not Found"})

    def _handle_mint_installation_token_locked(self, req_id: str, body: bytes) -> HTTPResponse:
        if req_id != str(self._binding.installation_id) or self._installation_deleted:
            return self._json_resp_locked(404, {"message": "Not Found"})
        if self._installation_suspended:
            return self._json_resp_locked(403, {"message": "Installation suspended"})
        try:
            req = json.loads(body.decode("utf-8")) if body else {}
        except (ValueError, RecursionError):
            return self._json_resp_locked(400, {"message": "Invalid JSON"})
        if not isinstance(req, dict):
            return self._json_resp_locked(400, {"message": "Invalid request"})

        repo_ids = req.get("repository_ids")
        if not isinstance(repo_ids, list) or not repo_ids:
            return self._json_resp_locked(422, {"message": "repository_ids required"})
        for rid in repo_ids:
            if type(rid) is not int or rid not in self._installation_repos:
                return self._json_resp_locked(422, {"message": "repository not in installation"})

        req_perms = req.get("permissions")
        if not isinstance(req_perms, dict) or not req_perms:
            return self._json_resp_locked(422, {"message": "permissions required"})
        for perm_key, perm_val in req_perms.items():
            if perm_key == "contents":
                if self._installation_contents_permission is None or (
                    perm_val == "write" and self._installation_contents_permission != "write"
                ):
                    return self._json_resp_locked(422, {"message": "requested contents permission unavailable"})
            elif perm_key != "metadata":
                return self._json_resp_locked(422, {"message": "unsupported permission"})

        token_val = f"rzm-inst-{secrets.token_hex(20)}"
        expires_at = self._clock() + 3600.0
        granted_perms = (
            dict(self._minted_token_permissions_override)
            if self._minted_token_permissions_override is not None
            else {"metadata": "read", **req_perms}
        )
        self._inst_tokens[token_val] = _MintedInstallationToken(
            token=token_val,
            installation_id=self._binding.installation_id,
            repo_ids=frozenset(repo_ids),
            permissions=granted_perms,
            expires_at=expires_at,
        )
        repos_payload = (
            list(self._minted_token_repos_override)
            if self._minted_token_repos_override is not None
            else [
                {
                    "id": self._binding.repo_id,
                    "name": self._repo_name,
                    "full_name": self.full_name,
                    "owner": {"id": self._current_owner_id, "login": self._owner_login},
                }
            ]
        )
        return self._json_resp_locked(
            201,
            {
                "token": token_val,
                "expires_at": _iso_utc(expires_at),
                "permissions": granted_perms,
                "repository_selection": "selected",
                "repositories": repos_payload,
            },
        )

    def _handle_user_installations_locked(
        self, user: _FixtureUser, query: dict[str, list[str]]
    ) -> HTTPResponse:
        items = list(self._extra_installations)
        if user.in_installation and not self._installation_deleted:
            perms: dict[str, str] = {"metadata": "read"}
            if user.contents_permission is not None and self._installation_contents_permission is not None:
                perms["contents"] = user.contents_permission
            inst = self._installation_payload_locked(permissions=perms)
            inst["app_id"] = user.app_id
            items.append(inst)

        page = 1
        if "page" in query:
            try:
                page = max(1, int(query["page"][0]))
            except ValueError:
                return self._json_resp_locked(400, {"message": "invalid page"})
        page_size = max(1, self._installations_page_size)
        start = (page - 1) * page_size
        end = start + page_size
        page_items = items[start:end]

        extra_headers: dict[str, str] = {}
        if self._malicious_next_link is not None:
            extra_headers["link"] = f'<{self._malicious_next_link}>; rel="next"'
        elif end < len(items):
            next_url = f"{self.api_base_url}/user/installations?per_page=100&page={page + 1}"
            extra_headers["link"] = f'<{next_url}>; rel="next"'

        return self._json_resp_locked(
            200,
            {"total_count": len(items), "installations": page_items},
            extra_headers=extra_headers or None,
        )

    def _check_repo_access_locked(
        self,
        repo_id_str: str,
        auth_kind: str,
        principal: Any,
        *,
        require_contents: bool,
    ) -> HTTPResponse | None:
        if repo_id_str != str(self._binding.repo_id) or self._repo_deleted:
            return self._json_resp_locked(404, {"message": "Not Found"})
        if self._installation_deleted or self._installation_suspended:
            return self._json_resp_locked(403, {"message": "Installation unavailable"})
        if self._binding.repo_id not in self._installation_repos:
            return self._json_resp_locked(404, {"message": "Repository removed from installation"})

        if auth_kind == "installation":
            inst_tok: _MintedInstallationToken = principal
            if self._binding.repo_id not in inst_tok.repo_ids:
                return self._json_resp_locked(404, {"message": "Not Found"})
            if require_contents and inst_tok.permissions.get("contents") not in ("read", "write"):
                return self._json_resp_locked(403, {"message": "Contents permission required"})
            return None

        if auth_kind == "user":
            user: _FixtureUser = principal
            if user.suspended or not user.in_installation or not user.pull:
                return self._json_resp_locked(404, {"message": "Not Found"})
            if require_contents and user.contents_permission not in ("read", "write"):
                return self._json_resp_locked(403, {"message": "Contents permission required"})
            return None

        return self._json_resp_locked(403, {"message": "Unsupported token"})

    def _handle_repository_routes_locked(
        self, rest: str, auth_kind: str, principal: Any
    ) -> HTTPResponse:
        parts = rest.split("/", 2)
        repo_id_str = parts[0]

        # GET /repositories/{repo_id}
        if len(parts) == 1:
            denied = self._check_repo_access_locked(
                repo_id_str, auth_kind, principal, require_contents=False
            )
            if denied is not None:
                return denied
            pull_perm = principal.pull if auth_kind == "user" else True
            return self._json_resp_locked(
                200,
                {
                    "id": self._binding.repo_id,
                    "name": self._repo_name,
                    "full_name": self.full_name,
                    "private": True,
                    "disabled": self._repo_disabled,
                    "owner": {"id": self._current_owner_id, "login": self._owner_login},
                    "permissions": {"pull": pull_perm, "push": False, "admin": False},
                },
            )

        if len(parts) < 3:
            return self._json_resp_locked(404, {"message": "Not Found"})

        subresource, subvalue = parts[1], parts[2]
        denied = self._check_repo_access_locked(
            repo_id_str, auth_kind, principal, require_contents=True
        )
        if denied is not None:
            return denied

        if (
            self._origin_dir is not None
            and self._follow_origin
            and not self._branch_deleted_override
        ):
            self._sync_head_from_origin_locked()

        # GET /repositories/{repo_id}/branches/{branch}
        if subresource == "branches":
            req_branch = urllib.parse.unquote(subvalue)
            if (
                req_branch != self._binding.branch
                or self._branch_deleted
                or self._branch_deleted_override
                or self._head is None
            ):
                return self._json_resp_locked(404, {"message": "Branch not found"})
            return self._json_resp_locked(
                200,
                {"name": self._binding.branch, "commit": {"sha": self._head}},
            )

        # GET /repositories/{repo_id}/commits/{sha}
        if subresource == "commits":
            if not self._commit_exists_locked(subvalue):
                return self._json_resp_locked(404, {"message": "Commit not found"})
            return self._json_resp_locked(200, {"sha": subvalue})

        # GET /repositories/{repo_id}/compare/{base}...{head}
        if subresource == "compare" and "..." in subvalue:
            base_sha, head_sha = subvalue.split("...", 1)
            if not self._commit_exists_locked(base_sha) or not self._commit_exists_locked(head_sha):
                return self._json_resp_locked(404, {"message": "Not Found"})
            status, ahead_by, behind_by, merge_base = self._compare_commits_locked(base_sha, head_sha)
            return self._json_resp_locked(
                200,
                {
                    "status": status,
                    "ahead_by": ahead_by,
                    "behind_by": behind_by,
                    "base_commit": {"sha": base_sha},
                    "merge_base_commit": {"sha": merge_base},
                },
            )

        return self._json_resp_locked(404, {"message": "Not Found"})

    def _commit_exists_locked(self, sha: str) -> bool:
        if not HEX40_RE.fullmatch(sha):
            return False
        if self._origin_dir is not None:
            with tempfile.TemporaryDirectory(prefix="rzm-fix-cat-") as home:
                proc = subprocess.run(
                    [self._git_bin, "--git-dir", str(self._origin_dir), "cat-file", "-t", sha],
                    env=_clean_git_env(home),
                    capture_output=True,
                    text=True,
                    check=False,
                )
                if proc.returncode == 0 and proc.stdout.strip() == "commit":
                    return True
        return sha in self._known_commits

    def _compare_commits_locked(self, base_sha: str, head_sha: str) -> tuple[str, int, int, str]:
        if base_sha == head_sha:
            return "identical", 0, 0, base_sha

        if self._origin_dir is not None:
            with tempfile.TemporaryDirectory(prefix="rzm-fix-cmp-") as home:
                env = _clean_git_env(home)
                mb_proc = subprocess.run(
                    [
                        self._git_bin,
                        "--git-dir",
                        str(self._origin_dir),
                        "merge-base",
                        base_sha,
                        head_sha,
                    ],
                    env=env,
                    capture_output=True,
                    text=True,
                    check=False,
                )
                if mb_proc.returncode == 0:
                    merge_base = mb_proc.stdout.strip()
                    if merge_base == base_sha:
                        cnt = subprocess.check_output(
                            [
                                self._git_bin,
                                "--git-dir",
                                str(self._origin_dir),
                                "rev-list",
                                "--count",
                                f"{base_sha}..{head_sha}",
                            ],
                            env=env,
                            text=True,
                        ).strip()
                        return "ahead", int(cnt), 0, merge_base
                    if merge_base == head_sha:
                        cnt = subprocess.check_output(
                            [
                                self._git_bin,
                                "--git-dir",
                                str(self._origin_dir),
                                "rev-list",
                                "--count",
                                f"{head_sha}..{base_sha}",
                            ],
                            env=env,
                            text=True,
                        ).strip()
                        return "behind", 0, int(cnt), merge_base
                    return "diverged", 1, 1, merge_base
                return "diverged", 1, 1, base_sha

        # Pure in-memory lineage graph check.
        if base_sha in self._lineage and head_sha in self._lineage:
            bi = self._lineage.index(base_sha)
            hi = self._lineage.index(head_sha)
            if bi < hi:
                return "ahead", hi - bi, 0, base_sha
            if bi > hi:
                return "behind", 0, bi - hi, head_sha
            return "identical", 0, 0, base_sha
        return "diverged", 1, 1, head_sha

    # --- Authenticated Git Smart HTTP handler backed by disposable bare origin ---

    def _dispatch_git_http(
        self,
        method: str,
        raw_target: str,
        headers: Mapping[str, str],
        body: bytes,
    ) -> HTTPResponse:
        parsed = urllib.parse.urlsplit(raw_target)
        path = parsed.path
        expected_prefix = f"/git/{self.full_name}.git/"
        if not path.startswith(expected_prefix):
            return HTTPResponse(status=404, headers={"content-type": "text/plain"}, body=b"not found")

        with self._lock:
            origin_dir = self._origin_dir
            if origin_dir is None or self._repo_deleted or self._repo_disabled:
                return HTTPResponse(status=404, headers={"content-type": "text/plain"}, body=b"not found")
            if self._installation_deleted or self._installation_suspended:
                return HTTPResponse(status=403, headers={"content-type": "text/plain"}, body=b"forbidden")
            if self._binding.repo_id not in self._installation_repos:
                return HTTPResponse(status=404, headers={"content-type": "text/plain"}, body=b"not found")
            if self._current_owner_id != self._binding.owner_id:
                return HTTPResponse(status=404, headers={"content-type": "text/plain"}, body=b"not found")

            # Require HTTP Basic auth with a minted scoped installation token.
            auth_ok = self._verify_git_basic_auth_locked(headers.get("authorization", ""))
            if not auth_ok:
                self._request_log.append((method, path, "git_unauth", 401))
                return HTTPResponse(
                    status=401,
                    headers={
                        "content-type": "text/plain",
                        "www-authenticate": 'Basic realm="GitHub"',
                    },
                    body=b"authentication required",
                )

        subpath = path[len(expected_prefix) :]
        git_protocol = headers.get("git-protocol", "").strip()

        with tempfile.TemporaryDirectory(prefix="rzm-git-srv-") as home:
            env = _clean_git_env(home)
            if git_protocol == "version=2":
                env["GIT_PROTOCOL"] = "version=2"

            if method == "GET" and subpath == "info/refs":
                qs = urllib.parse.parse_qs(parsed.query)
                if qs.get("service") != ["git-upload-pack"]:
                    return HTTPResponse(status=403, headers={"content-type": "text/plain"}, body=b"forbidden")
                proc = subprocess.run(
                    [self._git_bin, "upload-pack", "--stateless-rpc", "--advertise-refs", str(origin_dir)],
                    env=env,
                    capture_output=True,
                    check=False,
                )
                if proc.returncode != 0:
                    return HTTPResponse(status=500, headers={"content-type": "text/plain"}, body=b"git error")
                payload = _pkt_line(b"# service=git-upload-pack\n") + b"0000" + proc.stdout
                with self._lock:
                    self._request_log.append((method, path, "git_installation", 200))
                return HTTPResponse(
                    status=200,
                    headers={"content-type": "application/x-git-upload-pack-advertisement"},
                    body=payload,
                )

            if method == "POST" and subpath == "git-upload-pack":
                req_body = body
                if headers.get("content-encoding", "").lower() == "gzip":
                    req_body = gzip.decompress(req_body)
                proc = subprocess.run(
                    [self._git_bin, "upload-pack", "--stateless-rpc", str(origin_dir)],
                    input=req_body,
                    env=env,
                    capture_output=True,
                    check=False,
                )
                if proc.returncode != 0:
                    return HTTPResponse(status=500, headers={"content-type": "text/plain"}, body=b"git error")
                with self._lock:
                    self._request_log.append((method, path, "git_installation", 200))
                return HTTPResponse(
                    status=200,
                    headers={"content-type": "application/x-git-upload-pack-result"},
                    body=proc.stdout,
                )

        return HTTPResponse(status=404, headers={"content-type": "text/plain"}, body=b"not found")

    def _verify_git_basic_auth_locked(self, auth_header: str) -> bool:
        if not auth_header.startswith("Basic "):
            return False
        try:
            decoded = base64.b64decode(auth_header[6:].strip().encode("ascii")).decode("utf-8")
        except ValueError:
            return False
        if ":" not in decoded:
            return False
        username, password = decoded.split(":", 1)
        if username != "x-access-token":
            return False
        inst_tok = self._inst_tokens.get(password)
        if inst_tok is None or inst_tok.revoked or self._clock() >= inst_tok.expires_at:
            return False
        if self._binding.repo_id not in inst_tok.repo_ids:
            return False
        return inst_tok.permissions.get("contents") == "read"
