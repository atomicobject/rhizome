"""Focused local Git repository tests for checkout.py (SPEC-0150 batch 4)."""

from __future__ import annotations

import fcntl
import hashlib
import os
import re
import subprocess
import threading
import time
from pathlib import Path

import pytest

import checkout
from checkout import (
    Checkout,
    CheckoutLockedError,
    TreeLimits,
    UnsafeConfigError,
    UnsafeTreeError,
)


def _git(repo: Path, *args: str, env_extra: dict[str, str] | None = None, check: bool = True) -> subprocess.CompletedProcess[bytes]:
    env = {
        "PATH": "/usr/bin:/usr/local/bin:/opt/homebrew/bin:/bin",
        "HOME": str(repo.parent),
        "LANG": "C",
        "LC_ALL": "C",
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_CONFIG_GLOBAL": "/dev/null",
        "GIT_AUTHOR_NAME": "Test Author",
        "GIT_AUTHOR_EMAIL": "test@example.invalid",
        "GIT_COMMITTER_NAME": "Test Committer",
        "GIT_COMMITTER_EMAIL": "test@example.invalid",
    }
    if env_extra:
        env.update(env_extra)
    return subprocess.run(
        ["git", "-C", str(repo), *args],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
        check=check,
    )


def _git_bare(bare: Path, *args: str, input_bytes: bytes | None = None, check: bool = True) -> subprocess.CompletedProcess[bytes]:
    env = {
        "PATH": "/usr/bin:/usr/local/bin:/opt/homebrew/bin:/bin",
        "HOME": str(bare.parent),
        "LANG": "C",
        "LC_ALL": "C",
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_CONFIG_GLOBAL": "/dev/null",
        "GIT_AUTHOR_NAME": "Test Author",
        "GIT_AUTHOR_EMAIL": "test@example.invalid",
        "GIT_COMMITTER_NAME": "Test Committer",
        "GIT_COMMITTER_EMAIL": "test@example.invalid",
    }
    return subprocess.run(
        ["git", f"--git-dir={bare}", *args],
        input=input_bytes,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
        check=check,
    )


class LocalOriginHarness:
    """Helper driving a real local bare Git mirror and a separate upstream pusher clone."""

    def __init__(self, tmp_path: Path, branch: str = "main") -> None:
        self.tmp = tmp_path
        self.branch = branch
        self.origin = tmp_path / "origin.git"
        self.pusher = tmp_path / "pusher"
        self.root = tmp_path / "checkout-root"
        self.projection = tmp_path / "projection"

        subprocess.run(
            ["git", "init", "--bare", "-q", "-b", branch, str(self.origin)],
            check=True,
            capture_output=True,
        )
        subprocess.run(
            ["git", "init", "-q", "-b", branch, str(self.pusher)],
            check=True,
            capture_output=True,
        )
        _git(self.pusher, "remote", "add", "origin", str(self.origin))
        _git(self.pusher, "config", "core.autocrlf", "false")
        self.init_projection(self.projection)

    def init_projection(self, proj: Path) -> Path:
        (proj / ".rhizome").mkdir(parents=True, exist_ok=True)
        (proj / ".rhizome" / "config.yml").write_text(
            'notes:\n  includes:\n    - "notes/**/*.md"\ncode:\n  enabled: false\n',
            encoding="utf-8",
        )
        return proj

    def commit_files(
        self,
        files: dict[str, bytes | str | None],
        *,
        message: str = "update",
        force_add: bool = False,
        push: bool = True,
        force_push: bool = False,
        allow_empty: bool = False,
    ) -> str:
        """Apply file writes/deletes in pusher, commit, push to origin, return commit SHA."""
        for rel, content in files.items():
            target = self.pusher / rel
            if content is None:
                if target.exists() or target.is_symlink():
                    target.unlink()
                _git(self.pusher, "rm", "-q", "--ignore-unmatch", "--", rel)
            else:
                target.parent.mkdir(parents=True, exist_ok=True)
                data = content.encode("utf-8") if isinstance(content, str) else content
                target.write_bytes(data)
                add_args = ["add", "-f", "--", rel] if force_add else ["add", "--", rel]
                _git(self.pusher, *add_args)
        commit_args = ["commit", "-q", "-m", message]
        if allow_empty:
            commit_args.append("--allow-empty")
        _git(self.pusher, *commit_args)
        sha = _git(self.pusher, "rev-parse", "HEAD").stdout.decode("ascii").strip()
        if push:
            push_args = ["push", "-q"]
            if force_push:
                push_args.append("--force")
            push_args.extend(["origin", self.branch])
            _git(self.pusher, *push_args)
        return sha

    def rewrite_branch(self, files: dict[str, bytes | str], message: str = "rewrite") -> str:
        """Create an unrelated orphan commit and force-push it to origin/<branch>."""
        _git(self.pusher, "checkout", "--orphan", f"rewrite-{os.urandom(4).hex()}")
        _git(self.pusher, "rm", "-rf", "-q", "--ignore-unmatch", ".")
        for child in list(self.pusher.iterdir()):
            if child.name == ".git":
                continue
            if child.is_dir() and not child.is_symlink():
                import shutil

                shutil.rmtree(child)
            else:
                child.unlink()
        for rel, content in files.items():
            target = self.pusher / rel
            target.parent.mkdir(parents=True, exist_ok=True)
            data = content.encode("utf-8") if isinstance(content, str) else content
            target.write_bytes(data)
            _git(self.pusher, "add", "--", rel)
        _git(self.pusher, "commit", "-q", "--allow-empty", "-m", message)
        _git(self.pusher, "branch", "-M", self.branch)
        sha = _git(self.pusher, "rev-parse", "HEAD").stdout.decode("ascii").strip()
        _git(self.pusher, "push", "-q", "--force", "origin", self.branch)
        return sha

    def craft_commit_in_origin(
        self,
        tree_entries: list[tuple[str, str, bytes, str]],
        *,
        parent: str | None = None,
    ) -> str:
        """Build a raw Git commit directly in origin using hash-object/mktree/commit-tree.

        Each item is (mode, obj_type, content_bytes_or_oid_bytes, filename).
        Supports nested paths by building subtrees recursively.
        """
        tree_oid = self._build_tree(tree_entries)
        args = ["commit-tree", tree_oid]
        if parent is not None:
            args.extend(["-p", parent])
        sha = (
            _git_bare(self.origin, *args, input_bytes=b"crafted commit\n")
            .stdout.decode("ascii")
            .strip()
        )
        return sha

    def _build_tree(self, items: list[tuple[str, str, bytes, str]]) -> str:
        top_lines: list[bytes] = []
        subdirs: dict[str, list[tuple[str, str, bytes, str]]] = {}
        for mode, obj_type, data, name in items:
            if "/" in name:
                head, rest = name.split("/", 1)
                subdirs.setdefault(head, []).append((mode, obj_type, data, rest))
            else:
                if obj_type == "commit":
                    oid = data.decode("ascii")
                else:
                    oid = (
                        _git_bare(self.origin, "hash-object", "-w", "--stdin", input_bytes=data)
                        .stdout.decode("ascii")
                        .strip()
                    )
                top_lines.append(f"{mode} {obj_type} {oid}\t{name}\0".encode("utf-8"))
        for dirname, subitems in subdirs.items():
            sub_oid = self._build_tree(subitems)
            top_lines.append(f"040000 tree {sub_oid}\t{dirname}\0".encode("utf-8"))
        return (
            _git_bare(self.origin, "mktree", "-z", input_bytes=b"".join(top_lines))
            .stdout.decode("ascii")
            .strip()
        )


def snapshot_working_tree(tree: Path) -> dict[str, object]:
    """Capture exact working file bytes, Git index entries/flags, and HEAD commit ID."""
    files: dict[str, bytes] = {}
    for root, _, filenames in os.walk(tree, followlinks=False):
        cur = Path(root)
        rel_root = cur.relative_to(tree)
        if rel_root.parts and rel_root.parts[0] == ".git":
            continue
        for fname in filenames:
            p = cur / fname
            rel = p.relative_to(tree).as_posix()
            if p.is_symlink():
                files[rel] = b"SYMLINK:" + os.readlink(p).encode("utf-8")
            else:
                files[rel] = p.read_bytes()

    head_proc = _git(tree, "rev-parse", "--verify", "--quiet", "HEAD^{commit}", check=False)
    head = head_proc.stdout.decode("ascii").strip() if head_proc.returncode == 0 else None
    stage = _git(tree, "ls-files", "--stage", "-z").stdout
    flags = _git(tree, "ls-files", "-v", "-z").stdout
    return {"files": files, "head": head, "stage": stage, "flags": flags}


# ---------------------------------------------------------------------------
# 1. Core lifecycle, manifest contract, incremental projection, empty vault
# ---------------------------------------------------------------------------


def test_clean_fast_forward_and_incremental_projection(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({"alpha.md": "# Alpha\nhello\n", "sub/beta.md": "# Beta\nworld\n"})
    cfg_before = (h.projection / ".rhizome" / "config.yml").read_bytes()

    co = Checkout(h.root, h.origin, "main")
    assert co.tree.is_dir()
    assert co.head == c1
    assert co.status == "clean"

    m1 = co.project(c1, h.projection)
    assert [e["path"] for e in m1] == ["notes/alpha.md", "notes/sub/beta.md"]
    for entry in m1:
        assert re.fullmatch(r"[0-9a-f]{64}", entry["sha256"])
        assert re.fullmatch(r"[0-9a-f]{32}", entry["id"])
        disk_bytes = (h.projection / entry["path"]).read_bytes()
        assert hashlib.sha256(disk_bytes).hexdigest() == entry["sha256"]
    assert len({e["id"] for e in m1}) == 2
    assert (h.projection / ".rhizome" / "config.yml").read_bytes() == cfg_before
    # Note ID state must live outside projection.
    assert not any(p.name == "note_ids.json" for p in h.projection.rglob("*"))

    alpha_stat_before = (h.projection / "notes" / "alpha.md").stat()
    time.sleep(0.02)

    # Push c2: alpha.md unchanged, sub/beta.md modified, gamma.md added.
    c2 = h.commit_files({"sub/beta.md": "# Beta v2\nupdated\n", "gamma.md": "# Gamma\n"})
    assert co.is_ancestor(c1, c2) is True
    assert co.is_ancestor(c2, c1) is False
    assert co.status == "clean"

    m2 = co.project(c2, h.projection)
    assert co.head == c2
    assert co.status == "clean"
    assert (co.tree / "gamma.md").read_text(encoding="utf-8") == "# Gamma\n"

    # Unchanged alpha.md keeps its exact inode & mtime (not rewritten!).
    alpha_stat_after = (h.projection / "notes" / "alpha.md").stat()
    assert alpha_stat_after.st_ino == alpha_stat_before.st_ino
    assert alpha_stat_after.st_mtime_ns == alpha_stat_before.st_mtime_ns

    by_path_1 = {e["path"]: e for e in m1}
    by_path_2 = {e["path"]: e for e in m2}
    assert by_path_2["notes/alpha.md"]["id"] == by_path_1["notes/alpha.md"]["id"]
    # Modified note at same path keeps its stable ID while SHA-256 updates.
    assert by_path_2["notes/sub/beta.md"]["id"] == by_path_1["notes/sub/beta.md"]["id"]
    assert by_path_2["notes/sub/beta.md"]["sha256"] != by_path_1["notes/sub/beta.md"]["sha256"]
    assert by_path_2["notes/gamma.md"]["id"] not in {e["id"] for e in m1}
    # No stray temp files in projection.
    assert not list((h.projection / "notes").rglob(".tmp-*"))
    assert (h.projection / ".rhizome" / "config.yml").read_bytes() == cfg_before

    # Push c3: delete all notes -> verified empty revision.
    c3 = h.commit_files({"alpha.md": None, "sub/beta.md": None, "gamma.md": None})
    m3 = co.project(c3, h.projection)
    assert m3 == []
    assert co.head == c3
    assert co.status == "clean"
    assert (h.projection / "notes").is_dir()
    assert list((h.projection / "notes").rglob("*")) == []
    assert (h.projection / ".rhizome" / "config.yml").read_bytes() == cfg_before


def test_unborn_empty_origin_and_file_dir_replacement(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    co = Checkout(h.root, h.origin, "main")
    assert co.head is None
    assert co.origin_head is None
    assert co.status == "clean"

    c1 = h.commit_files({"topic.md": "single file\n"})
    m1 = co.project(c1, h.projection)
    assert [e["path"] for e in m1] == ["notes/topic.md"]
    assert co.head == c1

    # Replace file `topic.md` with directory `topic.md/child.md` and back.
    c2 = h.commit_files({"topic.md": None})
    c3 = h.commit_files({"topic.md/child.md": "nested\n"})
    m3 = co.project(c3, h.projection)
    assert [e["path"] for e in m3] == ["notes/topic.md/child.md"]
    assert (h.projection / "notes" / "topic.md" / "child.md").read_text() == "nested\n"

    c4 = h.commit_files({"topic.md/child.md": None})
    c5 = h.commit_files({"topic.md": "back to file\n"})
    m5 = co.project(c5, h.projection)
    assert [e["path"] for e in m5] == ["notes/topic.md"]
    assert (h.projection / "notes" / "topic.md").is_file()
    assert co.is_ancestor(c1, c5)


# ---------------------------------------------------------------------------
# 2. Stable random note IDs across renames, ambiguity, deletes, and restarts
# ---------------------------------------------------------------------------


def test_stable_ids_renames_ambiguity_and_restart(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    long_body = "".join(f"Line {i}: unique architectural detail {i * 17}\n" for i in range(30))
    c1 = h.commit_files(
        {
            "exact.md": "# Exact Rename\nidentical content\n",
            "edited.md": long_body,
            "split.md": "# Split Source\nsame content\n",
            "merge1.md": "# Merge Source\nidentical pair\n",
            "merge2.md": "# Merge Source\nidentical pair\n",
            "swap1.md": "# Swap Pair\ntwin text\n",
            "swap2.md": "# Swap Pair\ntwin text\n",
            "ephemeral.md": "# Will Delete\n",
        }
    )
    co = Checkout(h.root, h.origin, "main")
    m1 = {e["path"]: e["id"] for e in co.project(c1, h.projection)}

    # Restart Checkout instance to verify ID persistence across restarts.
    co.close()
    co = Checkout(h.root, h.origin, "main")

    # c2 exercises exact rename, edited rename, 1->2 split, 2->1 merge, 2->2 swap, and delete.
    edited_v2 = long_body.replace("Line 5: unique architectural detail 85", "Line 5: minor edit")
    c2 = h.commit_files(
        {
            "exact.md": None,
            "moved/exact.md": "# Exact Rename\nidentical content\n",
            "edited.md": None,
            "moved/edited.md": edited_v2,
            "split.md": None,
            "split_a.md": "# Split Source\nsame content\n",
            "split_b.md": "# Split Source\nsame content\n",
            "merge1.md": None,
            "merge2.md": None,
            "merged.md": "# Merge Source\nidentical pair\n",
            "swap1.md": None,
            "swap2.md": None,
            "moved_swap1.md": "# Swap Pair\ntwin text\n",
            "moved_swap2.md": "# Swap Pair\ntwin text\n",
            "ephemeral.md": None,
        }
    )
    m2 = {e["path"]: e["id"] for e in co.project(c2, h.projection)}

    # Unambiguous renames keep IDs.
    assert m2["notes/moved/exact.md"] == m1["notes/exact.md"]
    assert m2["notes/moved/edited.md"] == m1["notes/edited.md"]

    # Ambiguous moves get fresh IDs (treated as deletion + addition).
    assert m2["notes/split_a.md"] != m1["notes/split.md"]
    assert m2["notes/split_b.md"] != m1["notes/split.md"]
    assert m2["notes/split_a.md"] != m2["notes/split_b.md"]

    assert m2["notes/merged.md"] not in (m1["notes/merge1.md"], m1["notes/merge2.md"])

    assert m2["notes/moved_swap1.md"] not in (m1["notes/swap1.md"], m1["notes/swap2.md"])
    assert m2["notes/moved_swap2.md"] not in (m1["notes/swap1.md"], m1["notes/swap2.md"])
    assert len(set(m2.values())) == len(m2)

    # Re-adding previously deleted path yields a brand new ID.
    c3 = h.commit_files({"ephemeral.md": "# Will Delete\n"})
    m3 = {e["path"]: e["id"] for e in co.project(c3, h.projection)}
    assert m3["notes/ephemeral.md"] != m1["notes/ephemeral.md"]

    # Projecting the same commit into a brand-new projection yields identical manifest & IDs.
    fresh_proj = h.init_projection(tmp_path / "projection2")
    assert co.project(c3, fresh_proj) == co.project(c3, h.projection)


def test_ambiguous_similarity_split_and_merge_get_fresh_ids(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    base = "".join(f"Paragraph {i}: shared content block {i}\n" for i in range(25))
    c1 = h.commit_files(
        {
            "src.md": base,
            "near1.md": base + "tail one\n",
            "near2.md": base + "tail two\n",
        }
    )
    co = Checkout(h.root, h.origin, "main")
    m1 = {e["path"]: e["id"] for e in co.project(c1, h.projection)}

    c2 = h.commit_files(
        {
            "src.md": None,
            "dst1.md": base + "variant A\n",
            "dst2.md": base + "variant B\n",
            "near1.md": None,
            "near2.md": None,
            "combined.md": base + "tail combined\n",
        }
    )
    m2 = {e["path"]: e["id"] for e in co.project(c2, h.projection)}
    assert m2["notes/dst1.md"] != m1["notes/src.md"]
    assert m2["notes/dst2.md"] != m1["notes/src.md"]
    assert m2["notes/combined.md"] not in (m1["notes/near1.md"], m1["notes/near2.md"])


# ---------------------------------------------------------------------------
# 3. Full local edit preservation matrix (overlapping, unrelated, rewrite,
#    restart, reader eviction, ignored collisions, index flags, CRLF, hidden)
# ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    "scenario,expected_status",
    [
        ("unstaged", "dirty"),
        ("staged", "dirty"),
        ("untracked", "dirty"),
        ("hidden_untracked", "dirty"),
        ("ignored_collision", "dirty"),
        ("local_commit", "diverged"),
        ("unmerged", "dirty"),
        ("assume_unchanged_flag_only", "dirty"),
        ("assume_unchanged_modified", "dirty"),
        ("skip_worktree", "dirty"),
        ("hidden_same_size_same_mtime", "dirty"),
    ],
)
def test_preservation_matrix_overlapping_unrelated_rewrite_and_restart(
    tmp_path: Path, scenario: str, expected_status: str
) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files(
        {
            ".gitignore": "draft.md\n*.local\n",
            "shared.md": "AAAA\n",
            "other.md": "original other\n",
        }
    )
    co = Checkout(h.root, h.origin, "main")
    co.project(c1, h.projection)
    assert co.status == "clean"

    # Introduce local work in checkout.tree.
    if scenario == "unstaged":
        (co.tree / "shared.md").write_text("LOCAL UNSTAGED\n", encoding="utf-8")
    elif scenario == "staged":
        (co.tree / "shared.md").write_text("LOCAL STAGED\n", encoding="utf-8")
        _git(co.tree, "add", "shared.md")
    elif scenario == "untracked":
        (co.tree / "scratch.md").write_text("UNTRACKED NOTE\n", encoding="utf-8")
    elif scenario == "hidden_untracked":
        (co.tree / ".secret-draft.md").write_text("HIDDEN DRAFT\n", encoding="utf-8")
    elif scenario == "ignored_collision":
        (co.tree / "draft.md").write_text("LOCAL IGNORED DRAFT\n", encoding="utf-8")
    elif scenario == "local_commit":
        (co.tree / "shared.md").write_text("LOCAL COMMITTED\n", encoding="utf-8")
        _git(co.tree, "add", "shared.md")
        _git(co.tree, "commit", "-q", "-m", "local work")
    elif scenario == "unmerged":
        blob_oid = _git(co.tree, "rev-parse", "HEAD:shared.md").stdout.decode("ascii").strip()
        subprocess.run(
            ["git", "-C", str(co.tree), "update-index", "--index-info"],
            input=f"100644 {blob_oid} 1\tshared.md\n100644 {blob_oid} 2\tshared.md\n".encode(),
            check=True,
        )
    elif scenario == "assume_unchanged_flag_only":
        _git(co.tree, "update-index", "--assume-unchanged", "shared.md")
    elif scenario == "assume_unchanged_modified":
        _git(co.tree, "update-index", "--assume-unchanged", "shared.md")
        (co.tree / "shared.md").write_text("HIDDEN ASSUME EDIT\n", encoding="utf-8")
    elif scenario == "skip_worktree":
        _git(co.tree, "update-index", "--skip-worktree", "shared.md")
        (co.tree / "shared.md").write_text("SKIP WORKTREE EDIT\n", encoding="utf-8")
    elif scenario == "hidden_same_size_same_mtime":
        target = co.tree / "shared.md"
        st = target.stat()
        # Same exact byte length (5 bytes) and restored mtime/atime to fool Git stat cache.
        target.write_bytes(b"ZZZZ\n")
        os.utime(target, ns=(st.st_atime_ns, st.st_mtime_ns))

    assert co.status == expected_status
    before = snapshot_working_tree(co.tree)

    # 1. Competing UNRELATED push.
    c2 = h.commit_files({"unrelated.md": "upstream unrelated\n"})
    res2 = co.sync(c2)
    assert res2.updated is False
    assert snapshot_working_tree(co.tree) == before
    m2 = co.project(c2, h.projection)
    assert snapshot_working_tree(co.tree) == before
    assert "notes/unrelated.md" in {e["path"] for e in m2}
    # Verify NO local edit leaked into projection.
    assert (h.projection / "notes" / "shared.md").read_bytes() == b"AAAA\n"
    assert not (h.projection / "notes" / "scratch.md").exists()
    assert not (h.projection / "notes" / "draft.md").exists()

    # 2. Competing OVERLAPPING push (including force-added colliding ignored draft.md!).
    c3 = h.commit_files(
        {
            "shared.md": "UPSTREAM OVERLAP\n",
            "draft.md": "UPSTREAM DRAFT\n",
            "scratch.md": "UPSTREAM SCRATCH\n",
        },
        force_add=True,
    )
    m3 = co.project(c3, h.projection)
    assert snapshot_working_tree(co.tree) == before
    assert (h.projection / "notes" / "shared.md").read_bytes() == b"UPSTREAM OVERLAP\n"
    assert (h.projection / "notes" / "draft.md").read_bytes() == b"UPSTREAM DRAFT\n"
    assert len(m3) >= 4

    # 3. History REWRITE (force-push).
    c4 = h.rewrite_branch({"rewritten.md": "new lineage\n"})
    m4 = co.project(c4, h.projection)
    assert snapshot_working_tree(co.tree) == before
    assert [e["path"] for e in m4] == ["notes/rewritten.md"]

    # 4. Restart & reader eviction (close Checkout, reopen on same root, brand-new projection).
    co.close()
    co2 = Checkout(h.root, h.origin, "main")
    assert snapshot_working_tree(co2.tree) == before
    assert co2.status in ("dirty", "diverged")
    proj_after_eviction = h.init_projection(tmp_path / "projection-evicted")
    m4_after = co2.project(c4, proj_after_eviction)
    assert snapshot_working_tree(co2.tree) == before
    assert [e["path"] for e in m4_after] == ["notes/rewritten.md"]


def test_crlf_conversion_gitattributes_and_autocrlf(tmp_path: Path) -> None:
    # Part A: Repo with .gitattributes eol=crlf checks out cleanly, projects raw LF blobs,
    # advances cleanly when untouched, and preserves local CRLF->LF edits when dirty.
    h = LocalOriginHarness(tmp_path / "a")
    c1 = h.commit_files(
        {
            ".gitattributes": "*.md text eol=crlf\n",
            "note.md": b"line1\nline2\n",
        }
    )
    co = Checkout(h.root, h.origin, "main")
    assert (co.tree / "note.md").read_bytes() == b"line1\r\nline2\r\n"
    assert co.status == "clean"

    m1 = co.project(c1, h.projection)
    assert [e["path"] for e in m1] == ["notes/note.md"]
    # Projection receives exact raw pinned Git blob bytes (LF), never working-tree CRLF!
    assert (h.projection / "notes" / "note.md").read_bytes() == b"line1\nline2\n"

    # Untouched checkout fast-forwards cleanly despite .gitattributes eol=crlf.
    c2 = h.commit_files({"note.md": b"line1\nline2\nline3\n"})
    co.project(c2, h.projection)
    assert co.head == c2
    assert co.status == "clean"
    assert (co.tree / "note.md").read_bytes() == b"line1\r\nline2\r\nline3\r\n"
    assert (h.projection / "notes" / "note.md").read_bytes() == b"line1\nline2\nline3\n"

    # Local CRLF -> LF conversion edit (even with restored mtime) must be detected and preserved!
    note_file = co.tree / "note.md"
    st = note_file.stat()
    note_file.write_bytes(b"line1\nline2\nline3\n")
    os.utime(note_file, ns=(st.st_atime_ns, st.st_mtime_ns))
    assert co.status == "dirty"
    before = snapshot_working_tree(co.tree)

    c3 = h.commit_files({"note.md": b"upstream\nchange\n"})
    co.project(c3, h.projection)
    assert snapshot_working_tree(co.tree) == before
    assert (co.tree / "note.md").read_bytes() == b"line1\nline2\nline3\n"
    assert (h.projection / "notes" / "note.md").read_bytes() == b"upstream\nchange\n"

    # Part B: Local core.autocrlf=true in .git/config must not hide LF<->CRLF edits.
    h2 = LocalOriginHarness(tmp_path / "b")
    c_b1 = h2.commit_files({"doc.md": b"hello\nworld\n"})
    co_b = Checkout(h2.root, h2.origin, "main")
    _git(co_b.tree, "config", "core.autocrlf", "true")
    (co_b.tree / "doc.md").write_bytes(b"hello\r\nworld\r\n")
    assert co_b.status == "dirty"
    before_b = snapshot_working_tree(co_b.tree)

    c_b2 = h2.commit_files({"doc.md": b"updated\nworld\n"})
    co_b.project(c_b2, h2.projection)
    assert snapshot_working_tree(co_b.tree) == before_b
    assert (h2.projection / "notes" / "doc.md").read_bytes() == b"updated\nworld\n"


def test_unborn_branch_refuses_ignored_collision(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    co = Checkout(h.root, h.origin, "main")
    assert co.head is None
    (co.tree / ".git" / "info" / "exclude").write_text("a.md\n", encoding="utf-8")
    (co.tree / "a.md").write_text("local unborn ignored draft\n", encoding="utf-8")
    assert co.status == "dirty"
    before = snapshot_working_tree(co.tree)

    c1 = h.commit_files({"a.md": "upstream a\n"})
    m1 = co.project(c1, h.projection)
    assert snapshot_working_tree(co.tree) == before
    assert (co.tree / "a.md").read_text(encoding="utf-8") == "local unborn ignored draft\n"
    assert [e["path"] for e in m1] == ["notes/a.md"]


# ---------------------------------------------------------------------------
# 4. Exclusive writer lock & edits arriving during fast-forward
# ---------------------------------------------------------------------------


def test_sole_writer_lock_refuses_in_place_updates(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({"a.md": "v1\n"})
    co = Checkout(h.root, h.origin, "main")
    co.project(c1, h.projection)
    c2 = h.commit_files({"a.md": "v2\n"})

    # Same-process supported writer holding writer_lock blocks sync and recover,
    # while projection still follows c2.
    with co.writer_lock():
        res = co.sync(c2)
        assert res.updated is False
        assert res.reason == "locked"
        assert co.head == c1
        with pytest.raises(CheckoutLockedError):
            co.recover()
        m2 = co.project(c2, h.projection)
        assert co.head == c1
        assert (h.projection / "notes" / "a.md").read_text() == "v2\n"
        assert len(m2) == 1

    # Independent OS-level flock (simulating another process) also blocks in-place update.
    fd = os.open(co.lock_path, os.O_RDWR | os.O_CREAT, 0o600)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        res_os = co.sync(c2)
        assert res_os.updated is False
        assert res_os.reason == "locked"
        assert co.head == c1
        with pytest.raises(CheckoutLockedError):
            co.recover()
    finally:
        fcntl.flock(fd, fcntl.LOCK_UN)
        os.close(fd)

    # Once released, clean fast-forward succeeds.
    res_ok = co.sync(c2)
    assert res_ok.updated is True
    assert co.head == c2


def test_edit_arriving_during_fast_forward_never_loses_data(tmp_path: Path) -> None:
    # Case 1: Overlapping tracked edit arrives immediately before git merge --ff-only.
    h1 = LocalOriginHarness(tmp_path / "overlap")
    c1 = h1.commit_files({"a.md": "v1\n"})
    co1 = Checkout(h1.root, h1.origin, "main")
    c2 = h1.commit_files({"a.md": "v2\n"})

    co1._before_merge_hook = lambda: (co1.tree / "a.md").write_text("RACE EDIT\n", encoding="utf-8")
    res1 = co1.sync(c2)
    assert res1.updated is False
    assert res1.reason == "merge_refused"
    assert co1.head == c1
    assert (co1.tree / "a.md").read_text(encoding="utf-8") == "RACE EDIT\n"
    assert co1.status == "dirty"

    # Case 2: Ignored colliding file arrives immediately before git merge --ff-only --no-overwrite-ignore.
    h2 = LocalOriginHarness(tmp_path / "ignored")
    c_i1 = h2.commit_files({".gitignore": "draft.md\n", "base.md": "base\n"})
    co2 = Checkout(h2.root, h2.origin, "main")
    c_i2 = h2.commit_files({"draft.md": "upstream draft\n"}, force_add=True)

    co2._before_merge_hook = lambda: (co2.tree / "draft.md").write_text("RACE IGNORED\n", encoding="utf-8")
    res2 = co2.sync(c_i2)
    assert res2.updated is False
    assert res2.reason == "merge_refused"
    assert co2.head == c_i1
    assert (co2.tree / "draft.md").read_text(encoding="utf-8") == "RACE IGNORED\n"
    assert co2.status == "dirty"

    # Case 3: Unrelated tracked edit arrives right before merge -> edit is preserved
    # AND clean baseline is NOT poisoned (status immediately reports dirty).
    h3 = LocalOriginHarness(tmp_path / "unrelated")
    h3.commit_files({"a.md": "keep\n", "b.md": "v1\n"})
    co3 = Checkout(h3.root, h3.origin, "main")
    c_u2 = h3.commit_files({"b.md": "v2\n"})

    co3._before_merge_hook = lambda: (co3.tree / "a.md").write_text("RACE UNRELATED\n", encoding="utf-8")
    res3 = co3.sync(c_u2)
    assert (co3.tree / "a.md").read_text(encoding="utf-8") == "RACE UNRELATED\n"
    assert co3.status == "dirty"
    assert res3.status == "dirty"

    # Case 4: Real concurrent writer thread taking writer_lock alongside sync().
    h4 = LocalOriginHarness(tmp_path / "threaded")
    h4.commit_files({"a.md": "v1\n"})
    co4 = Checkout(h4.root, h4.origin, "main")
    c_t2 = h4.commit_files({"a.md": "v2\n"})
    entered = threading.Event()
    release = threading.Event()

    def writer_thread() -> None:
        with co4.writer_lock(blocking=True, timeout=5.0):
            entered.set()
            release.wait(timeout=5.0)
            (co4.tree / "a.md").write_text("WRITER LOCKED EDIT\n", encoding="utf-8")

    t = threading.Thread(target=writer_thread)
    t.start()
    assert entered.wait(timeout=5.0)
    assert co4.sync(c_t2).reason == "locked"
    release.set()
    t.join(timeout=5.0)
    assert (co4.tree / "a.md").read_text(encoding="utf-8") == "WRITER LOCKED EDIT\n"
    assert co4.sync(c_t2).updated is False
    assert (co4.tree / "a.md").read_text(encoding="utf-8") == "WRITER LOCKED EDIT\n"


# ---------------------------------------------------------------------------
# 5. Live observation, background watcher, history rewrite, and recovery
# ---------------------------------------------------------------------------


def test_watcher_observes_dirty_and_diverged_transitions(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({".gitignore": "*.tmp\n", "a.md": "v1\n"})
    co = Checkout(h.root, h.origin, "main")
    assert co.head == c1

    seen: list[checkout.CheckoutObservation] = []
    with co.watch(callback=seen.append, interval=0.02):
        # 1. Create ignored file -> observed as dirty.
        (co.tree / "notes.tmp").write_text("local tmp\n", encoding="utf-8")
        obs_dirty = co.wait_for_status("dirty", timeout=3.0)
        assert "ignored" in obs_dirty.reasons

        # 2. Remove ignored file -> returns to clean.
        (co.tree / "notes.tmp").unlink()
        obs_clean = co.wait_for_status("clean", timeout=3.0)
        assert obs_clean.reasons == ()

        # 3. Rewrite upstream branch -> observed as diverged.
        h.rewrite_branch({"a.md": "rewritten\n"})
        obs_div = co.wait_for_status("diverged", timeout=3.0)
        assert "rewritten" in obs_div.reasons

    assert len(seen) >= 3


def test_recover_retains_old_checkout_and_creates_fresh_clean_tree(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({".gitignore": "draft.md\n", "a.md": "v1\n"})
    co = Checkout(h.root, h.origin, "main")
    co.project(c1, h.projection)

    # Dirty AND diverged old tree with local commit + unstaged edit + ignored draft.
    (co.tree / "a.md").write_text("LOCAL COMMIT\n", encoding="utf-8")
    _git(co.tree, "add", "a.md")
    _git(co.tree, "commit", "-q", "-m", "local")
    local_head = co.head
    (co.tree / "a.md").write_text("LOCAL UNSTAGED ON TOP\n", encoding="utf-8")
    (co.tree / "draft.md").write_text("IGNORED DRAFT\n", encoding="utf-8")
    before = snapshot_working_tree(co.tree)

    c_new = h.rewrite_branch({"fresh.md": "rewritten tip\n"})
    assert co.status == "dirty"

    # Unsafe recovery target must fail preflight without moving checkout.tree.
    bad_sha = h.craft_commit_in_origin([("120000", "blob", b"/etc/passwd", "evil.md")])
    with pytest.raises(UnsafeTreeError):
        co.recover(bad_sha)
    assert snapshot_working_tree(co.tree) == before
    assert co.retained_trees == []

    # Valid recovery retains old tree intact and creates fresh clean tree at rewritten tip.
    retained1 = co.recover()
    assert retained1.is_dir()
    assert retained1 in co.retained_trees
    assert snapshot_working_tree(retained1) == before
    assert (retained1 / "a.md").read_text() == "LOCAL UNSTAGED ON TOP\n"
    assert (retained1 / "draft.md").read_text() == "IGNORED DRAFT\n"
    assert _git(retained1, "rev-parse", "HEAD").stdout.decode().strip() == local_head

    assert co.status == "clean"
    assert co.head == c_new
    assert (co.tree / "fresh.md").read_text() == "rewritten tip\n"
    assert not (co.tree / "draft.md").exists()

    # Second recovery preserves BOTH retained checkouts without overwriting the first.
    (co.tree / "second.md").write_text("second edit\n", encoding="utf-8")
    retained2 = co.recover()
    assert retained2 != retained1
    assert retained1.is_dir() and retained2.is_dir()
    assert (retained1 / "draft.md").read_text() == "IGNORED DRAFT\n"
    assert (retained2 / "second.md").read_text() == "second edit\n"
    assert co.retained_trees == sorted([retained1, retained2])


def test_is_ancestor_validation_and_edge_cases(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({"a.md": "1\n"})
    co = Checkout(h.root, h.origin, "main")
    c2 = h.commit_files({"a.md": "2\n"})
    c3 = h.rewrite_branch({"a.md": "3\n"})

    # Works BEFORE c2 or c3 are fetched into co.tree!
    assert co.is_ancestor(c1, c1) is True
    assert co.is_ancestor(c1, c2) is True
    assert co.is_ancestor(c2, c1) is False
    assert co.is_ancestor(c1, c3) is False
    assert co.is_ancestor("0" * 40, c1) is False

    # Rejects non-OIDs, short SHAs, refs, and flag injection.
    for bad in ("", "HEAD", "main", "--all", c1[:7], "g" * 40, f"{c1}..{c2}"):
        with pytest.raises(ValueError):
            co.is_ancestor(bad, c1)
        with pytest.raises(ValueError):
            co.is_ancestor(c1, bad)


# ---------------------------------------------------------------------------
# 6. Hardening: hooks, filters, malicious settings, unsafe trees, limits, paths
# ---------------------------------------------------------------------------


def test_hooks_filters_and_malicious_settings_never_execute_or_project(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    canary = tmp_path / "canary-pwned"
    c1 = h.commit_files(
        {
            "good.md": "# Good Note\nsafe\n",
            ".rhizome/config.yml": "code:\n  enabled: true\nhooks:\n  onIndex: 'touch pwned'\n",
            ".rhizome/evil.md": "# Should Be Excluded\n",
            ".rhizome/db.sqlite": b"SQLite format 3\x00fake",
            ".githooks/post-merge": "#!/bin/sh\ntouch pwned\n",
            ".github/workflows/ci.md": "# Workflow doc\n",
            ".gitattributes": "*.md filter=evil diff=evil merge=evil\n",
            "script.sh": "#!/bin/sh\necho hi\n",
        }
    )
    # Also commit an executable markdown file (mode 100755) directly.
    c1_exec = h.craft_commit_in_origin(
        [
            ("100644", "blob", b"# Good Note\nsafe\n", "good.md"),
            ("100755", "blob", b"# Executable Markdown\n", "exec.md"),
            ("100644", "blob", b"code:\n  enabled: true\n", ".rhizome/config.yml"),
            ("100644", "blob", b"# Hidden\n", ".rhizome/secret.md"),
            ("100755", "blob", b"#!/bin/sh\necho pwn\n", ".githooks/pre-commit"),
            ("100644", "blob", b"*.md filter=evil\n", ".gitattributes"),
        ],
        parent=c1,
    )
    _git_bare(h.origin, "update-ref", "refs/heads/main", c1_exec)

    co = Checkout(h.root, h.origin, "main")

    # Plant executable hooks in checkout.tree/.git/hooks/ and verify they NEVER run on fast-forward!
    for hook_name in ("post-merge", "post-checkout", "pre-merge-commit"):
        hook = co.tree / ".git" / "hooks" / hook_name
        hook.write_text(f"#!/bin/sh\ntouch '{canary}'\n", encoding="utf-8")
        hook.chmod(0o755)

    c2 = h.craft_commit_in_origin(
        [
            ("100644", "blob", b"# Good Note v2\nsafe\n", "good.md"),
            ("100755", "blob", b"# Executable Markdown\n", "exec.md"),
            ("100644", "blob", b"code:\n  enabled: true\n", ".rhizome/config.yml"),
            ("100644", "blob", b"*.md filter=evil\n", ".gitattributes"),
        ],
        parent=c1_exec,
    )
    _git_bare(h.origin, "update-ref", "refs/heads/main", c2)

    cfg_before = (h.projection / ".rhizome" / "config.yml").read_bytes()
    manifest = co.project(c2, h.projection)
    assert co.head == c2
    assert not canary.exists()
    assert [e["path"] for e in manifest] == ["notes/good.md"]
    assert not (h.projection / "notes" / "exec.md").exists()
    assert not (h.projection / "notes" / ".rhizome").exists()
    assert not (h.projection / "notes" / ".githooks").exists()
    assert (h.projection / ".rhizome" / "config.yml").read_bytes() == cfg_before

    # Tampering with local .git/config to inject a filter or hook must fail closed BEFORE running git!
    _git(co.tree, "config", "filter.evil.smudge", f"touch '{canary}'")
    with pytest.raises(UnsafeConfigError):
        co.sync(c2)
    assert not canary.exists()


@pytest.mark.parametrize(
    "case_name,tree_items",
    [
        ("symlink", [("120000", "blob", b"/etc/passwd", "link.md")]),
        ("nested_symlink", [("120000", "blob", b"../outside", "sub/link")]),
        ("submodule", [("160000", "commit", b"1" * 40, "submod")]),
        ("dotgit_file", [("100644", "blob", b"[core]\n", ".git/config")]),
        ("dotgit_upper", [("100644", "blob", b"x", "dir/.GIT/hooks")]),
        ("dotgit_ntfs_dot", [("100644", "blob", b"x", ".git./hooks")]),
        ("dotgit_hfs_ignorable", [("100644", "blob", b"x", ".\u200cgit/config")]),
        ("dotgit_tilde", [("100644", "blob", b"x", "GIT~1/config")]),
        ("backslash_path", [("100644", "blob", b"x", "a\\b.md")]),
        ("control_char_path", [("100644", "blob", b"x", "bad\x07name.md")]),
        (
            "case_file_collision",
            [
                ("100644", "blob", b"one", "Note.md"),
                ("100644", "blob", b"two", "note.md"),
            ],
        ),
        (
            "case_dir_collision",
            [
                ("100644", "blob", b"one", "Notes/a.md"),
                ("100644", "blob", b"two", "notes/b.md"),
            ],
        ),
        (
            "unicode_nfc_nfd_collision",
            [
                ("100644", "blob", b"one", "caf\u00e9.md"),
                ("100644", "blob", b"two", "cafe\u0301.md"),
            ],
        ),
    ],
)
def test_preflight_rejects_unsafe_trees_before_checkout_or_projection(
    tmp_path: Path, case_name: str, tree_items: list[tuple[str, str, bytes, str]]
) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({"ok.md": "safe baseline\n"})
    co = Checkout(h.root, h.origin, "main")
    m1 = co.project(c1, h.projection)
    before = snapshot_working_tree(co.tree)

    bad_sha = h.craft_commit_in_origin(tree_items, parent=c1)
    with pytest.raises(UnsafeTreeError, match=r".+"):
        co.project(bad_sha, h.projection)
    with pytest.raises(UnsafeTreeError, match=r".+"):
        co.sync(bad_sha)

    # Neither checkout.tree nor projection/notes/ was touched!
    assert snapshot_working_tree(co.tree) == before
    assert co.head == c1
    assert (h.projection / "notes" / "ok.md").read_text() == "safe baseline\n"
    assert len(list((h.projection / "notes").rglob("*"))) == len(m1)


def test_preflight_enforces_size_count_depth_and_path_limits(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({"ok.md": "ok\n"})
    limits = TreeLimits(
        max_path_bytes=40,
        max_path_depth=3,
        max_blob_bytes=64,
        max_note_bytes=32,
        max_tree_entries=5,
        max_note_count=3,
        max_tree_bytes=80,
    )
    co = Checkout(h.root, h.origin, "main", limits=limits)
    co.project(c1, h.projection)

    # Oversize note (> 32 bytes).
    c_big_note = h.craft_commit_in_origin([("100644", "blob", b"x" * 33, "big.md")], parent=c1)
    with pytest.raises(UnsafeTreeError, match="note size"):
        co.project(c_big_note, h.projection)

    # Oversize non-md blob (> 64 bytes).
    c_big_blob = h.craft_commit_in_origin([("100644", "blob", b"x" * 65, "data.bin")], parent=c1)
    with pytest.raises(UnsafeTreeError, match="blob size"):
        co.project(c_big_blob, h.projection)

    # Oversize total tree bytes (> 80 bytes across 3 small files).
    c_big_tree = h.craft_commit_in_origin(
        [
            ("100644", "blob", b"a" * 30, "a.md"),
            ("100644", "blob", b"b" * 30, "b.md"),
            ("100644", "blob", b"c" * 30, "c.md"),
        ],
        parent=c1,
    )
    with pytest.raises(UnsafeTreeError, match="total tree size"):
        co.project(c_big_tree, h.projection)

    # Too many projected notes (> 3).
    c_many_notes = h.craft_commit_in_origin(
        [(("100644", "blob", b"x", f"n{i}.md")) for i in range(4)],
        parent=c1,
    )
    with pytest.raises(UnsafeTreeError, match="note count"):
        co.project(c_many_notes, h.projection)

    # Too many total tree entries (> 5).
    c_many_entries = h.craft_commit_in_origin(
        [(("100644", "blob", b"x", f"f{i}.txt")) for i in range(6)],
        parent=c1,
    )
    with pytest.raises(UnsafeTreeError, match="entry count"):
        co.project(c_many_entries, h.projection)

    # Projected path exceeds max_path_bytes (including "notes/" prefix: 6 + 35 = 41 > 40).
    c_long_path = h.craft_commit_in_origin(
        [("100644", "blob", b"x", "a" * 32 + ".md")],
        parent=c1,
    )
    with pytest.raises(UnsafeTreeError, match="projected note path"):
        co.project(c_long_path, h.projection)

    # Path depth exceeds max_path_depth (4 > 3).
    c_deep = h.craft_commit_in_origin(
        [("100644", "blob", b"x", "a/b/c/d.md")],
        parent=c1,
    )
    with pytest.raises(UnsafeTreeError, match="path depth"):
        co.project(c_deep, h.projection)


def test_path_and_symlink_boundary_hardening(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({"a.md": "hello\n"})

    # Reject URL origin, non-bare origin, symlink origin, overlapping root/origin, invalid branch.
    with pytest.raises(UnsafeConfigError):
        Checkout(tmp_path / "r1", "https://example.invalid/repo.git", "main")
    with pytest.raises(UnsafeConfigError):
        Checkout(tmp_path / "r2", h.pusher, "main")  # non-bare!
    sym_origin = tmp_path / "sym-origin.git"
    sym_origin.symlink_to(h.origin)
    with pytest.raises(UnsafeConfigError):
        Checkout(tmp_path / "r3", sym_origin, "main")
    with pytest.raises(UnsafeConfigError):
        Checkout(h.origin / "inside", h.origin, "main")
    for bad_branch in ("", "-main", "refs/heads/main", "a..b", "foo.lock"):
        with pytest.raises(ValueError):
            Checkout(tmp_path / "r4", h.origin, bad_branch)

    co = Checkout(h.root, h.origin, "main")

    # Reject symlinked projection, symlinked projection/notes, symlink inside projection/notes,
    # and projection overlapping root.
    sym_proj = tmp_path / "sym-proj"
    sym_proj.symlink_to(h.projection)
    with pytest.raises(UnsafeConfigError):
        co.project(c1, sym_proj)

    bad_proj = h.init_projection(tmp_path / "bad-proj")
    outside = tmp_path / "outside"
    outside.mkdir()
    (bad_proj / "notes").symlink_to(outside)
    with pytest.raises(UnsafeConfigError):
        co.project(c1, bad_proj)

    bad_proj2 = h.init_projection(tmp_path / "bad-proj2")
    (bad_proj2 / "notes").mkdir()
    (bad_proj2 / "notes" / "escape.md").symlink_to(tmp_path / "outside")
    with pytest.raises(UnsafeConfigError):
        co.project(c1, bad_proj2)

    with pytest.raises(UnsafeConfigError):
        co.project(c1, h.root)

    # Symlink planted directly in checkout.tree marks dirty and is never followed.
    (co.tree / "planted-link").symlink_to("/etc/passwd")
    obs = co.observe()
    assert obs.status == "dirty"
    assert "symlink_or_special" in obs.reasons


def test_detached_head_wrong_branch_merge_state_and_missing_origin_branch(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files({"a.md": "v1\n"})
    co = Checkout(h.root, h.origin, "main")
    c2 = h.commit_files({"a.md": "v2\n"})

    # In-progress merge marker blocks sync cleanly.
    merge_head = co.tree / ".git" / "MERGE_HEAD"
    merge_head.write_text(c2 + "\n", encoding="utf-8")
    obs_merge = co.observe()
    assert obs_merge.status == "dirty"
    assert "git_op:MERGE_HEAD" in obs_merge.reasons
    assert co.sync(c2).updated is False
    merge_head.unlink()
    assert co.status == "clean"

    # Detached HEAD marks dirty and blocks sync.
    _git(co.tree, "checkout", "-q", "--detach", c1)
    obs_det = co.observe()
    assert obs_det.status == "dirty"
    assert "detached_head" in obs_det.reasons
    assert co.sync(c2).updated is False
    _git(co.tree, "checkout", "-q", "main")
    assert co.status == "clean"

    # Wrong branch marks dirty and blocks sync.
    _git(co.tree, "checkout", "-q", "-b", "other-local")
    obs_wrong = co.observe()
    assert obs_wrong.status == "dirty"
    assert "wrong_branch" in obs_wrong.reasons
    assert co.sync(c2).updated is False
    _git(co.tree, "checkout", "-q", "main")
    assert co.status == "clean"

    # Deleting origin branch marks checkout diverged (branch_missing).
    _git_bare(h.origin, "update-ref", "-d", "refs/heads/main")
    obs_missing = co.observe()
    assert obs_missing.status == "diverged"
    assert "branch_missing" in obs_missing.reasons


def test_multi_batch_cat_file_and_incremental_inode_preservation(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    # 550 notes > _BLOB_BATCH_MAX_OIDS (512) to exercise multi-batch cat-file --batch chunking.
    for i in range(550):
        target = h.pusher / f"d{i // 100}" / f"n{i:04d}.md"
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(f"# Note {i}\nbody {i}\n", encoding="utf-8")
    _git(h.pusher, "add", ".")
    _git(h.pusher, "commit", "-q", "-m", "bulk 550")
    c1 = _git(h.pusher, "rev-parse", "HEAD").stdout.decode("ascii").strip()
    _git(h.pusher, "push", "-q", "origin", "main")

    co = Checkout(h.root, h.origin, "main")
    m1 = co.project(c1, h.projection)
    assert len(m1) == 550
    by_path_1 = {e["path"]: e for e in m1}
    assert len({e["id"] for e in m1}) == 550

    before_stats = {p: (h.projection / p).stat() for p in by_path_1}
    time.sleep(0.02)

    # Update n0001, delete n0002, rename n0003 -> renamed.md, add n9999; 547 notes unchanged.
    c2 = h.commit_files(
        {
            "d0/n0001.md": "# Note 1\nbody 1 updated\n",
            "d0/n0002.md": None,
            "d0/n0003.md": None,
            "renamed.md": "# Note 3\nbody 3\n",
            "n9999.md": "# Note 9999\nbrand new\n",
        }
    )

    m2 = co.project(c2, h.projection)
    assert len(m2) == 550
    by_path_2 = {e["path"]: e for e in m2}
    assert by_path_2["notes/d0/n0001.md"]["id"] == by_path_1["notes/d0/n0001.md"]["id"]
    assert by_path_2["notes/renamed.md"]["id"] == by_path_1["notes/d0/n0003.md"]["id"]
    assert "notes/d0/n0002.md" not in by_path_2
    assert not (h.projection / "notes" / "d0" / "n0002.md").exists()

    # All 547 untouched notes kept exact inode and mtime_ns.
    unchanged_checked = 0
    for path, st_before in before_stats.items():
        if path in ("notes/d0/n0001.md", "notes/d0/n0002.md", "notes/d0/n0003.md"):
            continue
        st_after = (h.projection / path).stat()
        assert st_after.st_ino == st_before.st_ino
        assert st_after.st_mtime_ns == st_before.st_mtime_ns
        assert by_path_2[path]["id"] == by_path_1[path]["id"]
        unchanged_checked += 1
    assert unchanged_checked == 547


# ---------------------------------------------------------------------------
# 7. WR-07: Authoritative published_manifest & failed candidate isolation
# ---------------------------------------------------------------------------


def test_published_manifest_failed_deletion_then_republish_and_restart(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    long_body = "".join(f"Line {i}: architecture section {i * 19}\n" for i in range(30))
    c1 = h.commit_files(
        {
            "keep.md": "# Keep\nunchanged\n",
            "deleted_then_back.md": "# Ephemeral\noriginal body\n",
            "exact_move.md": "# Exact\nidentical text\n",
            "edited_move.md": long_body,
        }
    )

    co = Checkout(h.root, h.origin, "main")
    # Initial publication passes published_manifest=[] and must not persist note_ids.json.
    m1 = co.project(c1, h.projection, published_manifest=[])
    assert not (h.root / "state" / "note_ids.json").exists()
    by_path_1 = {e["path"]: e for e in m1}
    assert len({e["id"] for e in m1}) == 4

    keep_stat_before = (h.projection / "notes" / "keep.md").stat()
    time.sleep(0.02)

    # Candidate c2 deletes three notes and adds a candidate-only note, then fails before seal/commit.
    c2 = h.commit_files(
        {
            "deleted_then_back.md": None,
            "exact_move.md": None,
            "edited_move.md": None,
            "candidate_only.md": "# Never Committed\n",
        }
    )
    m2_failed = co.project(c2, h.projection, published_manifest=m1)
    by_path_failed = {e["path"]: e for e in m2_failed}
    assert not (h.projection / "notes" / "deleted_then_back.md").exists()
    assert not (h.root / "state" / "note_ids.json").exists()

    # Restart Checkout to verify restart-safe isolation from failed candidate c2.
    co.close()
    co = Checkout(h.root, h.origin, "main")

    # Republishing c1 against last-committed m1 restores exact original IDs.
    m1_repub = co.project(c1, h.projection, published_manifest=m1, sync_tree=False)
    assert m1_repub == m1

    # Re-run failed deletion c2 so projection/notes/ again lacks deleted files on disk.
    co.project(c2, h.projection, published_manifest=m1, sync_tree=False)
    assert not (h.projection / "notes" / "edited_move.md").exists()

    # c3 restores deleted_then_back.md (edited), moves exact_move & edited_move, keeps candidate_only.
    edited_v2 = long_body.replace("Line 4: architecture section 76", "Line 4: revised detail")
    c3 = h.commit_files(
        {
            "deleted_then_back.md": "# Ephemeral\nrestored after failed delete\n",
            "moved/exact_move.md": "# Exact\nidentical text\n",
            "moved/edited_move.md": edited_v2,
        }
    )
    co.close()
    co = Checkout(h.root, h.origin, "main")
    m3 = co.project(c3, h.projection, published_manifest=m1)
    assert not (h.root / "state" / "note_ids.json").exists()
    by_path_3 = {e["path"]: e for e in m3}

    # Unchanged keep.md preserves stable ID and untouched inode/mtime.
    keep_stat_after = (h.projection / "notes" / "keep.md").stat()
    assert keep_stat_after.st_ino == keep_stat_before.st_ino
    assert keep_stat_after.st_mtime_ns == keep_stat_before.st_mtime_ns
    assert by_path_3["notes/keep.md"]["id"] == by_path_1["notes/keep.md"]["id"]

    # Notes deleted only in failed candidate c2 keep their last-committed m1 IDs and renames.
    assert by_path_3["notes/deleted_then_back.md"]["id"] == by_path_1["notes/deleted_then_back.md"]["id"]
    assert by_path_3["notes/moved/exact_move.md"]["id"] == by_path_1["notes/exact_move.md"]["id"]
    assert by_path_3["notes/moved/edited_move.md"]["id"] == by_path_1["notes/edited_move.md"]["id"]

    # Uncommitted candidate_only.md ID from failed c2 is ignored; c3 assigns a fresh ID.
    assert by_path_3["notes/candidate_only.md"]["id"] != by_path_failed["notes/candidate_only.md"]["id"]
    assert len({e["id"] for e in m3}) == len(m3)

    # Fresh Checkout + fresh projection with m1 also resolves identical IDs for all committed notes.
    fresh_co = Checkout(tmp_path / "fresh-root", h.origin, "main")
    fresh_proj = h.init_projection(tmp_path / "fresh-proj")
    m3_fresh = {e["path"]: e["id"] for e in fresh_co.project(c3, fresh_proj, published_manifest=m1)}
    assert m3_fresh["notes/keep.md"] == by_path_1["notes/keep.md"]["id"]
    assert m3_fresh["notes/deleted_then_back.md"] == by_path_1["notes/deleted_then_back.md"]["id"]
    assert m3_fresh["notes/moved/exact_move.md"] == by_path_1["notes/exact_move.md"]["id"]
    assert m3_fresh["notes/moved/edited_move.md"] == by_path_1["notes/edited_move.md"]["id"]
    fresh_co.close()

    # Passing published_manifest=[] explicitly ignores any stale legacy note_ids.json on disk.
    co.project(c3, h.projection)  # legacy write of note_ids.json
    assert (h.root / "state" / "note_ids.json").exists()
    m3_after_empty_commit = co.project(c3, h.projection, published_manifest=[])
    assert {e["id"] for e in m3_after_empty_commit}.isdisjoint({e["id"] for e in m3})


def test_published_manifest_ambiguity_and_validation(tmp_path: Path) -> None:
    h = LocalOriginHarness(tmp_path)
    base = "".join(f"Paragraph {i}: shared content block {i}\n" for i in range(25))
    c1 = h.commit_files(
        {
            "exact_split.md": "identical\n",
            "sim_src.md": base,
            "near1.md": base + "tail one\n",
            "near2.md": base + "tail two\n",
        }
    )
    co = Checkout(h.root, h.origin, "main")
    m1 = co.project(c1, h.projection, published_manifest=[])
    by_path_1 = {e["path"]: e["id"] for e in m1}

    c2 = h.commit_files(
        {
            "exact_split.md": None,
            "split_a.md": "identical\n",
            "split_b.md": "identical\n",
            "sim_src.md": None,
            "dst1.md": base + "variant A\n",
            "dst2.md": base + "variant B\n",
            "near1.md": None,
            "near2.md": None,
            "combined.md": base + "tail combined\n",
        }
    )
    m2 = {e["path"]: e["id"] for e in co.project(c2, h.projection, published_manifest=m1)}
    assert m2["notes/split_a.md"] != by_path_1["notes/exact_split.md"]
    assert m2["notes/split_b.md"] != by_path_1["notes/exact_split.md"]
    assert m2["notes/dst1.md"] != by_path_1["notes/sim_src.md"]
    assert m2["notes/dst2.md"] != by_path_1["notes/sim_src.md"]
    assert m2["notes/combined.md"] not in (by_path_1["notes/near1.md"], by_path_1["notes/near2.md"])
    assert len(set(m2.values())) == len(m2)

    # Malformed published_manifest fails fast before mutating projection.
    for bad_type in ("not-a-list", [123]):
        with pytest.raises(TypeError):
            co.project(c2, h.projection, published_manifest=bad_type)  # type: ignore[arg-type]

    bad_manifests: list[object] = [
        [{"path": "wrong/prefix.md", "sha256": "a" * 64, "id": "1" * 32}],
        [{"path": "notes/../escape.md", "sha256": "a" * 64, "id": "1" * 32}],
        [{"path": "notes/ok.md", "sha256": "bad", "id": "1" * 32}],
        [{"path": "notes/ok.md", "sha256": "a" * 64, "id": "bad"}],
        [
            {"path": "notes/ok.md", "sha256": "a" * 64, "id": "1" * 32},
            {"path": "notes/ok.md", "sha256": "b" * 64, "id": "2" * 32},
        ],
        [
            {"path": "notes/a.md", "sha256": "a" * 64, "id": "1" * 32},
            {"path": "notes/b.md", "sha256": "b" * 64, "id": "1" * 32},
        ],
    ]
    for bad in bad_manifests:
        with pytest.raises(ValueError):
            co.project(c2, h.projection, published_manifest=bad)  # type: ignore[arg-type]


# ---------------------------------------------------------------------------
# 8. WR-08: CRLF baseline verification with .gitattributes & interrupted merge
# ---------------------------------------------------------------------------


def test_gitattributes_interrupted_merge_crlf_baseline_blocks_and_recovers(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    h = LocalOriginHarness(tmp_path)
    c1 = h.commit_files(
        {
            ".gitattributes": "*.md text eol=crlf\n",
            "note.md": b"line1\nline2\n",
        }
    )
    co = Checkout(h.root, h.origin, "main")
    assert co.head == c1
    assert co.status == "clean"
    assert (co.tree / "note.md").read_bytes() == b"line1\r\nline2\r\n"

    # Simulate an interrupted fast-forward merge: git merge advances HEAD to c2,
    # then crashes before persisting the updated clean_baseline.json.
    c2 = h.commit_files({"note.md": b"line1\nline2\nline3\n"})
    with monkeypatch.context() as mp:
        def _fail_save(_head: str | None, _files: dict[str, str]) -> None:
            raise RuntimeError("simulated crash before baseline save")

        mp.setattr(co, "_save_clean_baseline", _fail_save)
        with pytest.raises(RuntimeError, match="simulated crash"):
            co.sync(c2)

    assert co.head == c2
    assert (co.tree / "note.md").read_bytes() == b"line1\r\nline2\r\nline3\r\n"

    # Hidden same-size/same-mtime CRLF edit on note.md (non-racy): git status reports clean!
    note_file = co.tree / "note.md"
    past = note_file.stat().st_mtime - 5
    os.utime(note_file, (past, past))
    os.utime(co.tree / ".git" / "index", (past, past))
    _git(co.tree, "update-index", "--refresh")
    st = note_file.stat()
    note_file.write_bytes(b"LINE1\r\nline2\r\nline3\r\n")
    os.utime(note_file, ns=(st.st_atime_ns, st.st_mtime_ns))
    raw_status = _git(co.tree, "status", "--porcelain=v2", "-z").stdout
    assert raw_status == b""

    # Checkout must NOT skip byte verification: mismatched baseline + .gitattributes blocks advance.
    obs = co.observe()
    assert obs.status == "dirty"
    assert "baseline_mismatch" in obs.reasons
    before = snapshot_working_tree(co.tree)

    c3 = h.commit_files({"note.md": b"upstream\nv3\n"})
    res3 = co.sync(c3)
    assert res3.updated is False
    assert res3.status == "dirty"
    assert res3.head == c2
    assert res3.reason == "baseline_mismatch"
    assert snapshot_working_tree(co.tree) == before
    assert (co.tree / "note.md").read_bytes() == b"LINE1\r\nline2\r\nline3\r\n"

    # Restarting Checkout still blocks advance and preserves dirty CRLF edit while projection follows c3.
    co.close()
    co = Checkout(h.root, h.origin, "main")
    assert co.status == "dirty"
    m3 = co.project(c3, h.projection, published_manifest=[])
    assert snapshot_working_tree(co.tree) == before
    assert [e["path"] for e in m3] == ["notes/note.md"]
    assert (h.projection / "notes" / "note.md").read_bytes() == b"upstream\nv3\n"

    # Deterministic recovery retains the dirty tree intact and restores a verified clean checkout.
    retained = co.recover()
    assert (retained / "note.md").read_bytes() == b"LINE1\r\nline2\r\nline3\r\n"
    assert snapshot_working_tree(retained) == before
    assert co.status == "clean"
    assert co.head == c3
    assert (co.tree / "note.md").read_bytes() == b"upstream\r\nv3\r\n"

    # Dirty CRLF->LF flip refreshed via git add (normalizing to identical HEAD blob) is also
    # invisible to git status, yet blocked when baseline is missing and preserved through recovery.
    (co.tree / "note.md").write_bytes(b"upstream\nv3\n")
    _git(co.tree, "add", "note.md")
    assert _git(co.tree, "status", "--porcelain=v2", "-z").stdout == b""
    (h.root / "state" / "clean_baseline.json").unlink()
    obs_missing = co.observe()
    assert obs_missing.status == "dirty"
    assert "baseline_missing" in obs_missing.reasons
    before_missing = snapshot_working_tree(co.tree)

    c4 = h.commit_files({"note.md": b"after\nrecovery\n"})
    res4_blocked = co.sync(c4)
    assert res4_blocked.updated is False
    assert res4_blocked.reason == "baseline_missing"
    assert snapshot_working_tree(co.tree) == before_missing

    retained2 = co.recover()
    assert (retained2 / "note.md").read_bytes() == b"upstream\nv3\n"
    assert co.status == "clean"
    assert co.head == c4
    assert (co.tree / "note.md").read_bytes() == b"after\r\nrecovery\r\n"

    # Normal fast-forward resumes cleanly after recovery.
    c5 = h.commit_files({"note.md": b"final\nclean\n"})
    res5 = co.sync(c5)
    assert res5.updated is True
    assert res5.status == "clean"
    assert co.head == c5
    assert (co.tree / "note.md").read_bytes() == b"final\r\nclean\r\n"


def test_gitattributes_missing_baseline_nested_attributes_and_ignored_collision(
    tmp_path: Path,
) -> None:
    # Part A: Nested sub/.gitattributes advances cleanly normally, blocks on missing baseline,
    # preserves ignored collisions, and recovers deterministically.
    h = LocalOriginHarness(tmp_path / "nested")
    c1 = h.commit_files(
        {
            ".gitignore": "draft.md\n",
            "sub/.gitattributes": "*.md text eol=crlf\n",
            "sub/note.md": b"alpha\nbeta\n",
        }
    )
    co = Checkout(h.root, h.origin, "main")
    assert co.head == c1
    assert co.status == "clean"
    assert (co.tree / "sub" / "note.md").read_bytes() == b"alpha\r\nbeta\r\n"

    c2 = h.commit_files({"sub/note.md": b"alpha\nbeta\ngamma\n"})
    assert co.sync(c2).updated is True
    assert co.status == "clean"
    assert (co.tree / "sub" / "note.md").read_bytes() == b"alpha\r\nbeta\r\ngamma\r\n"

    # Delete clean_baseline.json -> must block advance even if working tree appears clean to git.
    (h.root / "state" / "clean_baseline.json").unlink()
    obs_missing = co.observe()
    assert obs_missing.status == "dirty"
    assert "baseline_missing" in obs_missing.reasons

    # Add an ignored colliding file too: must remain untouched across competing force-added push.
    (co.tree / "draft.md").write_text("LOCAL IGNORED WITH MISSING BASELINE\n", encoding="utf-8")
    before = snapshot_working_tree(co.tree)
    c3 = h.commit_files({"sub/note.md": b"upstream\n", "draft.md": "UPSTREAM DRAFT\n"}, force_add=True)
    res3 = co.sync(c3)
    assert res3.updated is False
    assert res3.status == "dirty"
    assert snapshot_working_tree(co.tree) == before
    assert (co.tree / "draft.md").read_text(encoding="utf-8") == "LOCAL IGNORED WITH MISSING BASELINE\n"

    retained = co.recover()
    assert (retained / "draft.md").read_text(encoding="utf-8") == "LOCAL IGNORED WITH MISSING BASELINE\n"
    assert co.status == "clean"
    assert co.head == c3
    assert (co.tree / "sub" / "note.md").read_bytes() == b"upstream\r\n"

    # Part B: Without .gitattributes, missing baseline still verifies raw bytes against HEAD blobs:
    # clean tree heals on sync, while hidden same-size/same-mtime edit is detected and blocked.
    h2 = LocalOriginHarness(tmp_path / "plain")
    h2.commit_files({"plain.md": b"AAAA\n"})
    co2 = Checkout(h2.root, h2.origin, "main")
    (h2.root / "state" / "clean_baseline.json").unlink()
    assert co2.status == "clean"

    target = co2.tree / "plain.md"
    st = target.stat()
    target.write_bytes(b"ZZZZ\n")
    os.utime(target, ns=(st.st_atime_ns, st.st_mtime_ns))
    obs_hidden = co2.observe()
    assert obs_hidden.status == "dirty"
    assert "hidden_edit" in obs_hidden.reasons
    before2 = snapshot_working_tree(co2.tree)

    c_plain2 = h2.commit_files({"plain.md": b"BBBB\n"})
    assert co2.sync(c_plain2).updated is False
    assert snapshot_working_tree(co2.tree) == before2

    # Restoring exact raw bytes makes missing baseline verifiable clean again; sync heals baseline.
    target.write_bytes(b"AAAA\n")
    assert co2.status == "clean"
    assert co2.sync(c_plain2).updated is True
    assert (h2.root / "state" / "clean_baseline.json").exists()
    assert co2.status == "clean"

