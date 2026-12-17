"""Preflight validation, config auditing, and symlink-safe I/O for Checkout."""

from __future__ import annotations

import errno
import hashlib
import os
import re
import secrets
import stat
import unicodedata
from collections.abc import Mapping, Sequence
from dataclasses import dataclass
from pathlib import Path

DEFAULT_MAX_PATH_BYTES = 512
DEFAULT_MAX_PATH_DEPTH = 32
DEFAULT_MAX_BLOB_BYTES = 4 * 1024 * 1024
DEFAULT_MAX_NOTE_BYTES = 4 * 1024 * 1024
DEFAULT_MAX_TREE_ENTRIES = 65_536
DEFAULT_MAX_NOTE_COUNT = 65_536
DEFAULT_MAX_TREE_BYTES = 128 * 1024 * 1024

_OID_RE = re.compile(r"^(?:[0-9a-f]{40}|[0-9a-f]{64})$")
_SHA256_HEX_RE = re.compile(r"^[0-9a-f]{64}$")
_NOTE_ID_HEX_RE = re.compile(r"^[0-9a-f]{32}$")
_SAFE_TREE_MODES = frozenset({"100644", "100755"})

# Codepoints ignored by HFS+ / APFS or NTFS path matching in Git's dotgit checks.
_IGNORABLE_CODEPOINTS = frozenset(
    {
        0x00AD,
        0x034F,
        0x061C,
        0x115F,
        0x1160,
        0x17B4,
        0x17B5,
        0x180E,
        0x200C,
        0x200D,
        0x200E,
        0x200F,
        0x202A,
        0x202B,
        0x202C,
        0x202D,
        0x202E,
        0x2060,
        0x206A,
        0x206B,
        0x206C,
        0x206D,
        0x206E,
        0x206F,
        0x3164,
        0xFEFF,
        0xFFA0,
    }
)


class CheckoutError(Exception):
    """Base error for service-owned Git checkout and projection operations."""


class UnsafeTreeError(CheckoutError):
    """Raised when an incoming Git commit or tree violates safety or size limits."""


class UnsafeConfigError(CheckoutError):
    """Raised when repository paths or local Git config violate hardening rules."""


class CheckoutLockedError(CheckoutError):
    """Raised when exclusive writer ownership of the checkout cannot be established."""


@dataclass(frozen=True)
class TreeLimits:
    """Resource and safety ceilings applied before any checkout, merge, or projection."""

    max_path_bytes: int = DEFAULT_MAX_PATH_BYTES
    max_path_depth: int = DEFAULT_MAX_PATH_DEPTH
    max_blob_bytes: int = DEFAULT_MAX_BLOB_BYTES
    max_note_bytes: int = DEFAULT_MAX_NOTE_BYTES
    max_tree_entries: int = DEFAULT_MAX_TREE_ENTRIES
    max_note_count: int = DEFAULT_MAX_NOTE_COUNT
    max_tree_bytes: int = DEFAULT_MAX_TREE_BYTES


# The runtime skips these directories even when .rhizome/ignore is present.
# Keep in sync with pkg/vault/ignore.DefaultIgnoreDirnames.
INFRASTRUCTURE = frozenset({"node_modules", "vendor", "dist", "build", "out", "tmp",
                            "temp", "venv", "__pycache__", "coverage", "target", "bin"})


@dataclass(frozen=True)
class TreeEntry:
    """One validated regular blob entry from a pinned Git commit tree."""

    mode: str
    oid: str
    size: int
    path: str

    @property
    def is_projected_note(self) -> bool:
        """True if this blob belongs in projection/notes/."""
        if self.mode != "100644" or not self.path.endswith(".md") or self.path.split("/")[-1] == "CONTEXT.md":
            return False
        return not any(seg.startswith(".") or seg in INFRASTRUCTURE for seg in self.path.split("/"))

    @property
    def projection_path(self) -> str:
        return f"notes/{self.path}"


def validate_commit_oid(oid: str) -> str:
    """Validate a strict lowercase hexadecimal Git object ID."""
    if not isinstance(oid, str) or not _OID_RE.fullmatch(oid):
        raise ValueError(f"invalid Git object ID: {oid!r}")
    return oid


def is_valid_sha256_hex(value: object) -> bool:
    """Return True iff value is a 64-character lowercase hexadecimal SHA-256 digest."""
    return isinstance(value, str) and bool(_SHA256_HEX_RE.fullmatch(value))


def _validate_manifest_note_path(path: object) -> str:
    if not isinstance(path, str) or not path.startswith("notes/") or not path.endswith(".md"):
        raise ValueError(f"invalid published manifest note path: {path!r}")
    rel = path[len("notes/") :]
    if not rel or rel.startswith("/") or rel.endswith("/") or "//" in rel or "\\" in rel:
        raise ValueError(f"invalid published manifest note path: {path!r}")
    for ch in rel:
        code = ord(ch)
        if code < 0x20 or code == 0x7F:
            raise ValueError(f"control character in published manifest path: {path!r}")
    parts = rel.split("/")
    for seg in parts:
        if seg in ("", ".", "..") or seg.startswith(".") or _is_dotgit_component(seg):
            raise ValueError(f"unsafe segment in published manifest path: {path!r}")
    return path


def validate_published_manifest(
    manifest: Sequence[Mapping[str, str]],
) -> dict[str, dict[str, str]]:
    """Validate last-committed manifest rows `{path, sha256, id}` for Checkout.project."""
    if isinstance(manifest, (str, bytes, bytearray, Mapping)) or not isinstance(manifest, Sequence):
        raise TypeError("published_manifest must be a sequence of manifest dicts")
    parsed: dict[str, dict[str, str]] = {}
    seen_ids: set[str] = set()
    for row in manifest:
        if not isinstance(row, Mapping):
            raise TypeError(f"published_manifest entry must be a mapping, got {type(row).__name__}")
        path = _validate_manifest_note_path(row.get("path"))
        sha256 = row.get("sha256")
        if not is_valid_sha256_hex(sha256):
            raise ValueError(f"invalid sha256 in published_manifest for {path!r}: {sha256!r}")
        note_id = row.get("id")
        if not isinstance(note_id, str) or not _NOTE_ID_HEX_RE.fullmatch(note_id):
            raise ValueError(f"invalid note id in published_manifest for {path!r}: {note_id!r}")
        if path in parsed:
            raise ValueError(f"duplicate path in published_manifest: {path!r}")
        if note_id in seen_ids:
            raise ValueError(f"duplicate note id in published_manifest: {note_id!r}")
        seen_ids.add(note_id)
        parsed[path] = {"id": note_id, "sha256": sha256}
    return parsed


def validate_branch_name(branch: str) -> str:
    """Validate a safe local Git branch name (without refs/heads/ prefix)."""
    if not isinstance(branch, str) or not branch:
        raise ValueError("branch name must be a non-empty string")
    encoded = branch.encode("utf-8")
    if len(encoded) > 255:
        raise ValueError("branch name exceeds 255 bytes")
    if branch.startswith(("-", "/", ".", "refs/")) or branch.endswith(("/", ".", ".lock")):
        raise ValueError(f"unsafe branch name: {branch!r}")
    if any(token in branch for token in ("..", "//", "@{", "\\", "~", "^", ":", "?", "*", "[")):
        raise ValueError(f"unsafe branch name: {branch!r}")
    for ch in branch:
        code = ord(ch)
        if code <= 0x20 or code == 0x7F:
            raise ValueError(f"control or whitespace character in branch name: {branch!r}")
    for seg in branch.split("/"):
        if not seg or seg.startswith(".") or seg.endswith(".lock"):
            raise ValueError(f"unsafe branch segment in: {branch!r}")
    return branch


def validate_local_dir_arg(path_arg: Path | str, *, name: str, must_exist: bool) -> Path:
    """Validate a local filesystem directory path argument without URLs or option injection."""
    if isinstance(path_arg, Path):
        raw = os.fspath(path_arg)
    elif isinstance(path_arg, str):
        raw = path_arg
    else:
        raise TypeError(f"{name} must be a Path or str")
    if not raw or "\x00" in raw or "\n" in raw or "\r" in raw:
        raise UnsafeConfigError(f"invalid {name} path")
    if raw.startswith("-") or "://" in raw:
        raise UnsafeConfigError(f"{name} must be a local path, not a URL or flag: {raw!r}")
    candidate = Path(raw)
    if candidate.is_symlink():
        raise UnsafeConfigError(f"{name} must not be a symlink: {candidate}")
    if must_exist:
        if not candidate.exists():
            raise UnsafeConfigError(f"{name} does not exist: {candidate}")
        if not candidate.is_dir():
            raise UnsafeConfigError(f"{name} must be a directory: {candidate}")
    elif candidate.exists() and not candidate.is_dir():
        raise UnsafeConfigError(f"{name} exists and is not a directory: {candidate}")
    return candidate.resolve()


def _is_dotgit_component(segment: str) -> bool:
    """Detect .git and HFS+/NTFS obfuscated .git variants."""
    stripped = "".join(ch for ch in segment if ord(ch) not in _IGNORABLE_CODEPOINTS)
    normalized = stripped.rstrip(". ").casefold()
    if normalized in (".git", "git~1"):
        return True
    if normalized.startswith(".git:") or normalized.startswith("git~1:"):
        return True
    return False


def _validate_tree_path(path_bytes: bytes, limits: TreeLimits) -> tuple[str, tuple[str, ...]]:
    if not path_bytes or len(path_bytes) > limits.max_path_bytes:
        raise UnsafeTreeError(f"unsafe path length: {len(path_bytes)} bytes")
    try:
        path_str = path_bytes.decode("utf-8", errors="strict")
    except UnicodeDecodeError as exc:
        raise UnsafeTreeError("non-UTF-8 path in tree") from exc
    if (
        path_str.startswith("/")
        or path_str.endswith("/")
        or "//" in path_str
        or "\\" in path_str
    ):
        raise UnsafeTreeError(f"unsafe path syntax: {path_str!r}")
    for ch in path_str:
        code = ord(ch)
        if code < 0x20 or code == 0x7F:
            raise UnsafeTreeError(f"control character in tree path: {path_str!r}")
    parts = tuple(path_str.split("/"))
    if len(parts) > limits.max_path_depth:
        raise UnsafeTreeError(f"path depth exceeds limit ({limits.max_path_depth}): {path_str!r}")
    for seg in parts:
        if seg in ("", ".", ".."):
            raise UnsafeTreeError(f"unsafe path traversal segment: {path_str!r}")
        if _is_dotgit_component(seg):
            raise UnsafeTreeError(f"reserved .git path segment rejected: {path_str!r}")
    return path_str, parts


def validate_tree_entries(raw_ls_tree: bytes, limits: TreeLimits) -> list[TreeEntry]:
    """Parse and validate the complete output of `git ls-tree -r -l -z <commit>`."""
    if not raw_ls_tree:
        return []
    records = raw_ls_tree.split(b"\x00")
    if records and records[-1] == b"":
        records.pop()

    entries: list[TreeEntry] = []
    seen_files: dict[str, str] = {}
    seen_dirs: dict[str, str] = {}
    total_bytes = 0
    note_count = 0

    for rec in records:
        if len(entries) >= limits.max_tree_entries:
            raise UnsafeTreeError(
                f"tree entry count exceeds limit ({limits.max_tree_entries})"
            )
        meta_bytes, sep, path_bytes = rec.partition(b"\t")
        if not sep:
            raise UnsafeTreeError("malformed ls-tree record")
        try:
            meta_fields = meta_bytes.decode("ascii").split()
        except UnicodeDecodeError as exc:
            raise UnsafeTreeError("non-ASCII metadata in ls-tree") from exc
        if len(meta_fields) != 4:
            raise UnsafeTreeError(f"unexpected ls-tree metadata: {meta_fields!r}")
        mode, obj_type, oid, size_str = meta_fields

        path_str, parts = _validate_tree_path(path_bytes, limits)

        if mode == "120000":
            raise UnsafeTreeError(f"symlink not permitted in tree: {path_str}")
        if mode == "160000" or obj_type == "commit":
            raise UnsafeTreeError(f"submodule not permitted in tree: {path_str}")
        if obj_type != "blob" or mode not in _SAFE_TREE_MODES:
            raise UnsafeTreeError(f"unsupported tree entry {mode} {obj_type}: {path_str}")
        try:
            validate_commit_oid(oid)
        except ValueError as exc:
            raise UnsafeTreeError(f"invalid blob OID in tree: {oid!r}") from exc
        try:
            size = int(size_str)
        except ValueError as exc:
            raise UnsafeTreeError(f"invalid blob size {size_str!r} for {path_str}") from exc
        if size < 0 or size > limits.max_blob_bytes:
            raise UnsafeTreeError(
                f"blob size {size} exceeds limit ({limits.max_blob_bytes}): {path_str}"
            )
        total_bytes += size
        if total_bytes > limits.max_tree_bytes:
            raise UnsafeTreeError(
                f"total tree size exceeds limit ({limits.max_tree_bytes} bytes)"
            )

        norm_parts = tuple(unicodedata.normalize("NFC", seg).casefold() for seg in parts)
        norm_file = "/".join(norm_parts)
        if norm_file in seen_files:
            raise UnsafeTreeError(
                f"case or Unicode name collision: {seen_files[norm_file]!r} vs {path_str!r}"
            )
        if norm_file in seen_dirs:
            raise UnsafeTreeError(
                f"file/directory name collision: {path_str!r} vs {seen_dirs[norm_file]!r}"
            )
        for depth in range(1, len(parts)):
            norm_dir = "/".join(norm_parts[:depth])
            raw_dir = "/".join(parts[:depth])
            if norm_dir in seen_files:
                raise UnsafeTreeError(
                    f"directory/file name collision: {raw_dir!r} vs {seen_files[norm_dir]!r}"
                )
            prev_dir = seen_dirs.get(norm_dir)
            if prev_dir is not None and prev_dir != raw_dir:
                raise UnsafeTreeError(
                    f"directory case or Unicode collision: {prev_dir!r} vs {raw_dir!r}"
                )
            seen_dirs[norm_dir] = raw_dir
        seen_files[norm_file] = path_str

        entry = TreeEntry(mode=mode, oid=oid, size=size, path=path_str)
        if entry.is_projected_note:
            proj_path_bytes = entry.projection_path.encode("utf-8")
            if len(proj_path_bytes) > limits.max_path_bytes:
                raise UnsafeTreeError(
                    f"projected note path exceeds {limits.max_path_bytes} bytes: {entry.projection_path}"
                )
            if size > limits.max_note_bytes:
                raise UnsafeTreeError(
                    f"note size {size} exceeds limit ({limits.max_note_bytes}): {path_str}"
                )
            note_count += 1
            if note_count > limits.max_note_count:
                raise UnsafeTreeError(
                    f"projected note count exceeds limit ({limits.max_note_count})"
                )
        entries.append(entry)

    return entries


def _is_git_false(value: str) -> bool:
    return value.strip().lower() in ("", "false", "no", "off", "0")


def validate_local_git_config(
    raw_config_z: bytes,
    *,
    expected_origin: Path,
    expected_hooks_dir: Path,
) -> None:
    """Audit `.git/config` entries (parsed with `--no-includes`) against hardening rules."""
    records = raw_config_z.split(b"\x00")
    if records and records[-1] == b"":
        records.pop()

    origin_urls: list[str] = []
    for rec in records:
        if not rec:
            continue
        key_bytes, sep, val_bytes = rec.partition(b"\n")
        try:
            key = key_bytes.decode("utf-8", errors="strict")
            val = val_bytes.decode("utf-8", errors="strict") if sep else ""
        except UnicodeDecodeError as exc:
            raise UnsafeConfigError("non-UTF-8 entry in local git config") from exc

        parts = key.split(".")
        section = parts[0].lower()
        var = parts[-1].lower() if len(parts) > 1 else ""
        key_lower = f"{section}.{var}" if len(parts) == 2 else f"{section}.{'.'.join(parts[1:-1])}.{var}"

        if section in ("filter", "include", "includeif", "alias", "uploadpack", "url", "http", "ssh"):
            raise UnsafeConfigError(f"forbidden local git config key: {key}")
        if section == "credential":
            if key_lower != "credential.helper" or val != "":
                raise UnsafeConfigError(f"forbidden credential config key: {key}")
        elif section == "diff":
            if var in ("external", "command", "textconv"):
                raise UnsafeConfigError(f"forbidden diff driver config key: {key}")
        elif section == "merge":
            if var == "driver":
                raise UnsafeConfigError(f"forbidden merge driver config key: {key}")
        elif section == "submodule":
            if key_lower != "submodule.recurse" or not _is_git_false(val):
                raise UnsafeConfigError(f"forbidden submodule config key: {key}={val!r}")
        elif section == "protocol":
            if key_lower == "protocol.allow" and val.lower() == "never":
                continue
            if key_lower == "protocol.file.allow" and val.lower() == "always":
                continue
            raise UnsafeConfigError(f"forbidden protocol config key: {key}={val!r}")
        elif section == "remote":
            if var in ("uploadpack", "receivepack", "proxy"):
                raise UnsafeConfigError(f"forbidden remote helper config key: {key}")
            if len(parts) == 3 and parts[1] == "origin" and var == "url":
                origin_urls.append(val)
        elif section == "core":
            if var == "hookspath":
                if val not in (str(expected_hooks_dir), "/dev/null"):
                    raise UnsafeConfigError(f"untrusted core.hooksPath: {val!r}")
            elif var == "fsmonitor":
                if not _is_git_false(val):
                    raise UnsafeConfigError(f"core.fsmonitor must be disabled: {val!r}")
            elif var == "symlinks":
                if not _is_git_false(val):
                    raise UnsafeConfigError(f"core.symlinks must be disabled: {val!r}")
            elif var in ("sshcommand", "askpass", "gitproxy", "attributesfile", "excludesfile"):
                if not (var in ("attributesfile", "excludesfile") and val == "/dev/null"):
                    raise UnsafeConfigError(f"forbidden core config key: {key}")
            elif var == "pager" and val != "cat":
                raise UnsafeConfigError(f"forbidden core.pager: {val!r}")
            elif var == "editor" and not val.endswith("/false"):
                raise UnsafeConfigError(f"forbidden core.editor: {val!r}")

    if len(origin_urls) != 1:
        raise UnsafeConfigError(f"expected exactly one remote.origin.url, found {len(origin_urls)}")
    url = origin_urls[0]
    if url.startswith("-") or "://" in url:
        raise UnsafeConfigError(f"remote.origin.url must be local path: {url!r}")
    if Path(url).resolve() != expected_origin:
        raise UnsafeConfigError(
            f"remote.origin.url mismatch: {url!r} != {str(expected_origin)!r}"
        )


def read_file_nofollow(path: Path, *, max_bytes: int | None = None) -> bytes:
    """Read a regular file without following symlinks on the leaf."""
    flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0)
    try:
        fd = os.open(path, flags)
    except OSError as exc:
        if exc.errno == errno.ELOOP:
            raise UnsafeConfigError(f"refusing to follow symlink: {path}") from exc
        raise
    try:
        st = os.fstat(fd)
        if not stat.S_ISREG(st.st_mode):
            raise UnsafeConfigError(f"expected regular file, got mode {oct(st.st_mode)}: {path}")
        if max_bytes is not None and st.st_size > max_bytes:
            raise UnsafeTreeError(f"file exceeds {max_bytes} bytes: {path}")
        chunks: list[bytes] = []
        total = 0
        while True:
            chunk = os.read(fd, 65_536)
            if not chunk:
                break
            total += len(chunk)
            if max_bytes is not None and total > max_bytes:
                raise UnsafeTreeError(f"file exceeded {max_bytes} bytes while reading: {path}")
            chunks.append(chunk)
        return b"".join(chunks)
    finally:
        os.close(fd)


def sha256_file_nofollow(path: Path, *, max_bytes: int | None = None) -> tuple[str, int]:
    """Hash a regular file without following symlinks on the leaf."""
    flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0)
    try:
        fd = os.open(path, flags)
    except OSError as exc:
        if exc.errno == errno.ELOOP:
            raise UnsafeConfigError(f"refusing to follow symlink: {path}") from exc
        raise
    try:
        st = os.fstat(fd)
        if not stat.S_ISREG(st.st_mode):
            raise UnsafeConfigError(f"expected regular file, got mode {oct(st.st_mode)}: {path}")
        if max_bytes is not None and st.st_size > max_bytes:
            raise UnsafeTreeError(f"file exceeds {max_bytes} bytes: {path}")
        digest = hashlib.sha256()
        total = 0
        while True:
            chunk = os.read(fd, 65_536)
            if not chunk:
                break
            total += len(chunk)
            if max_bytes is not None and total > max_bytes:
                raise UnsafeTreeError(f"file exceeded {max_bytes} bytes while reading: {path}")
            digest.update(chunk)
        return digest.hexdigest(), total
    finally:
        os.close(fd)


def ensure_safe_subdir(root_dir: Path, rel_parts: Sequence[str], *, mode: int = 0o700) -> Path:
    """Create nested subdirectories under root_dir without ever traversing a symlink."""
    st = os.lstat(root_dir)
    if stat.S_ISLNK(st.st_mode) or not stat.S_ISDIR(st.st_mode):
        raise UnsafeConfigError(f"root directory is not a real directory: {root_dir}")
    current = root_dir
    for seg in rel_parts:
        if not seg or seg in (".", "..") or "/" in seg or "\\" in seg:
            raise UnsafeTreeError(f"unsafe directory segment: {seg!r}")
        current = current / seg
        try:
            seg_st = os.lstat(current)
        except FileNotFoundError:
            os.mkdir(current, mode)
        else:
            if stat.S_ISLNK(seg_st.st_mode) or not stat.S_ISDIR(seg_st.st_mode):
                raise UnsafeConfigError(f"non-directory or symlink in path: {current}")
    return current


def atomic_write_bytes(dst: Path, data: bytes, *, mode: int = 0o600) -> None:
    """Atomically write bytes to dst via a same-directory non-.md temp file and os.replace."""
    try:
        st = os.lstat(dst)
    except FileNotFoundError:
        pass
    else:
        if stat.S_ISLNK(st.st_mode) or not stat.S_ISREG(st.st_mode):
            raise UnsafeConfigError(f"refusing to replace non-regular target: {dst}")

    tmp_path = dst.parent / f".tmp-{secrets.token_hex(8)}.part"
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0)
    fd = os.open(tmp_path, flags, mode)
    try:
        view = memoryview(data)
        written = 0
        while written < len(view):
            written += os.write(fd, view[written:])
        os.close(fd)
        fd = -1
        os.chmod(tmp_path, mode)
        os.replace(tmp_path, dst)
    except BaseException:
        if fd >= 0:
            os.close(fd)
        try:
            os.unlink(tmp_path)
        except OSError:
            pass
        raise


def walk_tree_entries(
    base: Path,
    *,
    skip_top: frozenset[str] = frozenset(),
) -> tuple[set[str], set[str], set[str]]:
    """Walk base without following symlinks.

    Returns (regular_files, symlinks_or_specials, empty_dirs) as POSIX relative paths.
    """
    regular_files: set[str] = set()
    specials: set[str] = set()
    empty_dirs: set[str] = set()

    def _walk(cur: Path, prefix: str, is_root: bool) -> bool:
        has_any_child = False
        with os.scandir(cur) as it:
            for entry in it:
                name = entry.name
                if is_root and name in skip_top:
                    continue
                has_any_child = True
                rel = f"{prefix}/{name}" if prefix else name
                st = entry.stat(follow_symlinks=False)
                mode = st.st_mode
                if stat.S_ISLNK(mode):
                    specials.add(rel)
                elif stat.S_ISDIR(mode):
                    sub_has_child = _walk(cur / name, rel, False)
                    if not sub_has_child:
                        empty_dirs.add(rel)
                elif stat.S_ISREG(mode):
                    regular_files.add(rel)
                else:
                    specials.add(rel)
        return has_any_child

    _walk(base, "", True)
    return regular_files, specials, empty_dirs


def paths_overlap(a: Path, b: Path) -> bool:
    """Return True if resolved path a is equal to, inside, or an ancestor of b."""
    ra = a.resolve()
    rb = b.resolve()
    return ra == rb or ra in rb.parents or rb in ra.parents
