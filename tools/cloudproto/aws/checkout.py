"""Hardened service-owned Git working tree and incremental Markdown projection.

Implements the Git and projection boundary for SPEC-0150 batch 4:
- Persistent real Git working tree (`checkout.tree`) on durable private storage.
- Strict preflight validation before any checkout, merge, or projection.
- Exclusive sole-writer locking and conservative clean-only fast-forward updates
  via `git merge --ff-only --no-overwrite-ignore` with hooks/filters/helpers off.
- Independent incremental projection of verified pinned regular `.md` blobs into
  `projection/notes/` with persisted stable random 16-byte IDs outside projection.
- Live working tree observation, background watching, and non-destructive recovery.
"""

from __future__ import annotations

import difflib
import fcntl
import hashlib
import json
import os
import secrets
import shutil
import stat
import subprocess
import threading
import time
from collections.abc import Callable, Iterable, Iterator, Sequence
from contextlib import contextmanager
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path
from typing import Literal

from checkout_validate import (
    DEFAULT_MAX_BLOB_BYTES,
    DEFAULT_MAX_NOTE_BYTES,
    DEFAULT_MAX_NOTE_COUNT,
    DEFAULT_MAX_PATH_BYTES,
    DEFAULT_MAX_PATH_DEPTH,
    DEFAULT_MAX_TREE_BYTES,
    DEFAULT_MAX_TREE_ENTRIES,
    CheckoutError,
    CheckoutLockedError,
    TreeEntry,
    TreeLimits,
    UnsafeConfigError,
    UnsafeTreeError,
    atomic_write_bytes,
    ensure_safe_subdir,
    is_valid_sha256_hex,
    paths_overlap,
    read_file_nofollow,
    sha256_file_nofollow,
    validate_branch_name,
    validate_commit_oid,
    validate_local_dir_arg,
    validate_local_git_config,
    validate_published_manifest,
    validate_tree_entries,
    walk_tree_entries,
)

__all__ = [
    "Checkout",
    "CheckoutError",
    "CheckoutLockedError",
    "CheckoutObservation",
    "DEFAULT_MAX_BLOB_BYTES",
    "DEFAULT_MAX_NOTE_BYTES",
    "DEFAULT_MAX_NOTE_COUNT",
    "DEFAULT_MAX_PATH_BYTES",
    "DEFAULT_MAX_PATH_DEPTH",
    "DEFAULT_MAX_TREE_BYTES",
    "DEFAULT_MAX_TREE_ENTRIES",
    "SyncResult",
    "TreeEntry",
    "TreeLimits",
    "UnsafeConfigError",
    "UnsafeTreeError",
]

StatusLiteral = Literal["clean", "dirty", "diverged"]

_GIT_TIMEOUT_SECONDS = 60.0
_BLOB_BATCH_MAX_OIDS = 512
_BLOB_BATCH_MAX_BYTES = 16 * 1024 * 1024
_SIMILARITY_RENAME_MIN_PCT = 70
_SIMILARITY_AMBIGUOUS_FLOOR = 0.50
_SIMILARITY_AMBIGUOUS_MARGIN = 0.15
_SIMILARITY_MAX_UNMATCHED = 64
_HISTORY_LOG_LIMIT = 128
_HISTORY_CANDIDATES_PER_PATH = 16

_GIT_STATE_FILES = (
    "MERGE_HEAD",
    "REBASE_HEAD",
    "CHERRY_PICK_HEAD",
    "REVERT_HEAD",
    "BISECT_LOG",
    "AUTO_MERGE",
    "SQUASH_MSG",
    "rebase-merge",
    "rebase-apply",
    "index.lock",
)

_THREAD_LOCKS_GUARD = threading.Lock()
_THREAD_LOCKS: dict[Path, threading.Lock] = {}


def _get_thread_lock(lock_path: Path) -> threading.Lock:
    resolved = lock_path.resolve()
    with _THREAD_LOCKS_GUARD:
        lock = _THREAD_LOCKS.get(resolved)
        if lock is None:
            lock = threading.Lock()
            _THREAD_LOCKS[resolved] = lock
        return lock


def _resolve_git_bin(git_bin: Path | str | None, *, forbidden_roots: Sequence[Path]) -> Path:
    if git_bin is not None:
        raw = os.fspath(git_bin)
        if not raw or "\x00" in raw or raw.startswith("-"):
            raise UnsafeConfigError(f"invalid git_bin path: {raw!r}")
        candidate = Path(raw)
        if not candidate.is_absolute():
            raise UnsafeConfigError(f"git_bin must be absolute: {raw!r}")
    else:
        found = shutil.which("git", path="/usr/bin:/usr/local/bin:/opt/homebrew/bin:/bin")
        if not found:
            raise UnsafeConfigError("trusted git binary not found in standard system paths")
        candidate = Path(found)
    resolved = candidate.resolve()
    if not resolved.is_file() or not os.access(resolved, os.X_OK):
        raise UnsafeConfigError(f"git binary is not an executable file: {resolved}")
    for root in forbidden_roots:
        if paths_overlap(resolved, root):
            raise UnsafeConfigError(f"git binary must not reside inside managed paths: {resolved}")
    return resolved


def _resolve_false_bin() -> str:
    return shutil.which("false", path="/usr/bin:/bin") or "/usr/bin/false"


def _mkdir_private(path: Path) -> Path:
    path.mkdir(parents=True, exist_ok=True, mode=0o700)
    st = os.lstat(path)
    if stat.S_ISLNK(st.st_mode) or not stat.S_ISDIR(st.st_mode):
        raise UnsafeConfigError(f"expected real directory at {path}")
    os.chmod(path, 0o700)
    return path


def _remove_empty_dirs_under(base: Path) -> None:
    """Remove empty directories strictly beneath base without following symlinks."""
    for root, dirs, files in os.walk(base, topdown=False, followlinks=False):
        cur = Path(root)
        if cur == base:
            continue
        try:
            with os.scandir(cur) as it:
                if next(it, None) is None:
                    os.rmdir(cur)
        except OSError:
            pass


def _text_similarity(a: bytes, b: bytes) -> float:
    """Compute a conservative byte/line similarity ratio in [0.0, 1.0]."""
    if not a and not b:
        return 1.0
    if not a or not b:
        return 0.0
    if a == b:
        return 1.0
    lines_a = a.splitlines(keepends=True)
    lines_b = b.splitlines(keepends=True)
    matcher = difflib.SequenceMatcher(None, lines_a, lines_b, autojunk=False)
    if matcher.quick_ratio() < _SIMILARITY_AMBIGUOUS_FLOOR:
        return matcher.quick_ratio()
    return matcher.ratio()


@dataclass(frozen=True)
class CheckoutObservation:
    """Point-in-time read-only observation of the real Git working tree."""

    status: StatusLiteral
    head: str | None
    origin_head: str | None
    reasons: tuple[str, ...]
    changed_paths: tuple[str, ...]
    observed_at: float


@dataclass(frozen=True)
class SyncResult:
    """Result of attempting a clean fast-forward of the persistent working tree."""

    updated: bool
    status: StatusLiteral
    head: str | None
    target: str
    reason: str | None = None


class Checkout:
    """Service-owned hardened Git checkout and incremental Markdown projection.

    Args:
        root: Durable private directory owned by this checkout (holds `tree/`,
            persisted note-ID state, locks, and `retained/` recovery snapshots).
        origin: Service-owned LOCAL bare Git mirror populated separately.
        branch: Single configured branch name (e.g. `"main"`).
    """

    def __init__(
        self,
        root: Path | str,
        origin: Path | str,
        branch: str,
        *,
        limits: TreeLimits | None = None,
        git_bin: Path | str | None = None,
    ) -> None:
        self._branch = validate_branch_name(branch)
        self._limits = limits or TreeLimits()
        self._origin = validate_local_dir_arg(origin, name="origin", must_exist=True)
        self._root = validate_local_dir_arg(root, name="root", must_exist=False)
        if paths_overlap(self._root, self._origin):
            raise UnsafeConfigError("root and origin must not overlap")

        self._git_bin = _resolve_git_bin(
            git_bin, forbidden_roots=(self._root, self._origin)
        )
        self._false_bin = _resolve_false_bin()

        _mkdir_private(self._root)
        self._env_dir = _mkdir_private(self._root / ".env")
        self._env_home = _mkdir_private(self._env_dir / "home")
        self._env_xdg = _mkdir_private(self._env_dir / "xdg")
        self._env_tmp = _mkdir_private(self._env_dir / "tmp")
        self._empty_hooks = _mkdir_private(self._env_dir / "hooks")
        self._state_dir = _mkdir_private(self._root / "state")
        self._retained_dir = _mkdir_private(self._root / "retained")

        self._tree = self._root / "tree"
        self._lock_path = self._root / ".checkout.lock"
        self._projection_lock_path = self._state_dir / "projection.lock"
        self._note_ids_path = self._state_dir / "note_ids.json"
        self._baseline_path = self._state_dir / "clean_baseline.json"

        # Optional test hook invoked immediately before `git merge --ff-only`.
        self._before_merge_hook: Callable[[], None] | None = None

        self._watch_lock = threading.Lock()
        self._obs_cond = threading.Condition(self._watch_lock)
        self._watch_stop = threading.Event()
        self._watch_thread: threading.Thread | None = None
        self._watch_callbacks: list[Callable[[CheckoutObservation], None]] = []
        self._last_observation: CheckoutObservation | None = None
        self._audited_config_sha: dict[Path, str] = {}
        self._head_tree_cache: dict[str, dict[str, tuple[str, str, int]]] = {}

        self._verify_origin_bare()
        self._ensure_working_tree()

    @property
    def root(self) -> Path:
        return self._root

    @property
    def origin(self) -> Path:
        return self._origin

    @property
    def branch(self) -> str:
        return self._branch

    @property
    def tree(self) -> Path:
        return self._tree

    @property
    def lock_path(self) -> Path:
        return self._lock_path

    @property
    def limits(self) -> TreeLimits:
        return self._limits

    @property
    def status(self) -> StatusLiteral:
        """Live read-only status of the working tree: 'clean', 'dirty', or 'diverged'."""
        return self.observe().status

    @property
    def head(self) -> str | None:
        """Current commit SHA of checkout.tree HEAD, or None if unborn."""
        return self._resolve_tree_head()

    @property
    def origin_head(self) -> str | None:
        """Current commit SHA of refs/heads/<branch> in origin, or None if absent."""
        return self._resolve_origin_branch_tip()

    @property
    def retained_trees(self) -> list[Path]:
        """Previously retained working trees created by recover(), sorted oldest first."""
        if not self._retained_dir.is_dir():
            return []
        return sorted(
            p for p in self._retained_dir.iterdir() if p.is_dir() and not p.is_symlink()
        )

    @property
    def last_observation(self) -> CheckoutObservation | None:
        with self._watch_lock:
            return self._last_observation

    @contextmanager
    def writer_lock(
        self,
        *,
        blocking: bool = False,
        timeout: float | None = None,
    ) -> Iterator[None]:
        """Acquire exclusive sole-writer ownership for in-place checkout mutations.

        All supported writers touching `checkout.tree` must take this lock.
        Raises CheckoutLockedError if exclusive ownership cannot be established.
        """
        with self._acquire_file_lock(
            self._lock_path, blocking=blocking, timeout=timeout
        ):
            yield

    @contextmanager
    def _acquire_file_lock(
        self,
        lock_path: Path,
        *,
        blocking: bool,
        timeout: float | None,
    ) -> Iterator[None]:
        tlock = _get_thread_lock(lock_path)
        deadline = None if timeout is None else time.monotonic() + max(0.0, timeout)

        if blocking:
            if deadline is None:
                acquired_thread = tlock.acquire(blocking=True)
            else:
                remaining = max(0.0, deadline - time.monotonic())
                acquired_thread = tlock.acquire(blocking=True, timeout=remaining)
        else:
            acquired_thread = tlock.acquire(blocking=False)

        if not acquired_thread:
            raise CheckoutLockedError(f"exclusive lock busy: {lock_path}")

        fd = -1
        try:
            flags = os.O_RDWR | os.O_CREAT | getattr(os, "O_NOFOLLOW", 0)
            fd = os.open(lock_path, flags, 0o600)
            os.chmod(lock_path, 0o600)
            while True:
                try:
                    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except BlockingIOError:
                    if not blocking:
                        raise CheckoutLockedError(f"exclusive lock busy: {lock_path}") from None
                    if deadline is not None and time.monotonic() >= deadline:
                        raise CheckoutLockedError(f"exclusive lock timed out: {lock_path}") from None
                    time.sleep(0.005)
            try:
                yield
            finally:
                try:
                    fcntl.flock(fd, fcntl.LOCK_UN)
                except OSError:
                    pass
        finally:
            if fd >= 0:
                os.close(fd)
            tlock.release()

    def _hardened_config_args(self) -> list[str]:
        return [
            "-c",
            f"core.hooksPath={self._empty_hooks}",
            "-c",
            "core.symlinks=false",
            "-c",
            "core.fsmonitor=false",
            "-c",
            "core.untrackedCache=false",
            "-c",
            "core.autocrlf=false",
            "-c",
            "core.quotePath=false",
            "-c",
            "core.attributesFile=/dev/null",
            "-c",
            "core.excludesFile=/dev/null",
            "-c",
            f"core.sshCommand={self._false_bin}",
            "-c",
            f"core.askPass={self._false_bin}",
            "-c",
            f"core.editor={self._false_bin}",
            "-c",
            "core.pager=cat",
            "-c",
            "credential.helper=",
            "-c",
            "protocol.allow=never",
            "-c",
            "protocol.file.allow=always",
            "-c",
            "submodule.recurse=false",
            "-c",
            "fetch.recurseSubmodules=false",
            "-c",
            "transfer.fsckObjects=true",
            "-c",
            "fetch.fsckObjects=true",
            "-c",
            "receive.fsckObjects=true",
            "-c",
            "gc.auto=0",
            "-c",
            "maintenance.auto=false",
            "-c",
            "diff.external=",
            "-c",
            "filter.lfs.process=",
            "-c",
            "filter.lfs.clean=",
            "-c",
            "filter.lfs.smudge=",
            "-c",
            "filter.lfs.required=false",
        ]

    def _git_env(
        self,
        *,
        read_only: bool = False,
        alternates: Path | None = None,
    ) -> dict[str, str]:
        env = {
            "PATH": "/usr/bin:/bin",
            "HOME": str(self._env_home),
            "XDG_CONFIG_HOME": str(self._env_xdg),
            "TMPDIR": str(self._env_tmp),
            "LANG": "C",
            "LC_ALL": "C",
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": "/dev/null",
            "GIT_CONFIG_SYSTEM": "/dev/null",
            "GIT_ATTR_NOSYSTEM": "1",
            "GIT_TERMINAL_PROMPT": "0",
            "GIT_ASKPASS": self._false_bin,
            "GIT_SSH_COMMAND": self._false_bin,
            "GIT_EDITOR": self._false_bin,
            "GIT_PAGER": "cat",
            "GIT_ALLOW_PROTOCOL": "file",
        }
        if read_only:
            env["GIT_OPTIONAL_LOCKS"] = "0"
        if alternates is not None:
            alt_str = str(alternates)
            if ":" in alt_str or '"' in alt_str:
                escaped = alt_str.replace("\\", "\\\\").replace('"', '\\"')
                alt_str = f'"{escaped}"'
            env["GIT_ALTERNATE_OBJECT_DIRECTORIES"] = alt_str
        return env

    def _ensure_empty_hooks_dir(self) -> None:
        st = os.lstat(self._empty_hooks)
        if stat.S_ISLNK(st.st_mode) or not stat.S_ISDIR(st.st_mode):
            raise UnsafeConfigError(f"empty hooks directory compromised: {self._empty_hooks}")
        with os.scandir(self._empty_hooks) as it:
            if next(it, None) is not None:
                raise UnsafeConfigError(f"empty hooks directory is not empty: {self._empty_hooks}")

    def _run_git(
        self,
        args: Sequence[str],
        *,
        repo_dir: Path | None = None,
        git_dir: Path | None = None,
        read_only: bool = False,
        alternates: Path | None = None,
        input_bytes: bytes | None = None,
        check: bool = True,
    ) -> subprocess.CompletedProcess[bytes]:
        self._ensure_empty_hooks_dir()
        cmd = [str(self._git_bin), *self._hardened_config_args()]
        if repo_dir is not None:
            cmd.extend(["-C", str(repo_dir)])
        if git_dir is not None:
            cmd.append(f"--git-dir={git_dir}")
        cmd.extend(args)

        proc = subprocess.run(
            cmd,
            input=input_bytes,
            stdin=None if input_bytes is not None else subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=self._git_env(read_only=read_only, alternates=alternates),
            timeout=_GIT_TIMEOUT_SECONDS,
            check=False,
        )
        if check and proc.returncode != 0:
            stderr = proc.stderr.decode("utf-8", errors="replace").strip()
            raise CheckoutError(
                f"git {' '.join(args)} failed (exit {proc.returncode}): {stderr}"
            )
        return proc

    def _verify_origin_bare(self) -> None:
        proc = self._run_git(
            ["rev-parse", "--is-bare-repository"],
            git_dir=self._origin,
            read_only=True,
            check=False,
        )
        if proc.returncode != 0 or proc.stdout.strip() != b"true":
            raise UnsafeConfigError(
                f"origin must be a local bare Git repository: {self._origin}"
            )

    def _audit_tree_config(self, tree_dir: Path, *, force: bool = False) -> None:
        git_subdir = tree_dir / ".git"
        try:
            st = os.lstat(git_subdir)
        except FileNotFoundError as exc:
            raise UnsafeConfigError(f"working tree missing .git directory: {tree_dir}") from exc
        if stat.S_ISLNK(st.st_mode) or not stat.S_ISDIR(st.st_mode):
            raise UnsafeConfigError(f"working tree .git must be a real directory: {git_subdir}")
        cfg_file = git_subdir / "config"
        if cfg_file.is_symlink():
            raise UnsafeConfigError(f"working tree .git/config must not be a symlink: {cfg_file}")
        cfg_sha, _ = sha256_file_nofollow(cfg_file)
        if not force and self._audited_config_sha.get(tree_dir) == cfg_sha:
            return
        proc = self._run_git(
            ["config", "--local", "--no-includes", "--list", "-z"],
            repo_dir=tree_dir,
            read_only=True,
        )
        validate_local_git_config(
            proc.stdout,
            expected_origin=self._origin,
            expected_hooks_dir=self._empty_hooks,
        )
        self._audited_config_sha[tree_dir] = cfg_sha

    @staticmethod
    def _escape_git_config_value(value: str) -> str:
        return value.replace("\\", "\\\\").replace('"', '\\"')

    def _configure_hardened_repo(self, tree_dir: Path) -> None:
        cfg_path = tree_dir / ".git" / "config"
        existing = cfg_path.read_text(encoding="utf-8")
        hooks_escaped = self._escape_git_config_value(str(self._empty_hooks))
        origin_escaped = self._escape_git_config_value(str(self._origin))
        branch_escaped = self._escape_git_config_value(self._branch)
        hardened_block = (
            "\n"
            "[core]\n"
            f'\thooksPath = "{hooks_escaped}"\n'
            "\tsymlinks = false\n"
            "\tfsmonitor = false\n"
            "\tuntrackedCache = false\n"
            "\tautocrlf = false\n"
            "\tquotePath = false\n"
            "\tattributesFile = /dev/null\n"
            "\texcludesFile = /dev/null\n"
            "[credential]\n"
            "\thelper =\n"
            "[protocol]\n"
            "\tallow = never\n"
            '[protocol "file"]\n'
            "\tallow = always\n"
            "[submodule]\n"
            "\trecurse = false\n"
            "[fetch]\n"
            "\trecurseSubmodules = false\n"
            "\tfsckObjects = true\n"
            "[transfer]\n"
            "\tfsckObjects = true\n"
            "[gc]\n"
            "\tauto = 0\n"
            "[maintenance]\n"
            "\tauto = false\n"
            '[remote "origin"]\n'
            f'\turl = "{origin_escaped}"\n'
            f'\tfetch = +refs/heads/{branch_escaped}:refs/remotes/origin/{branch_escaped}\n'
        )
        atomic_write_bytes(cfg_path, (existing + hardened_block).encode("utf-8"), mode=0o600)

    def _resolve_origin_branch_tip(self) -> str | None:
        ref = f"refs/heads/{self._branch}"
        proc = self._run_git(
            ["rev-parse", "--verify", "--quiet", f"{ref}^{{commit}}"],
            git_dir=self._origin,
            read_only=True,
            check=False,
        )
        if proc.returncode != 0:
            return None
        return validate_commit_oid(proc.stdout.decode("ascii").strip())

    def _resolve_tree_head(self, tree_dir: Path | None = None) -> str | None:
        target_dir = self._tree if tree_dir is None else tree_dir
        proc = self._run_git(
            ["rev-parse", "--verify", "--quiet", "HEAD^{commit}"],
            repo_dir=target_dir,
            read_only=True,
            check=False,
        )
        if proc.returncode != 0:
            return None
        return validate_commit_oid(proc.stdout.decode("ascii").strip())

    def _verify_commit_in_origin(self, commit: str) -> str:
        oid = validate_commit_oid(commit)
        proc = self._run_git(
            ["cat-file", "-t", oid],
            git_dir=self._origin,
            read_only=True,
            check=False,
        )
        if proc.returncode != 0 or proc.stdout.strip() != b"commit":
            raise UnsafeTreeError(f"commit not found in local bare origin: {oid}")
        return oid

    def preflight(self, commit: str) -> list[TreeEntry]:
        """Validate a pinned commit in `origin` and its entire tree before any use."""
        oid = self._verify_commit_in_origin(commit)
        proc = self._run_git(
            ["ls-tree", "-r", "-l", "-z", oid],
            git_dir=self._origin,
            read_only=True,
        )
        return validate_tree_entries(proc.stdout, self._limits)

    def _build_fresh_tree_in_staging(self, target_commit: str | None) -> tuple[Path, dict[str, str]]:
        """Initialize and check out a verified fresh working tree in a private staging dir."""
        entries: list[TreeEntry] = []
        if target_commit is not None:
            entries = self.preflight(target_commit)

        staging = self._root / f".staging-tree-{secrets.token_hex(6)}"
        _mkdir_private(staging)
        try:
            self._run_git(["init", "-q", "-b", self._branch, str(staging)])
            self._configure_hardened_repo(staging)
            self._audit_tree_config(staging)

            baseline: dict[str, str] = {}
            if target_commit is not None:
                self._run_git(
                    [
                        "fetch",
                        "--no-tags",
                        "--no-recurse-submodules",
                        "origin",
                        target_commit,
                    ],
                    repo_dir=staging,
                )
                self._run_git(
                    ["merge", "--ff-only", "--no-overwrite-ignore", target_commit],
                    repo_dir=staging,
                )
                actual_head = self._resolve_tree_head(staging)
                if actual_head != target_commit:
                    raise CheckoutError(
                        f"fresh checkout HEAD {actual_head!r} != expected {target_commit!r}"
                    )
                for entry in entries:
                    sha, _ = sha256_file_nofollow(
                        staging / entry.path, max_bytes=self._limits.max_blob_bytes * 2
                    )
                    baseline[entry.path] = sha
            return staging, baseline
        except BaseException:
            shutil.rmtree(staging, ignore_errors=True)
            raise

    def _ensure_working_tree(self) -> None:
        if self._tree.is_symlink():
            raise UnsafeConfigError(f"checkout.tree must not be a symlink: {self._tree}")
        if self._tree.exists():
            if not self._tree.is_dir():
                raise UnsafeConfigError(f"checkout.tree must be a directory: {self._tree}")
            self._audit_tree_config(self._tree)
            return

        with self.writer_lock(blocking=True, timeout=10.0):
            if self._tree.exists():
                self._audit_tree_config(self._tree)
                return
            origin_tip = self._resolve_origin_branch_tip()
            staging, baseline = self._build_fresh_tree_in_staging(origin_tip)
            try:
                self._save_clean_baseline(origin_tip, baseline)
                os.rename(staging, self._tree)
            except BaseException:
                shutil.rmtree(staging, ignore_errors=True)
                raise

    def _has_gitattributes(self, tracked_paths: Iterable[str]) -> bool:
        """Return True if root/nested .gitattributes or non-empty .git/info/attributes exists."""
        if any(p == ".gitattributes" or p.endswith("/.gitattributes") for p in tracked_paths):
            return True
        info_attr = self._tree / ".git" / "info" / "attributes"
        try:
            st = os.lstat(info_attr)
        except FileNotFoundError:
            return False
        if stat.S_ISLNK(st.st_mode) or not stat.S_ISREG(st.st_mode):
            raise UnsafeConfigError(f"unsafe .git/info/attributes: {info_attr}")
        return st.st_size > 0

    def _load_clean_baseline(self) -> tuple[str | None, dict[str, str]] | None:
        try:
            raw = read_file_nofollow(self._baseline_path)
        except FileNotFoundError:
            return None
        except UnsafeConfigError:
            raise
        except OSError as exc:
            raise UnsafeConfigError(f"corrupt clean baseline state: {exc}") from exc
        try:
            payload = json.loads(raw.decode("utf-8"))
        except ValueError as exc:
            raise UnsafeConfigError(f"corrupt clean baseline state: {exc}") from exc
        if not isinstance(payload, dict) or payload.get("version") != 1:
            return None
        head = payload.get("head")
        files = payload.get("files")
        if head is not None:
            if not isinstance(head, str):
                return None
            try:
                head = validate_commit_oid(head)
            except ValueError:
                return None
        if not isinstance(files, dict):
            return None
        parsed: dict[str, str] = {}
        for k, v in files.items():
            if not isinstance(k, str) or not is_valid_sha256_hex(v):
                return None
            parsed[k] = v
        return head, parsed

    def _save_clean_baseline(self, head: str | None, files: dict[str, str]) -> None:
        payload = json.dumps(
            {"version": 1, "head": head, "files": files},
            sort_keys=True,
            separators=(",", ":"),
        ).encode("utf-8")
        atomic_write_bytes(self._baseline_path, payload, mode=0o600)

    def _read_blobs(
        self,
        oid_sizes: dict[str, int],
        *,
        git_dir: Path | None = None,
        repo_dir: Path | None = None,
    ) -> dict[str, bytes]:
        """Batch-read verified blob contents from a local repository via cat-file --batch."""
        if not oid_sizes:
            return {}
        results: dict[str, bytes] = {}
        batch_oids: list[str] = []
        batch_bytes = 0

        def _flush(oids: list[str]) -> None:
            if not oids:
                return
            stdin_data = ("\n".join(oids) + "\n").encode("ascii")
            proc = self._run_git(
                ["cat-file", "--batch"],
                git_dir=git_dir,
                repo_dir=repo_dir,
                read_only=True,
                input_bytes=stdin_data,
            )
            buf = memoryview(proc.stdout)
            pos = 0
            total_len = len(buf)
            for expected_oid in oids:
                nl = proc.stdout.find(b"\n", pos)
                if nl < 0:
                    raise UnsafeTreeError("truncated cat-file --batch header")
                header = bytes(buf[pos:nl]).decode("ascii", errors="strict")
                pos = nl + 1
                fields = header.split()
                if len(fields) != 3 or fields[0] != expected_oid or fields[1] != "blob":
                    raise UnsafeTreeError(f"unexpected cat-file --batch record: {header!r}")
                size = int(fields[2])
                expected_size = oid_sizes[expected_oid]
                if size != expected_size or size > self._limits.max_blob_bytes:
                    raise UnsafeTreeError(
                        f"blob size mismatch for {expected_oid}: {size} != {expected_size}"
                    )
                end = pos + size
                if end >= total_len or buf[end : end + 1] != b"\n":
                    raise UnsafeTreeError(f"truncated blob payload for {expected_oid}")
                results[expected_oid] = bytes(buf[pos:end])
                pos = end + 1
            if pos != total_len:
                raise UnsafeTreeError("unexpected trailing bytes from cat-file --batch")

        for oid, size in oid_sizes.items():
            if batch_oids and (
                len(batch_oids) >= _BLOB_BATCH_MAX_OIDS
                or batch_bytes + size > _BLOB_BATCH_MAX_BYTES
            ):
                _flush(batch_oids)
                batch_oids = []
                batch_bytes = 0
            batch_oids.append(oid)
            batch_bytes += size
        _flush(batch_oids)
        return results

    def is_ancestor(self, old_sha: str, new_sha: str) -> bool:
        """Return True iff both SHAs are commits and old_sha is an ancestor of new_sha.

        Read-only across both `origin` and `checkout.tree` via alternate object lookup.
        Raises ValueError on malformed commit OIDs; returns False for unknown/non-commit OIDs.
        """
        old_oid = validate_commit_oid(old_sha)
        new_oid = validate_commit_oid(new_sha)

        origin_objects = self._origin / "objects"
        use_tree = self._tree.is_dir() and (self._tree / ".git").is_dir()

        if use_tree:
            proc = self._run_git(
                ["merge-base", "--is-ancestor", old_oid, new_oid],
                repo_dir=self._tree,
                read_only=True,
                alternates=origin_objects,
                check=False,
            )
        else:
            proc = self._run_git(
                ["merge-base", "--is-ancestor", old_oid, new_oid],
                git_dir=self._origin,
                read_only=True,
                check=False,
            )
        if proc.returncode == 0:
            return True
        if proc.returncode in (1, 128):
            return False
        stderr = proc.stderr.decode("utf-8", errors="replace").strip()
        raise CheckoutError(f"git merge-base --is-ancestor failed: {stderr}")

    def _parse_porcelain_v2(
        self,
        raw: bytes,
    ) -> tuple[list[str], set[str], str | None]:
        reasons: list[str] = []
        paths: set[str] = set()
        branch_oid: str | None = None
        if not raw:
            return reasons, paths, branch_oid

        tokens = raw.split(b"\x00")
        if tokens and tokens[-1] == b"":
            tokens.pop()
        idx = 0
        while idx < len(tokens):
            rec = tokens[idx].decode("utf-8", errors="replace")
            idx += 1
            if not rec:
                continue
            tag = rec[0]
            if tag == "#":
                if rec.startswith("# branch.oid "):
                    oid_val = rec[len("# branch.oid ") :].strip()
                    if oid_val != "(initial)":
                        branch_oid = validate_commit_oid(oid_val)
                continue
            if tag == "1":
                fields = rec.split(" ", 8)
                xy = fields[1] if len(fields) > 1 else "??"
                path = fields[8] if len(fields) > 8 else ""
                if xy[0] != ".":
                    reasons.append("staged")
                if len(xy) > 1 and xy[1] != ".":
                    reasons.append("unstaged")
                if path:
                    paths.add(path)
            elif tag == "2":
                fields = rec.split(" ", 9)
                xy = fields[1] if len(fields) > 1 else "??"
                path = fields[9] if len(fields) > 9 else ""
                if xy[0] != ".":
                    reasons.append("staged")
                if len(xy) > 1 and xy[1] != ".":
                    reasons.append("unstaged")
                if path:
                    paths.add(path)
                if idx < len(tokens):
                    orig = tokens[idx].decode("utf-8", errors="replace")
                    idx += 1
                    if orig:
                        paths.add(orig)
            elif tag == "u":
                fields = rec.split(" ", 10)
                reasons.append("unmerged")
                if len(fields) > 10 and fields[10]:
                    paths.add(fields[10])
            elif tag == "?":
                reasons.append("untracked")
                paths.add(rec[2:])
            elif tag == "!":
                reasons.append("ignored")
                paths.add(rec[2:])
            else:
                reasons.append("unknown_status")
        return reasons, paths, branch_oid

    def _get_head_files(self, head_sha: str) -> dict[str, tuple[str, str, int]]:
        cached = self._head_tree_cache.get(head_sha)
        if cached is not None:
            return cached
        head_ls = self._run_git(
            ["ls-tree", "-r", "-l", "-z", head_sha],
            repo_dir=self._tree,
            read_only=True,
        )
        head_files: dict[str, tuple[str, str, int]] = {}
        for rec in head_ls.stdout.split(b"\x00"):
            if not rec:
                continue
            meta_b, sep, path_b = rec.partition(b"\t")
            if not sep:
                continue
            fields = meta_b.decode("ascii", errors="replace").split()
            if len(fields) != 4:
                continue
            mode, obj_type, oid, size_s = fields
            if obj_type != "blob":
                continue
            path = path_b.decode("utf-8", errors="replace")
            head_files[path] = (mode, oid, int(size_s))
        if len(self._head_tree_cache) >= 32:
            self._head_tree_cache.clear()
        self._head_tree_cache[head_sha] = head_files
        return head_files

    def _inspect_working_tree(
        self, *, force_audit: bool = False
    ) -> tuple[list[str], set[str], str | None, dict[str, tuple[str, str, int]]]:
        """Inspect working tree and index read-only.

        Returns (dirty_reasons, changed_paths, head_sha, head_tree_map).
        """
        if self._tree.is_symlink() or not self._tree.is_dir():
            raise UnsafeConfigError(f"checkout.tree is missing or unsafe: {self._tree}")
        self._audit_tree_config(self._tree, force=force_audit)

        reasons: list[str] = []
        changed_paths: set[str] = set()

        git_dir = self._tree / ".git"
        for marker in _GIT_STATE_FILES:
            if (git_dir / marker).exists() or (git_dir / marker).is_symlink():
                reasons.append(f"git_op:{marker}")

        head_file = git_dir / "HEAD"
        if head_file.is_symlink() or not head_file.is_file():
            raise UnsafeConfigError(f"working tree .git/HEAD missing or unsafe: {head_file}")
        head_text = head_file.read_text(encoding="utf-8", errors="replace").strip()
        expected_sym = f"ref: refs/heads/{self._branch}"
        if not head_text.startswith("ref: "):
            reasons.append("detached_head")
        elif head_text != expected_sym:
            reasons.append("wrong_branch")

        # 1. Porcelain v2 status including branch OID, all untracked, and all ignored files.
        st_proc = self._run_git(
            [
                "status",
                "--porcelain=v2",
                "--branch",
                "-z",
                "--untracked-files=all",
                "--ignored=matching",
            ],
            repo_dir=self._tree,
            read_only=True,
        )
        st_reasons, st_paths, head_sha = self._parse_porcelain_v2(st_proc.stdout)
        reasons.extend(st_reasons)
        changed_paths.update(st_paths)

        # 2. Combined index flags (assume-unchanged `h`, skip-worktree `S`/`s`, unmerged `M`)
        #    AND stage entries (mode, oid, stage) in a single git invocation.
        ls_proc = self._run_git(
            ["ls-files", "-v", "--stage", "-z"],
            repo_dir=self._tree,
            read_only=True,
        )
        index_entries: dict[str, tuple[str, str]] = {}
        for rec in ls_proc.stdout.split(b"\x00"):
            if not rec:
                continue
            meta_b, sep, path_b = rec.partition(b"\t")
            if not sep or len(meta_b) < 2 or meta_b[1:2] != b" ":
                reasons.append("index_malformed")
                continue
            flag = chr(meta_b[0])
            meta = meta_b[2:].decode("ascii", errors="replace").split()
            path = path_b.decode("utf-8", errors="replace")
            if flag == "h":
                reasons.append("index_flag:assume-unchanged")
                changed_paths.add(path)
            elif flag in ("S", "s"):
                reasons.append("index_flag:skip-worktree")
                changed_paths.add(path)
            elif flag == "M":
                reasons.append("unmerged")
                changed_paths.add(path)
            elif flag != "H":
                reasons.append(f"index_flag:{flag}")
                changed_paths.add(path)
            if len(meta) != 3:
                reasons.append("index_malformed")
                changed_paths.add(path)
                continue
            mode, oid, stage = meta
            if stage != "0":
                reasons.append("unmerged")
                changed_paths.add(path)
            else:
                index_entries[path] = (mode, oid)

        head_files: dict[str, tuple[str, str, int]] = {}
        if head_sha is not None:
            head_files = self._get_head_files(head_sha)
            head_modes_oids = {p: (m, o) for p, (m, o, _) in head_files.items()}
            if index_entries != head_modes_oids:
                reasons.append("staged")
                changed_paths.update(set(index_entries) ^ set(head_modes_oids))
                for p in set(index_entries) & set(head_modes_oids):
                    if index_entries[p] != head_modes_oids[p]:
                        changed_paths.add(p)
        elif index_entries:
            reasons.append("staged")
            changed_paths.update(index_entries)

        # 3. Direct symlink-safe walk of working tree (catches hidden files, APFS case renames,
        #    untracked empty dirs, planted symlinks, and unborn-branch ignored collisions).
        disk_files, disk_specials, disk_empty_dirs = walk_tree_entries(
            self._tree, skip_top=frozenset({".git"})
        )
        if disk_specials:
            reasons.append("symlink_or_special")
            changed_paths.update(disk_specials)
        extra_files = disk_files - set(head_files)
        if extra_files:
            reasons.append("working_tree_extra")
            changed_paths.update(extra_files)
        missing_files = set(head_files) - disk_files
        if missing_files:
            reasons.append("working_tree_missing")
            changed_paths.update(missing_files)
        if disk_empty_dirs:
            reasons.append("empty_untracked_dir")
            changed_paths.update(disk_empty_dirs)

        # 4. Raw byte verification against persisted clean checkout baseline (or Git blobs).
        #    Catches hidden same-size/same-mtime edits, assume-unchanged edits, and CRLF flips.
        baseline_info = self._load_clean_baseline()
        baseline_files: dict[str, str] | None = None
        if baseline_info is not None and baseline_info[0] == head_sha:
            baseline_files = baseline_info[1]
            if set(baseline_files) - set(head_files):
                reasons.append("baseline_mismatch")

        present_tracked = sorted(set(head_files) & disk_files)
        if present_tracked:
            if baseline_files is not None:
                for rel in present_tracked:
                    expected_sha = baseline_files.get(rel)
                    actual_sha, _ = sha256_file_nofollow(self._tree / rel)
                    if expected_sha is None or actual_sha != expected_sha:
                        reasons.append("hidden_edit")
                        changed_paths.add(rel)
            elif not self._has_gitattributes(head_files):
                oid_sizes = {head_files[rel][1]: head_files[rel][2] for rel in present_tracked}
                blobs = self._read_blobs(oid_sizes, repo_dir=self._tree)
                for rel in present_tracked:
                    expected_sha = hashlib.sha256(blobs[head_files[rel][1]]).hexdigest()
                    actual_sha, _ = sha256_file_nofollow(self._tree / rel)
                    if actual_sha != expected_sha:
                        reasons.append("hidden_edit")
                        changed_paths.add(rel)
            else:
                # Without a matching clean baseline, .gitattributes EOL transforms prevent
                # proving cleanliness from raw Git blobs alone; block advance until recovered.
                reasons.append(
                    "baseline_missing" if baseline_info is None else "baseline_mismatch"
                )

        dedup_reasons = list(dict.fromkeys(reasons))
        return dedup_reasons, changed_paths, head_sha, head_files

    def observe(self) -> CheckoutObservation:
        """Perform a live read-only observation of `checkout.tree` and `origin`."""
        dirty_reasons, changed_paths, head_sha, _ = self._inspect_working_tree()
        origin_head = self._resolve_origin_branch_tip()
        is_dirty = bool(dirty_reasons)

        div_reasons: list[str] = []
        if head_sha is not None:
            if origin_head is None:
                div_reasons.append("branch_missing")
            elif head_sha != origin_head and not self.is_ancestor(head_sha, origin_head):
                if self.is_ancestor(origin_head, head_sha):
                    div_reasons.append("local_commits")
                else:
                    div_reasons.append("rewritten")

        all_reasons = tuple(dict.fromkeys([*dirty_reasons, *div_reasons]))
        if is_dirty:
            status: StatusLiteral = "dirty"
        elif div_reasons:
            status = "diverged"
        else:
            status = "clean"

        obs = CheckoutObservation(
            status=status,
            head=head_sha,
            origin_head=origin_head,
            reasons=all_reasons,
            changed_paths=tuple(sorted(changed_paths)),
            observed_at=time.monotonic(),
        )
        with self._watch_lock:
            self._last_observation = obs
            self._obs_cond.notify_all()
        return obs

    def sync(self, commit: str) -> SyncResult:
        """Attempt a clean, lock-protected fast-forward of `checkout.tree` to `commit`.

        Raises UnsafeTreeError if `commit` fails preflight validation (without
        mutating `checkout.tree`). Returns `SyncResult(updated=False, ...)` and
        leaves `checkout.tree` completely untouched if locked, dirty, or diverged.
        """
        entries = self.preflight(commit)
        try:
            lock_cm = self.writer_lock(blocking=False)
            lock_cm.__enter__()
        except CheckoutLockedError:
            obs = self.observe()
            return SyncResult(
                updated=False,
                status=obs.status,
                head=obs.head,
                target=commit,
                reason="locked",
            )

        try:
            return self._sync_locked(commit, entries)
        finally:
            lock_cm.__exit__(None, None, None)

    def _sync_locked(self, commit: str, entries: list[TreeEntry]) -> SyncResult:
        dirty_reasons, _, head_sha, prev_head_files = self._inspect_working_tree(force_audit=True)
        origin_head = self._resolve_origin_branch_tip()

        if dirty_reasons:
            return SyncResult(
                updated=False,
                status="dirty",
                head=head_sha,
                target=commit,
                reason=dirty_reasons[0],
            )

        if head_sha == commit:
            cur_status: StatusLiteral = "clean"
            if origin_head is None or (
                head_sha is not None
                and head_sha != origin_head
                and not self.is_ancestor(head_sha, origin_head)
            ):
                cur_status = "diverged"
            return SyncResult(
                updated=False,
                status=cur_status,
                head=head_sha,
                target=commit,
                reason="up_to_date",
            )

        if head_sha is not None and not self.is_ancestor(head_sha, commit):
            if self.is_ancestor(commit, head_sha):
                reason = "local_commits"
            else:
                reason = "rewritten"
            return SyncResult(
                updated=False,
                status="diverged",
                head=head_sha,
                target=commit,
                reason=reason,
            )

        prev_baseline_info = self._load_clean_baseline()
        prev_baseline = (
            prev_baseline_info[1]
            if prev_baseline_info is not None and prev_baseline_info[0] == head_sha
            else {}
        )
        if head_sha is not None and not prev_baseline and prev_head_files:
            # Reachable only when no .gitattributes applies and all files matched HEAD blobs.
            prev_oid_sizes = {oid: size for _, oid, size in prev_head_files.values()}
            prev_blobs = self._read_blobs(prev_oid_sizes, repo_dir=self._tree)
            prev_baseline = {
                path: hashlib.sha256(prev_blobs[oid]).hexdigest()
                for path, (_, oid, _) in prev_head_files.items()
            }

        # Fetch only the exact verified commit with transfer/fetch fsck enabled.
        self._run_git(
            [
                "fetch",
                "--no-tags",
                "--no-recurse-submodules",
                "origin",
                commit,
            ],
            repo_dir=self._tree,
        )

        # Re-check cleanliness immediately before merge (catches edits arriving during fetch).
        pre_merge_dirty, _, pre_merge_head, _ = self._inspect_working_tree()
        if pre_merge_dirty or pre_merge_head != head_sha:
            return SyncResult(
                updated=False,
                status="dirty" if pre_merge_dirty else self.status,
                head=pre_merge_head,
                target=commit,
                reason=pre_merge_dirty[0] if pre_merge_dirty else "head_changed",
            )

        if self._before_merge_hook is not None:
            self._before_merge_hook()

        # On unborn HEAD, Git's fast path does not enforce --no-overwrite-ignore;
        # guard explicitly against any file/dir appearing before merge.
        if head_sha is None:
            disk_files, disk_specials, disk_empty_dirs = walk_tree_entries(
                self._tree, skip_top=frozenset({".git"})
            )
            if disk_files or disk_specials or disk_empty_dirs:
                return SyncResult(
                    updated=False,
                    status="dirty",
                    head=None,
                    target=commit,
                    reason="unborn_working_tree_not_empty",
                )

        merge_proc = self._run_git(
            ["merge", "--ff-only", "--no-overwrite-ignore", commit],
            repo_dir=self._tree,
            check=False,
        )
        if merge_proc.returncode != 0:
            # Never reset, clean, checkout --, or stash on refusal.
            post_obs = self.observe()
            return SyncResult(
                updated=False,
                status=post_obs.status,
                head=post_obs.head,
                target=commit,
                reason="merge_refused",
            )

        new_head = self._resolve_tree_head()
        if new_head != commit:
            post_obs = self.observe()
            return SyncResult(
                updated=False,
                status=post_obs.status,
                head=new_head,
                target=commit,
                reason="head_mismatch",
            )

        # Update clean baseline without blessing any concurrent unsynchronized edit!
        new_baseline = self._compute_post_merge_baseline(
            entries=entries,
            prev_head_files=prev_head_files,
            prev_baseline=prev_baseline,
        )
        self._save_clean_baseline(commit, new_baseline)

        post_obs = self.observe()
        # Keep origin_head reference for parity if target differs from origin tip.
        _ = origin_head
        return SyncResult(
            updated=True,
            status=post_obs.status,
            head=new_head,
            target=commit,
            reason=None,
        )

    def _compute_post_merge_baseline(
        self,
        *,
        entries: list[TreeEntry],
        prev_head_files: dict[str, tuple[str, str, int]],
        prev_baseline: dict[str, str],
    ) -> dict[str, str]:
        has_gitattributes = self._has_gitattributes(e.path for e in entries)
        new_baseline: dict[str, str] = {}
        need_blob_oids: dict[str, int] = {}
        need_disk_check: list[TreeEntry] = []

        for entry in entries:
            prev = prev_head_files.get(entry.path)
            if (
                prev is not None
                and prev[0] == entry.mode
                and prev[1] == entry.oid
                and entry.path in prev_baseline
            ):
                # Unchanged file: carry forward previous clean baseline so a concurrent
                # edit on an unrelated file during merge is never blessed as clean.
                new_baseline[entry.path] = prev_baseline[entry.path]
            elif not has_gitattributes:
                # Without .gitattributes (and with core.autocrlf=false), clean checkout bytes
                # equal the exact raw Git blob bytes.
                need_blob_oids[entry.oid] = entry.size
                need_disk_check.append(entry)
            else:
                need_disk_check.append(entry)

        if not has_gitattributes and need_blob_oids:
            blobs = self._read_blobs(need_blob_oids, git_dir=self._origin)
            for entry in need_disk_check:
                new_baseline[entry.path] = hashlib.sha256(blobs[entry.oid]).hexdigest()
        elif has_gitattributes and need_disk_check:
            # With .gitattributes, Git may legitimately apply eol conversion on checkout.
            # Only trust newly checked-out disk bytes if git status reports the path clean.
            st_proc = self._run_git(
                ["status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignored=matching"],
                repo_dir=self._tree,
                read_only=True,
            )
            _, dirty_paths, _ = self._parse_porcelain_v2(st_proc.stdout)
            for entry in need_disk_check:
                if entry.path in dirty_paths:
                    # Leave dirty path absent from baseline so observation stays dirty.
                    continue
                try:
                    sha, _ = sha256_file_nofollow(
                        self._tree / entry.path, max_bytes=self._limits.max_blob_bytes * 2
                    )
                except (FileNotFoundError, UnsafeConfigError):
                    continue
                new_baseline[entry.path] = sha

        return new_baseline

    def _load_note_id_state(self) -> tuple[str | None, dict[str, dict[str, str]]]:
        try:
            raw = read_file_nofollow(self._note_ids_path)
        except FileNotFoundError:
            return None, {}
        except UnsafeConfigError:
            raise
        except OSError as exc:
            raise UnsafeConfigError(f"corrupt note ID state: {exc}") from exc
        try:
            payload = json.loads(raw.decode("utf-8"))
        except ValueError as exc:
            raise UnsafeConfigError(f"corrupt note ID state: {exc}") from exc
        if not isinstance(payload, dict) or payload.get("version") != 1:
            raise UnsafeConfigError("unsupported note ID state schema")
        prev_commit = payload.get("commit")
        entries = payload.get("entries", {})
        if (prev_commit is not None and not isinstance(prev_commit, str)) or not isinstance(
            entries, dict
        ):
            raise UnsafeConfigError("invalid note ID state structure")
        parsed: dict[str, dict[str, str]] = {}
        for k, v in entries.items():
            if (
                isinstance(k, str)
                and isinstance(v, dict)
                and isinstance(v.get("id"), str)
                and isinstance(v.get("sha256"), str)
                and isinstance(v.get("blob_oid"), str)
            ):
                parsed[k] = {
                    "id": v["id"],
                    "sha256": v["sha256"],
                    "blob_oid": v["blob_oid"],
                    "size": str(v.get("size", "")),
                }
        return prev_commit, parsed

    def _save_note_id_state(
        self,
        commit: str,
        entries: dict[str, dict[str, str]],
    ) -> None:
        payload = json.dumps(
            {"version": 1, "commit": commit, "entries": entries},
            sort_keys=True,
            separators=(",", ":"),
        ).encode("utf-8")
        atomic_write_bytes(self._note_ids_path, payload, mode=0o600)

    def _find_git_similarity_renames(
        self,
        prev_commit: str,
        curr_commit: str,
    ) -> list[tuple[str, str, int]]:
        """Query Git rename candidates between prev_commit and curr_commit in origin."""
        # Verify prev_commit still exists in origin (might be absent after GC/rewrite).
        check = self._run_git(
            ["cat-file", "-t", prev_commit],
            git_dir=self._origin,
            read_only=True,
            check=False,
        )
        if check.returncode != 0 or check.stdout.strip() != b"commit":
            return []

        proc = self._run_git(
            [
                "diff-tree",
                "-r",
                "-z",
                f"-M{_SIMILARITY_RENAME_MIN_PCT}%",
                "--diff-filter=R",
                prev_commit,
                curr_commit,
            ],
            git_dir=self._origin,
            read_only=True,
        )
        if not proc.stdout:
            return []
        tokens = proc.stdout.split(b"\x00")
        if tokens and tokens[-1] == b"":
            tokens.pop()

        renames: list[tuple[str, str, int]] = []
        idx = 0
        while idx + 2 < len(tokens):
            meta = tokens[idx].decode("ascii", errors="replace")
            old_path = tokens[idx + 1].decode("utf-8", errors="replace")
            new_path = tokens[idx + 2].decode("utf-8", errors="replace")
            idx += 3
            fields = meta.split()
            status = fields[-1] if fields else ""
            if status.startswith("R") and status[1:].isdigit():
                score = int(status[1:])
                renames.append((f"notes/{old_path}", f"notes/{new_path}", score))
        return renames

    def _collect_history_blob_candidates(
        self,
        curr_commit: str,
        rel_paths: list[str],
        *,
        limit: int,
        candidates_by_proj_path: dict[str, list[str]],
        seen_by_proj_path: dict[str, set[str]],
    ) -> None:
        if not rel_paths:
            return
        proc = self._run_git(
            [
                "--literal-pathspecs",
                "log",
                "-m",
                "-n",
                str(limit),
                "--raw",
                "--no-renames",
                "--no-abbrev",
                "--format=",
                "-z",
                curr_commit,
                "--",
                *rel_paths,
            ],
            git_dir=self._origin,
            read_only=True,
            check=False,
        )
        if proc.returncode != 0 or not proc.stdout:
            return
        tokens = proc.stdout.split(b"\x00")
        if tokens and tokens[-1] == b"":
            tokens.pop()
        idx = 0
        while idx + 1 < len(tokens):
            meta = tokens[idx].decode("ascii", errors="replace").lstrip("\n")
            path = tokens[idx + 1].decode("utf-8", errors="replace")
            idx += 2
            fields = meta.split()
            if len(fields) != 5 or not fields[0].startswith(":"):
                continue
            status = fields[4]
            if status and status[0] in ("R", "C") and idx < len(tokens):
                idx += 1
            old_mode = fields[0][1:]
            new_mode = fields[1]
            old_oid = fields[2]
            new_oid = fields[3]
            proj_path = f"notes/{path}"
            seen = seen_by_proj_path.setdefault(proj_path, set())
            bucket = candidates_by_proj_path.setdefault(proj_path, [])
            for mode, oid in ((old_mode, old_oid), (new_mode, new_oid)):
                if len(bucket) >= _HISTORY_CANDIDATES_PER_PATH:
                    break
                if mode != "100644" or not oid or set(oid) == {"0"} or oid in seen:
                    continue
                try:
                    validate_commit_oid(oid)
                except ValueError:
                    continue
                seen.add(oid)
                bucket.append(oid)

    def _resolve_removed_note_blobs(
        self,
        rem_left: list[str],
        prev_entries: dict[str, dict[str, str]],
        curr_commit: str,
        notes_dir: Path | None,
        existing_files: set[str] | None,
    ) -> dict[str, bytes] | None:
        """Resolve exact bytes for removed notes verified cryptographically against prev_entries sha256."""
        resolved: dict[str, bytes] = {}
        if notes_dir is not None and existing_files:
            for r in rem_left:
                rel = r.removeprefix("notes/")
                if rel not in existing_files:
                    continue
                try:
                    data = read_file_nofollow(
                        notes_dir / rel, max_bytes=self._limits.max_note_bytes
                    )
                except (OSError, CheckoutError):
                    continue
                if hashlib.sha256(data).hexdigest() == prev_entries[r]["sha256"]:
                    resolved[r] = data

        missing = [r for r in rem_left if r not in resolved]
        if not missing:
            return resolved

        candidates_by_proj_path: dict[str, list[str]] = {}
        seen_by_proj_path: dict[str, set[str]] = {}
        missing_rel = [r.removeprefix("notes/") for r in missing]
        self._collect_history_blob_candidates(
            curr_commit,
            missing_rel,
            limit=_HISTORY_LOG_LIMIT,
            candidates_by_proj_path=candidates_by_proj_path,
            seen_by_proj_path=seen_by_proj_path,
        )
        # If busy paths crowded out an older deletion in the shared batch log, query it directly.
        for r in missing:
            if not candidates_by_proj_path.get(r):
                self._collect_history_blob_candidates(
                    curr_commit,
                    [r.removeprefix("notes/")],
                    limit=_HISTORY_CANDIDATES_PER_PATH,
                    candidates_by_proj_path=candidates_by_proj_path,
                    seen_by_proj_path=seen_by_proj_path,
                )

        unique_oids: list[str] = []
        seen_all: set[str] = set()
        for r in missing:
            for oid in candidates_by_proj_path.get(r, ()):
                if oid not in seen_all:
                    seen_all.add(oid)
                    unique_oids.append(oid)
        if not unique_oids:
            return None

        check_proc = self._run_git(
            ["cat-file", "--batch-check"],
            git_dir=self._origin,
            read_only=True,
            input_bytes=("\n".join(unique_oids) + "\n").encode("ascii"),
            check=False,
        )
        if check_proc.returncode != 0:
            return None

        oid_sizes: dict[str, int] = {}
        lines = check_proc.stdout.decode("ascii", errors="replace").splitlines()
        if len(lines) != len(unique_oids):
            return None
        for expected_oid, line in zip(unique_oids, lines):
            fields = line.split()
            if len(fields) == 3 and fields[0] == expected_oid and fields[1] == "blob":
                try:
                    size = int(fields[2])
                except ValueError:
                    continue
                if 0 <= size <= self._limits.max_note_bytes:
                    oid_sizes[expected_oid] = size

        fetched = self._read_blobs(oid_sizes, git_dir=self._origin) if oid_sizes else {}
        for r in missing:
            expected_sha = prev_entries[r]["sha256"]
            for oid in candidates_by_proj_path.get(r, ()):
                data = fetched.get(oid)
                if data is not None and hashlib.sha256(data).hexdigest() == expected_sha:
                    resolved[r] = data
                    break

        if len(resolved) != len(rem_left):
            return None
        return resolved

    def _assign_stable_ids(
        self,
        *,
        prev_commit: str | None,
        prev_entries: dict[str, dict[str, str]],
        curr_notes: dict[str, tuple[str, str, int]],
        curr_commit: str,
        curr_blobs_by_oid: dict[str, bytes],
        notes_dir: Path | None = None,
        existing_files: set[str] | None = None,
    ) -> dict[str, str]:
        """Assign stable random 16-byte IDs across updates and unambiguous renames.

        curr_notes maps projection path ('notes/<rel>') -> (blob_oid, sha256, size).
        """
        assigned: dict[str, str] = {}
        used_ids: set[str] = set()

        def _fresh_id() -> str:
            while True:
                cand = secrets.token_hex(16)
                if cand not in used_ids:
                    used_ids.add(cand)
                    return cand

        # 1. Existing paths keep their stable ID across both unchanged and modified content.
        for path in curr_notes:
            if path in prev_entries:
                note_id = prev_entries[path]["id"]
                assigned[path] = note_id
                used_ids.add(note_id)

        removed_paths = sorted(set(prev_entries) - set(curr_notes))
        added_paths = sorted(set(curr_notes) - set(prev_entries))

        if removed_paths and added_paths:
            # 2. Exact-content unambiguous renames (1 removed <-> 1 added with same SHA-256).
            rem_by_sha: dict[str, list[str]] = {}
            for r in removed_paths:
                rem_by_sha.setdefault(prev_entries[r]["sha256"], []).append(r)
            add_by_sha: dict[str, list[str]] = {}
            for a in added_paths:
                add_by_sha.setdefault(curr_notes[a][1], []).append(a)

            empty_sha = hashlib.sha256(b"").hexdigest()
            prev_empty_count = sum(
                1 for e in prev_entries.values() if e["sha256"] == empty_sha
            )

            matched_rem: set[str] = set()
            matched_add: set[str] = set()
            ambiguous_rem: set[str] = set()
            ambiguous_add: set[str] = set()

            for sha, add_group in add_by_sha.items():
                rem_group = rem_by_sha.get(sha)
                if not rem_group:
                    continue
                if len(rem_group) == 1 and len(add_group) == 1:
                    if sha == empty_sha and prev_empty_count > 1:
                        ambiguous_rem.update(rem_group)
                        ambiguous_add.update(add_group)
                        continue
                    r = rem_group[0]
                    a = add_group[0]
                    note_id = prev_entries[r]["id"]
                    assigned[a] = note_id
                    used_ids.add(note_id)
                    matched_rem.add(r)
                    matched_add.add(a)
                else:
                    # 1-to-N split, N-to-1 merge, or N-to-N identical move -> ambiguous!
                    ambiguous_rem.update(rem_group)
                    ambiguous_add.update(add_group)

            # 3. Similarity-based renames with edits (only among non-ambiguous leftovers).
            rem_left = [
                r for r in removed_paths if r not in matched_rem and r not in ambiguous_rem
            ]
            add_left = [
                a for a in added_paths if a not in matched_add and a not in ambiguous_add
            ]
            if (
                prev_commit is not None
                and rem_left
                and add_left
                and len(rem_left) <= _SIMILARITY_MAX_UNMATCHED
                and len(add_left) <= _SIMILARITY_MAX_UNMATCHED
            ):
                git_candidates = self._find_git_similarity_renames(prev_commit, curr_commit)
                rem_left_set = set(rem_left)
                add_left_set = set(add_left)
                filtered = [
                    (r, a, score)
                    for r, a, score in git_candidates
                    if r in rem_left_set and a in add_left_set
                ]
                if filtered:
                    if len(rem_left) == 1 and len(add_left) == 1:
                        r, a, _ = filtered[0]
                        note_id = prev_entries[r]["id"]
                        assigned[a] = note_id
                        used_ids.add(note_id)
                    else:
                        # Load blobs for competing ambiguity checks.
                        rem_oid_sizes: dict[str, int] = {}
                        for r in rem_left:
                            oid = prev_entries[r]["blob_oid"]
                            size_s = prev_entries[r].get("size", "")
                            if size_s.isdigit():
                                rem_oid_sizes[oid] = int(size_s)
                        if len(rem_oid_sizes) == len({prev_entries[r]["blob_oid"] for r in rem_left}):
                            rem_blobs = self._read_blobs(rem_oid_sizes, git_dir=self._origin)
                            need_curr_oids = {
                                curr_notes[a][0]: curr_notes[a][2]
                                for a in add_left
                                if curr_notes[a][0] not in curr_blobs_by_oid
                            }
                            if need_curr_oids:
                                curr_blobs_by_oid.update(
                                    self._read_blobs(need_curr_oids, git_dir=self._origin)
                                )
                            for r, a, _ in filtered:
                                if a in assigned:
                                    continue
                                r_bytes = rem_blobs[prev_entries[r]["blob_oid"]]
                                a_bytes = curr_blobs_by_oid[curr_notes[a][0]]
                                pair_sim = _text_similarity(r_bytes, a_bytes)
                                if pair_sim < _SIMILARITY_RENAME_MIN_PCT / 100.0:
                                    continue
                                threshold = max(
                                    _SIMILARITY_AMBIGUOUS_FLOOR,
                                    pair_sim - _SIMILARITY_AMBIGUOUS_MARGIN,
                                )
                                competing_add = any(
                                    other_a != a
                                    and _text_similarity(
                                        r_bytes, curr_blobs_by_oid[curr_notes[other_a][0]]
                                    )
                                    >= threshold
                                    for other_a in add_left
                                )
                                competing_rem = any(
                                    other_r != r
                                    and _text_similarity(
                                        rem_blobs[prev_entries[other_r]["blob_oid"]], a_bytes
                                    )
                                    >= threshold
                                    for other_r in rem_left
                                )
                                if not competing_add and not competing_rem:
                                    note_id = prev_entries[r]["id"]
                                    if note_id not in used_ids:
                                        assigned[a] = note_id
                                        used_ids.add(note_id)
            elif (
                prev_commit is None
                and rem_left
                and add_left
                and len(rem_left) <= _SIMILARITY_MAX_UNMATCHED
                and len(add_left) <= _SIMILARITY_MAX_UNMATCHED
            ):
                # Authoritative published_manifest mode: resolve removed blobs cryptographically
                # by SHA-256 without relying on uncommitted local state.
                rem_bytes = self._resolve_removed_note_blobs(
                    rem_left,
                    prev_entries,
                    curr_commit,
                    notes_dir,
                    existing_files,
                )
                if rem_bytes is not None:
                    need_curr_oids = {
                        curr_notes[a][0]: curr_notes[a][2]
                        for a in add_left
                        if curr_notes[a][0] not in curr_blobs_by_oid
                    }
                    if need_curr_oids:
                        curr_blobs_by_oid.update(
                            self._read_blobs(need_curr_oids, git_dir=self._origin)
                        )
                    min_sim = _SIMILARITY_RENAME_MIN_PCT / 100.0
                    sims: dict[tuple[str, str], float] = {}
                    candidates: list[tuple[float, str, str]] = []
                    for r in rem_left:
                        r_data = rem_bytes[r]
                        for a in add_left:
                            sim = _text_similarity(r_data, curr_blobs_by_oid[curr_notes[a][0]])
                            sims[(r, a)] = sim
                            if sim >= min_sim:
                                candidates.append((sim, r, a))
                    candidates.sort(key=lambda item: (-item[0], item[1], item[2]))
                    for pair_sim, r, a in candidates:
                        if a in assigned:
                            continue
                        threshold = max(
                            _SIMILARITY_AMBIGUOUS_FLOOR,
                            pair_sim - _SIMILARITY_AMBIGUOUS_MARGIN,
                        )
                        competing_add = any(
                            other_a != a and sims[(r, other_a)] >= threshold
                            for other_a in add_left
                        )
                        competing_rem = any(
                            other_r != r and sims[(other_r, a)] >= threshold
                            for other_r in rem_left
                        )
                        if not competing_add and not competing_rem:
                            note_id = prev_entries[r]["id"]
                            if note_id not in used_ids:
                                assigned[a] = note_id
                                used_ids.add(note_id)

        # 4. Remaining newly added or ambiguously moved notes receive fresh random IDs.
        for path in added_paths:
            if path not in assigned:
                assigned[path] = _fresh_id()

        return assigned

    def _validate_projection_root(self, projection: Path | str) -> tuple[Path, Path]:
        proj = validate_local_dir_arg(projection, name="projection", must_exist=True)
        for managed in (self._root, self._origin, self._tree):
            if paths_overlap(proj, managed):
                raise UnsafeConfigError(
                    f"projection must not overlap with managed checkout paths: {proj}"
                )
        notes_dir = proj / "notes"
        try:
            st = os.lstat(notes_dir)
        except FileNotFoundError:
            os.mkdir(notes_dir, 0o700)
        else:
            if stat.S_ISLNK(st.st_mode) or not stat.S_ISDIR(st.st_mode):
                raise UnsafeConfigError(
                    f"projection/notes must be a real directory, not a symlink or file: {notes_dir}"
                )
        return proj, notes_dir

    def project(
        self,
        commit: str,
        projection: Path | str,
        *,
        sync_tree: bool = True,
        published_manifest: list[dict[str, str]] | None = None,
    ) -> list[dict[str, str]]:
        """Project verified pinned regular `.md` blobs of `commit` into `projection/notes/`.

        Never modifies `projection/.rhizome/` or files outside `projection/notes/`.
        If `sync_tree=True`, also attempts a non-destructive clean fast-forward of
        `checkout.tree`; dirty, diverged, or locked working trees remain untouched
        while the clean projection still follows `commit`.

        If `published_manifest` is provided (including `[]`), note ID assignment and
        rename recognition are derived exclusively from those last-committed rows
        (`{'path': 'notes/<rel>.md', 'sha256': '<64lowerhex>', 'id': '<32lowerhex>'}`),
        ignoring any local `state/note_ids.json` and without persisting candidate IDs
        before the caller seals and commits publication. When `published_manifest` is
        `None`, legacy local `state/note_ids.json` persistence is used.

        Returns a deterministically sorted list of manifest dicts:
        `[{'path': 'notes/<git-relative-path>', 'sha256': '<64lowerhex>', 'id': '<32lowerhex>'}, ...]`.
        """
        prev_manifest_entries: dict[str, dict[str, str]] | None = None
        if published_manifest is not None:
            prev_manifest_entries = validate_published_manifest(published_manifest)

        entries = self.preflight(commit)
        _, notes_dir = self._validate_projection_root(projection)

        if sync_tree:
            self.sync(commit)

        note_entries = sorted(
            (e for e in entries if e.is_projected_note),
            key=lambda e: e.projection_path,
        )

        with self._acquire_file_lock(
            self._projection_lock_path, blocking=True, timeout=30.0
        ):
            if prev_manifest_entries is not None:
                prev_commit = None
                prev_entries = prev_manifest_entries
            else:
                prev_commit, prev_entries = self._load_note_id_state()

            # Inspect existing projection/notes/ without following symlinks.
            existing_files, existing_specials, _ = walk_tree_entries(notes_dir)
            if existing_specials:
                raise UnsafeConfigError(
                    f"symlink or special file found inside projection/notes/: {sorted(existing_specials)[:3]}"
                )

            # Determine which blobs can be verified directly from unchanged on-disk files
            # vs which blobs must be fetched from origin.
            curr_notes: dict[str, tuple[str, str, int]] = {}
            blobs_by_oid: dict[str, bytes] = {}
            need_fetch_oids: dict[str, int] = {}
            unchanged_rel_paths: set[str] = set()

            for entry in note_entries:
                proj_path = entry.projection_path
                dst = notes_dir / entry.path
                prev_meta = prev_entries.get(proj_path)
                if (
                    entry.path in existing_files
                    and prev_meta is not None
                    and prev_meta.get("blob_oid") == entry.oid
                ):
                    disk_sha, disk_size = sha256_file_nofollow(
                        dst, max_bytes=self._limits.max_note_bytes
                    )
                    if disk_size == entry.size and disk_sha == prev_meta["sha256"]:
                        curr_notes[proj_path] = (entry.oid, disk_sha, entry.size)
                        unchanged_rel_paths.add(entry.path)
                        continue
                need_fetch_oids[entry.oid] = entry.size

            if need_fetch_oids:
                blobs_by_oid = self._read_blobs(need_fetch_oids, git_dir=self._origin)

            # Compute SHA-256 for fetched blobs and check if disk already matches bytes.
            to_write: list[tuple[TreeEntry, bytes]] = []
            for entry in note_entries:
                proj_path = entry.projection_path
                if entry.path in unchanged_rel_paths:
                    continue
                blob_bytes = blobs_by_oid[entry.oid]
                blob_sha = hashlib.sha256(blob_bytes).hexdigest()
                curr_notes[proj_path] = (entry.oid, blob_sha, entry.size)

                dst = notes_dir / entry.path
                if entry.path in existing_files:
                    disk_sha, disk_size = sha256_file_nofollow(
                        dst, max_bytes=self._limits.max_note_bytes
                    )
                    if disk_size == entry.size and disk_sha == blob_sha:
                        # Exact bytes already on disk: preserve inode and mtime untouched!
                        continue
                to_write.append((entry, blob_bytes))

            # Assign stable IDs before mutating disk so any error leaves projection unchanged.
            assigned_ids = self._assign_stable_ids(
                prev_commit=prev_commit,
                prev_entries=prev_entries,
                curr_notes=curr_notes,
                curr_commit=commit,
                curr_blobs_by_oid=blobs_by_oid,
                notes_dir=notes_dir,
                existing_files=existing_files,
            )

            # 1. Remove deleted files first (handles file <-> dir path replacements cleanly).
            target_rel_paths = {e.path for e in note_entries}
            for stale_rel in sorted(existing_files - target_rel_paths):
                stale_path = notes_dir / stale_rel
                st = os.lstat(stale_path)
                if stat.S_ISLNK(st.st_mode) or not stat.S_ISREG(st.st_mode):
                    raise UnsafeConfigError(f"refusing to unlink non-regular file: {stale_path}")
                os.unlink(stale_path)
            _remove_empty_dirs_under(notes_dir)

            # 2. Atomically write only new or modified files, preserving unchanged files.
            for entry, blob_bytes in to_write:
                parts = entry.path.split("/")
                parent = ensure_safe_subdir(notes_dir, parts[:-1], mode=0o700)
                atomic_write_bytes(parent / parts[-1], blob_bytes, mode=0o600)

            _remove_empty_dirs_under(notes_dir)

            # 3. Build returned manifest; persist legacy note-ID state only when caller
            #    did not supply an authoritative last-committed manifest.
            new_state_entries: dict[str, dict[str, str]] = {}
            manifest: list[dict[str, str]] = []
            seen_manifest_ids: set[str] = set()
            for entry in note_entries:
                proj_path = entry.projection_path
                oid, sha256_hex, size = curr_notes[proj_path]
                note_id = assigned_ids[proj_path]
                if note_id in seen_manifest_ids:
                    raise CheckoutError(f"duplicate note ID detected: {note_id}")
                seen_manifest_ids.add(note_id)
                new_state_entries[proj_path] = {
                    "id": note_id,
                    "sha256": sha256_hex,
                    "blob_oid": oid,
                    "size": str(size),
                }
                manifest.append(
                    {
                        "path": proj_path,
                        "sha256": sha256_hex,
                        "id": note_id,
                    }
                )

            if prev_manifest_entries is None:
                self._save_note_id_state(commit, new_state_entries)
            return manifest

    def recover(self, commit: str | None = None) -> Path:
        """Retain the current working tree intact and create a fresh clean checkout.

        Moves the existing `checkout.tree` to a unique durable path under
        `root/retained/` (never deleting it) and replaces `checkout.tree` with a
        fresh preflighted checkout at `commit` (or `origin`'s current branch tip).
        Returns the Path of the retained old working tree.
        """
        with self.writer_lock(blocking=False):
            target_commit = (
                self._resolve_origin_branch_tip()
                if commit is None
                else self._verify_commit_in_origin(commit)
            )
            staging, baseline = self._build_fresh_tree_in_staging(target_commit)

            stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
            retained_path = self._retained_dir / f"tree-{stamp}-{secrets.token_hex(4)}"
            while retained_path.exists():
                retained_path = self._retained_dir / f"tree-{stamp}-{secrets.token_hex(4)}"

            moved_old = False
            try:
                if self._tree.is_symlink():
                    raise UnsafeConfigError(f"checkout.tree must not be a symlink: {self._tree}")
                if self._tree.exists():
                    os.rename(self._tree, retained_path)
                    moved_old = True
                os.rename(staging, self._tree)
            except BaseException:
                if moved_old and not self._tree.exists() and retained_path.exists():
                    try:
                        os.rename(retained_path, self._tree)
                    except OSError:
                        pass
                shutil.rmtree(staging, ignore_errors=True)
                raise

            self._save_clean_baseline(target_commit, baseline)
            self.observe()
            return retained_path

    def _stat_fingerprint(self) -> tuple[object, ...]:
        """Fast stat fingerprint of working tree, key .git metadata, and origin ref."""
        items: list[tuple[object, ...]] = []

        def _scan(base: Path, prefix: str, skip_dirs: frozenset[str] = frozenset()) -> None:
            try:
                with os.scandir(base) as it:
                    entries = sorted(it, key=lambda e: e.name)
            except OSError:
                items.append(("err", prefix))
                return
            for entry in entries:
                name = entry.name
                if not prefix and name in skip_dirs:
                    continue
                rel = f"{prefix}/{name}" if prefix else name
                try:
                    st = entry.stat(follow_symlinks=False)
                except OSError:
                    items.append(("err", rel))
                    continue
                items.append((rel, st.st_mode, st.st_size, st.st_mtime_ns, st.st_ctime_ns, st.st_ino))
                if stat.S_ISDIR(st.st_mode) and not stat.S_ISLNK(st.st_mode):
                    _scan(base / name, rel)

        _scan(self._tree, "", skip_dirs=frozenset({".git"}))

        git_dir = self._tree / ".git"
        for rel_git in (
            "HEAD",
            "index",
            "packed-refs",
            "info/attributes",
            "info/exclude",
            *_GIT_STATE_FILES,
        ):
            p = git_dir / rel_git
            try:
                st = os.lstat(p)
                items.append(("git", rel_git, st.st_mode, st.st_size, st.st_mtime_ns, st.st_ino))
            except FileNotFoundError:
                pass
        try:
            st = os.lstat(self._baseline_path)
            items.append(("state", "clean_baseline", st.st_mode, st.st_size, st.st_mtime_ns, st.st_ino))
        except FileNotFoundError:
            pass
        refs_dir = git_dir / "refs"
        if refs_dir.is_dir() and not refs_dir.is_symlink():
            _scan(refs_dir, ".git/refs")

        for rel_origin in ("packed-refs", f"refs/heads/{self._branch}"):
            p = self._origin / rel_origin
            try:
                st = os.lstat(p)
                items.append(("origin", rel_origin, st.st_size, st.st_mtime_ns, st.st_ino))
            except FileNotFoundError:
                pass

        return tuple(items)

    def start_watching(
        self,
        callback: Callable[[CheckoutObservation], None] | None = None,
        *,
        interval: float = 0.05,
    ) -> None:
        """Start observing the real working tree in a background daemon thread."""
        if interval <= 0:
            raise ValueError("watch interval must be positive")
        with self._watch_lock:
            if callback is not None:
                self._watch_callbacks.append(callback)
            if self._watch_thread is not None and self._watch_thread.is_alive():
                return
            self._watch_stop.clear()
            initial_obs = None
        initial_obs = self.observe()
        initial_fp = self._stat_fingerprint()

        def _loop() -> None:
            last_fp = initial_fp
            last_key = (
                initial_obs.status,
                initial_obs.head,
                initial_obs.origin_head,
                initial_obs.reasons,
                initial_obs.changed_paths,
            )
            while not self._watch_stop.wait(interval):
                try:
                    fp = self._stat_fingerprint()
                    if fp == last_fp:
                        continue
                    last_fp = fp
                    obs = self.observe()
                except CheckoutError:
                    continue
                key = (
                    obs.status,
                    obs.head,
                    obs.origin_head,
                    obs.reasons,
                    obs.changed_paths,
                )
                if key != last_key:
                    last_key = key
                    with self._watch_lock:
                        callbacks = list(self._watch_callbacks)
                    for cb in callbacks:
                        cb(obs)

        thread = threading.Thread(
            target=_loop, name=f"checkout-watch-{self._branch}", daemon=True
        )
        with self._watch_lock:
            self._watch_thread = thread
        thread.start()

    def stop_watching(self) -> None:
        """Stop the background working tree watcher if running."""
        with self._watch_lock:
            thread = self._watch_thread
            self._watch_thread = None
            self._watch_stop.set()
            self._watch_callbacks.clear()
        if thread is not None and thread.is_alive():
            thread.join(timeout=2.0)

    @contextmanager
    def watch(
        self,
        callback: Callable[[CheckoutObservation], None] | None = None,
        *,
        interval: float = 0.05,
    ) -> Iterator[Checkout]:
        """Context manager that watches `checkout.tree` and stops cleanly on exit."""
        self.start_watching(callback, interval=interval)
        try:
            yield self
        finally:
            self.stop_watching()

    def wait_for_status(
        self,
        expected: StatusLiteral,
        *,
        timeout: float = 5.0,
    ) -> CheckoutObservation:
        """Wait until the working tree reaches `expected` status or raise TimeoutError."""
        deadline = time.monotonic() + max(0.0, timeout)
        with self._watch_lock:
            watching = self._watch_thread is not None and self._watch_thread.is_alive()
        if not watching:
            while True:
                obs = self.observe()
                if obs.status == expected:
                    return obs
                if time.monotonic() >= deadline:
                    raise TimeoutError(
                        f"timed out waiting for status {expected!r} (last: {obs.status!r})"
                    )
                time.sleep(0.02)

        with self._obs_cond:
            while True:
                obs = self._last_observation
                if obs is not None and obs.status == expected:
                    return obs
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    last = None if obs is None else obs.status
                    raise TimeoutError(
                        f"timed out waiting for status {expected!r} (last: {last!r})"
                    )
                self._obs_cond.wait(timeout=min(0.1, remaining))

    def close(self) -> None:
        """Release watcher resources. Never deletes `checkout.tree` or retained checkouts."""
        self.stop_watching()
