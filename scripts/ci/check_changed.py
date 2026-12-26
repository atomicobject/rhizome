#!/usr/bin/env python3
"""Run only the local checks affected by branch and working-tree changes.

Compares HEAD plus staged, unstaged, and untracked files against a base ref
(default: main, falling back to origin/main) and runs only the checks whose
inputs changed. A failed check does not stop the ones after it; the run ends
with a list of the failures and exits 1.

    check_changed.py --base main
    check_changed.py --base main --race
    check_changed.py --base main --dry-run
"""

from __future__ import annotations

import argparse
import hashlib
import os
import re
import shlex
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import select_go_packages as sel  # noqa: E402

NON_GO_EXCLUDED = (
    "web/",
    "docs/",
    "CHANGELOG.md",
    "desktop/",
    "services/team-api/",
    "scripts/install/",
    "scripts/secrets/",
)

WEB_MODEL_COMPONENTS = (
    "paneStackMachine",
    "noteTabsMachine",
    "notesRoute",
    "noteTabStorage",
    "noteTabList",
    "searchState",
    "nodeRef",
    "noteTabIdentity",
)

WEB_MODEL_FILES = (
    "web/package.json",
    "web/package-lock.json",
    "web/vite.config.ts",
    "web/src/staging/stagedState.ts",
    "web/src/api/client.ts",
    "web/src/api/nodeWorkspaceAdapter.ts",
    "web/src/api/parse.ts",
    "web/src/lib/noteTarget.ts",
    "web/src/lib/typeNames.ts",
    "web/src/lib/noteDeepLink.ts",
    "web/src/lib/content.ts",
    "pkg/app/web/openapi.yaml",
)

STARTER_SCRIPT_DIRS = (
    "pkg/app/cli/init/templates/starters/",
    "pkg/app/cli/init/testdata/",
    "testdata/agentic-engineering/",
    "testdata/integration/python-app/",
)

TEAM_API_DIRS = (
    "services/team-api/",
    "scripts/team-api/",
    "pkg/diagnostics/",
    "pkg/fileio/",
    "pkg/typesafe/",
    "pkg/teamapi/",
)

CONTENT_DIRS = (
    "docs/",
    ".agents/",
    ".claude/",
    ".cursor/",
    ".rhizome/",
    "pkg/app/cli/init/templates/",
    "tests/",
)

CONTENT_FILES = ("AGENTS.md", "CLAUDE.md")


# Root packages the nested Cloud modules import, also listed in the cloudproto filter in ci.yml.
CLOUDPROTO_ROOT_DIRS = ("pkg/fileio/", "pkg/markdownsyntax/", "pkg/paths/", "pkg/sqliteutil/")

CLOUDPROTO_OFFLINE_ENV = (
    ("AWS_EC2_METADATA_DISABLED", "true"),
    ("AWS_SHARED_CREDENTIALS_FILE", os.devnull),
    ("AWS_CONFIG_FILE", os.devnull),
)


@dataclass(frozen=True)
class Step:
    name: str
    command: tuple[str, ...]
    cwd: str | None = None
    env: tuple[tuple[str, str], ...] = ()


def current_os() -> str:
    if sys.platform == "win32":
        return "windows"
    if sys.platform == "darwin":
        return "darwin"
    return "linux"


def python_cmd() -> str:
    return sys.executable if sys.platform == "win32" else "python3"


def resolve_base(base: str, root: str = ".") -> str:
    candidates = [base]
    if base == "main":
        candidates.append("origin/main")
    for ref in candidates:
        res = subprocess.run(
            ["git", "rev-parse", "--verify", "--quiet", f"{ref}^{{commit}}"],
            cwd=root,
            capture_output=True,
            text=True,
        )
        if res.returncode == 0:
            return ref
    tried = " or ".join(repr(c) for c in candidates)
    raise RuntimeError(f"base ref not found (tried {tried}); pass BASE_REF=<ref>")


def changed_files(base: str, root: str = ".") -> tuple[str, list[str]]:
    ref = resolve_base(base, root)
    merge_base = subprocess.run(
        ["git", "merge-base", ref, "HEAD"],
        cwd=root,
        check=True,
        capture_output=True,
        text=True,
    ).stdout.strip()
    tracked = subprocess.run(
        ["git", "diff", "--no-renames", "--name-only", "-z", merge_base],
        cwd=root,
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    untracked = subprocess.run(
        ["git", "ls-files", "--others", "--exclude-standard", "-z"],
        cwd=root,
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    paths = {item for item in tracked.split("\0") + untracked.split("\0") if item}
    return ref, sorted(paths)


def needs_go_lint(changed: list[str]) -> bool:
    return any(
        f.endswith(".go")
        or f in ("go.mod", "go.sum", ".golangci-gate.yml")
        or sel.under(f, "vendor/")
        or sel.under(f, "scripts/quality/")
        for f in changed
    )


def needs_go_tests(changed: list[str]) -> bool:
    for f in changed:
        if any(sel.under(f, prefix) for prefix in sel.GLOBAL_INVALIDATORS):
            return True
        if any(f.startswith(prefix) for prefix, _ in sel.NON_GO_READERS):
            return True
        if not any(sel.under(f, prefix) for prefix in NON_GO_EXCLUDED):
            return True
    return False


def needs_web(changed: list[str]) -> bool:
    return any(
        sel.under(f, "web/")
        or f == "pkg/app/web/openapi.yaml"
        or f.startswith("scripts/dev_supervisor")
        or f.startswith("scripts/build/web_build")
        for f in changed
    )


def needs_web_models(changed: list[str]) -> bool:
    for f in changed:
        if f in WEB_MODEL_FILES:
            return True
        if f.startswith("web/vitest"):
            return True
        if f.startswith("web/src/components/"):
            rest = f[len("web/src/components/"):]
            if any(rest.startswith(name) for name in WEB_MODEL_COMPONENTS):
                return True
    return False


def needs_starter_scripts(changed: list[str]) -> bool:
    return any(
        any(sel.under(f, prefix) for prefix in STARTER_SCRIPT_DIRS)
        or f.startswith("testdata/ao-kb")
        or f.startswith("pkg/app/cli/init/starter_scripts")
        or f in ("pkg/app/cli/init/starter_node_test.go", "go.mod", "go.sum")
        for f in changed
    )


def needs_team_api(changed: list[str]) -> bool:
    return any(
        any(sel.under(f, prefix) for prefix in TEAM_API_DIRS) or f in ("go.mod", "go.sum")
        for f in changed
    )


def needs_content(changed: list[str]) -> bool:
    return any(
        f in CONTENT_FILES or any(sel.under(f, prefix) for prefix in CONTENT_DIRS)
        for f in changed
    )


def needs_ci_scripts(changed: list[str]) -> bool:
    return any(sel.under(f, "scripts/ci/") for f in changed)


def cloudproto_modules(root: str = ".") -> list[str]:
    """Directories of the nested Cloud modules, which the root `go test ./...` skips.

    CI runs the same list (the cloudproto job in .github/workflows/ci.yml).
    """
    out = subprocess.run(
        ["git", "ls-files", "-co", "--exclude-standard", "tools/cloudproto/**/go.mod"],
        cwd=root, check=True, capture_output=True, text=True,
    ).stdout
    # An unstaged deletion is still listed.
    return sorted({os.path.dirname(f) for f in out.splitlines() if os.path.exists(os.path.join(root, f))})


def cloudproto_dependents(module: str, modules: list[str], root: str = ".") -> set[str]:
    """The module and the ones whose go.mod replaces it with its local directory."""
    out = {module}
    for mod in modules:
        with open(os.path.join(root, mod, "go.mod"), encoding="utf-8") as f:
            local = re.findall(r"=> (\.\S+)", f.read())
        if module in (os.path.normpath(os.path.join(mod, path)) for path in local):
            out.add(mod)
    return out


def affected_cloudproto_modules(changed: list[str]) -> list[str]:
    if any(
        any(sel.under(f, d) for d in CLOUDPROTO_ROOT_DIRS) or f in ("go.mod", "go.sum")
        for f in changed
    ):
        return cloudproto_modules()
    modules = cloudproto_modules()
    affected: set[str] = set()
    for f in changed:
        if not sel.under(f, "tools/cloudproto/"):
            continue
        matched = [mod for mod in modules if sel.under(f, mod + "/")]
        if not matched:
            return modules  # shared by the modules, such as tools/cloudproto/internal
        affected.update(*(cloudproto_dependents(mod, modules) for mod in matched))
    return sorted(affected)


def go_test_env(root: str) -> tuple[tuple[str, str], ...]:
    # Go hashes C files in each cgo package, but misses the grammars included
    # from outside bindings/go and the SQLite header included by sqlite-vec.
    vendor = Path(root) / "vendor/github.com"
    inputs = list((vendor / "tree-sitter").rglob("*.[ch]"))
    inputs.extend((vendor / "mattn/go-sqlite3").glob("*.h"))
    digest = hashlib.sha256()
    for path in sorted(inputs):
        digest.update(path.relative_to(vendor).as_posix().encode())
        digest.update(hashlib.sha256(path.read_bytes()).digest())
    flags = subprocess.check_output(["go", "env", "CGO_CPPFLAGS"], cwd=root, text=True).strip()
    return (("CGO_CPPFLAGS", f"{flags} -DRZM_CGO_INPUTS_{digest.hexdigest()}".strip()),)


def build_plan(
    changed: list[str],
    *,
    os_name: str,
    race: bool = False,
    packages: dict[str, sel.Package] | None = None,
    root: str = ".",
) -> list[Step]:
    py = python_cmd()
    steps = [Step("secrets", (py, "scripts/secrets/check.py"))]

    if needs_ci_scripts(changed):
        steps.append(Step("ci-scripts", (py, "-m", "unittest", "discover", "-s", "scripts/ci", "-p", "*_test.py")))

    if needs_go_lint(changed):
        steps.append(Step("lint", ("make", "lint")))
        steps.append(Step("go-analysis", ("make", "go-analysis")))
        steps.append(Step("file-size-check", ("make", "file-size-check")))

    if needs_go_tests(changed):
        loaded = sel.load_packages(root) if packages is None else packages
        seeds = sel.changed_seeds(changed, loaded)
        selected = sel.select(sel.affected(seeds, loaded), loaded, os_name, shard=None)
        if selected:
            cmd = ["go", "test", "-mod=vendor", "-tags", "fts5"]
            env = ()
            if os_name != "windows":
                cmd.append("-trimpath")
                env = go_test_env(root)
            if race:
                cmd.append("-race")
            cmd.extend(selected)
            steps.append(Step("go-tests", tuple(cmd), env=env))

    if needs_starter_scripts(changed):
        steps.append(Step("starter-scripts", ("make", "test-starter-scripts")))

    if needs_content(changed):
        steps.append(Step("content", ("make", "test-content")))

    if needs_team_api(changed):
        steps.append(Step("team-api", ("make", "team-api-check")))

    if os_name != "windows":
        for mod in affected_cloudproto_modules(changed):
            cmd = ["go", "test", "-mod=readonly", "-tags", "fts5"]
            if race:
                cmd.append("-race")
            cmd.extend(["-count=1", "./..."])
            steps.append(Step(
                f"cloudproto-{os.path.relpath(mod, 'tools/cloudproto')}",
                tuple(cmd),
                cwd=mod,
                env=CLOUDPROTO_OFFLINE_ENV,
            ))

    if needs_web(changed):
        steps.append(Step("web", ("make", "-k", "web-generate", "web-lint", "web-typecheck", "web-typecheck-node", "web-test")))

    if needs_web_models(changed):
        steps.append(Step("web-models", ("make", "web-models")))

    return steps


def format_plan(ref: str, changed: list[str], steps: list[Step]) -> str:
    lines = [f"check-changed: base={ref} changed_files={len(changed)} steps={len(steps)}"]
    for step in steps:
        prefix = f"(cd {step.cwd} && " if step.cwd else ""
        suffix = ")" if step.cwd else ""
        if any(name == "CGO_CPPFLAGS" for name, _ in step.env):
            suffix += "  # check-changed adds a source fingerprint to CGO_CPPFLAGS"
        lines.append(f"  [{step.name}] {prefix}{shlex.join(step.command)}{suffix}")
    return "\n".join(lines)


def run_steps(steps: list[Step]) -> list[str]:
    """Run every step, and return the names of the ones that failed."""
    failed = []
    for step in steps:
        print(f"\n==> check-changed: {step.name}", flush=True)
        run_env = {**os.environ, **dict(step.env)} if step.env else None
        if subprocess.run(step.command, cwd=step.cwd, env=run_env).returncode != 0:
            failed.append(step.name)
    return failed


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--base", default="main", help="base ref to diff against (falls back from main to origin/main)")
    parser.add_argument("--os", choices=("linux", "darwin", "windows"), default=current_os())
    parser.add_argument(
        "--race",
        action="store_true",
        default=os.environ.get("RACE", "").lower() in ("1", "true", "yes"),
        help="enable -race for affected Go unit tests",
    )
    parser.add_argument("--dry-run", action="store_true", help="print the planned checks without executing them")
    args = parser.parse_args(argv)

    try:
        ref, changed = changed_files(args.base)
    except RuntimeError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2

    steps = build_plan(changed, os_name=args.os, race=args.race)
    print(format_plan(ref, changed, steps))
    if args.dry_run:
        return 0

    failed = run_steps(steps)
    if failed:
        print(f"\ncheck-changed: {len(failed)} of {len(steps)} checks failed: {', '.join(failed)}", file=sys.stderr)
        return 1
    print(f"\ncheck-changed: all {len(steps)} checks passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
