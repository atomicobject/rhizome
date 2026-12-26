#!/usr/bin/env python3
"""Print the root-module Go packages one CI unit-test shard must run.

A package is affected when a changed file belongs to it, to anything its test
binary links (its own deps plus the deps of its test imports), or to non-Go
data a test reads from outside its package directory (NON_GO_READERS).
An active, unembedded Go test only affects its own test binary unless it
is also a declared data input. Pushes to main pass --all, so a reader
missing from that table still fails on main, never silently forever.

    select_go_packages.py --base <sha> --os linux --shard rest
    select_go_packages.py --base <sha> --os linux --all-shards
    select_go_packages.py --all --os windows --shard cmd-validate

An empty shard prints nothing and exits 0.
"""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
from dataclasses import dataclass

MODULE = "github.com/atomicobject/rhizome"

# Any change here can change every test result.
GLOBAL_INVALIDATORS = (
    "go.mod",
    "go.sum",
    "vendor/",
    "Makefile",
    ".github/workflows/ci.yml",
    "scripts/ci/select_go_packages.py",
)

# Paths a test reads from outside its own package directory, matched by prefix
# (a trailing "/" limits one to a directory), mapped to the reading package dirs.
NON_GO_READERS = (
    ("pkg/app/cli/init/templates/", ("pkg/app/cli/init", "cmd")),
    ("pkg/app/cli/init/testdata/compounding/", ("pkg/app/cli/hook",)),
    ("testdata/ao-kb", ("pkg/app/cli/init", "pkg/app/mcp", "pkg/app/operations", "pkg/ontology")),
    ("testdata/agentic-engineering/", ("pkg/app/cli/init",)),
    ("testdata/integration/python-app/", ("pkg/app/cli/init", "pkg/app/web")),
    ("web/kit/", ("pkg/app/cli/init",)),
    ("docs/rhizome-md-templates/", ("cmd",)),
    ("web/bundled-views/", ("pkg/validate",)),
    ("web/src/test/fake.ts", ("pkg/validate",)),
    ("web/src/test/fixtures/folder-overview.json", ("pkg/app/graphpresentation",)),
    ("mocks/vaults/", ("pkg/graph", "pkg/vault/health")),
    ("testdata/display-groups/", ("pkg/ontology/viewconfig", "pkg/app/web")),
    ("testdata/search-quality/", ("tools/searchquality",)),
    ("web/cloud/e2e.mjs", ("tools/cloudproto/internal/conformance", "tools/cloudproto/internal/readerclient")),
    # Nested cloudproto modules are built by root-module cloudproto tests.
    ("tools/cloudproto/aws/", ("tools/cloudproto",)),
    ("tools/cloudproto/s3helper/", ("tools/cloudproto",)),
)

ANY_GO_CHANGE_READERS = ("pkg/noteformat",)

# Packages whose tests build and run the root CLI (.) as a child process without
# importing cmd in Go; any change that recompiles the root CLI affects them.
ROOT_CLI_CONSUMERS = (
    f"{MODULE}/tools/cloudproto/internal/testcli",
    f"{MODULE}/tools/cloudproto/internal/trials",
)

# These tests build child binaries that go list cannot see in TestImports.
CLOUDPROTO = f"{MODULE}/tools/cloudproto"
PUBLISH_TEST_BINARIES = (f"{CLOUDPROTO}/cmd/projectionwatch", f"{CLOUDPROTO}/cmd/cloudseal")
TEST_BINARIES = {
    f"{CLOUDPROTO}/internal/trials": (f"{CLOUDPROTO}/cmd/cloudpublish",),
    f"{CLOUDPROTO}/internal/publisher": PUBLISH_TEST_BINARIES,
    f"{CLOUDPROTO}/internal/cloudapp": PUBLISH_TEST_BINARIES,
}

# Packages Windows does not run (relative dir prefixes).
UNIX_ONLY = ("tools/cloudproto",)

# First match wins; "rest" takes everything else, so new packages always run.
# Balanced on per-package test times from main's unit-test logs.
SHARD_RULES = (
    ("cmd-validate", ("cmd", "pkg/validate", "docs/rhizome-md-templates")),
    ("anchors-app", ("pkg/anchors", "pkg/app/indexing", "pkg/app/indexcore", "pkg/app/mcp",
                     "pkg/app/bootstrap", "pkg/app/views", "pkg/app/codeintel", "pkg/app/runtime")),
    # pkg/app/cli/init alone outweighs most shards, so the other cli packages run in rest.
    ("web-cli", ("pkg/app/web", "pkg/app/cli/init", "pkg/app/cli/serve")),
    ("store-ontology", ("pkg/ontology", "pkg/store", "pkg/app/operations", "pkg/app/tasks",
                        "pkg/vault", "pkg/search", "pkg/embedindex", "pkg/sourcetxn")),
    ("cloudproto", ("tools/cloudproto",)),
)
SHARDS = tuple(name for name, _ in SHARD_RULES) + ("rest",)


@dataclass(frozen=True)
class Package:
    path: str  # import path
    dir: str  # repo-relative directory, "." for the module root
    deps: frozenset[str]  # transitive non-test deps
    test_imports: frozenset[str]  # TestImports + XTestImports
    local_tests: frozenset[str] = frozenset()  # repo-relative test paths used only by this package


def under(path: str, prefix: str) -> bool:
    """Whether a repo-relative path or dir is prefix or sits beneath it."""
    base = prefix.rstrip("/")
    return path == base or path.startswith(base + "/")


def load_packages(root: str = ".") -> dict[str, Package]:
    fields = ("ImportPath,Module,Incomplete,Deps,TestImports,XTestImports,TestGoFiles,XTestGoFiles,"
              "EmbedFiles,TestEmbedFiles,XTestEmbedFiles,TestEmbedPatterns,XTestEmbedPatterns")
    out = subprocess.run(
        ["go", "list", "-mod=vendor", "-tags", "fts5", f"-json={fields}", "./..."],
        cwd=root, check=True, capture_output=True, text=True,
    ).stdout
    decoder, index, listed = json.JSONDecoder(), 0, []
    embedded = set()
    shared = [prefix for prefix, _ in NON_GO_READERS]
    while index < len(out):
        if out[index].isspace():
            index += 1
            continue
        raw, index = decoder.raw_decode(out, index)
        rel = raw["ImportPath"][len(MODULE):].lstrip("/") or "."
        prefix = "" if rel == "." else rel + "/"
        listed.append((raw, rel, prefix))
        for field in ("EmbedFiles", "TestEmbedFiles", "XTestEmbedFiles"):
            embedded.update(prefix + name.replace("\\", "/") for name in raw.get(field, []))
        # Without -test, go list reports test embed patterns but may omit their matches.
        if raw.get("Incomplete") or raw.get("TestEmbedPatterns") or raw.get("XTestEmbedPatterns"):
            shared.append(prefix)

    packages = {}
    shared_prefixes = tuple(shared)
    for raw, rel, prefix in listed:
        module = raw.get("Module", {})
        local_tests = frozenset()
        if module.get("Main") and module.get("Path") == MODULE:
            tests = raw.get("TestGoFiles", []) + raw.get("XTestGoFiles", [])
            paths = (prefix + name for name in tests)
            local_tests = frozenset(path for path in paths
                                    if path not in embedded and not path.startswith(shared_prefixes))
        packages[raw["ImportPath"]] = Package(
            path=raw["ImportPath"], dir=rel, local_tests=local_tests,
            deps=frozenset(raw.get("Deps", [])),
            test_imports=frozenset(raw.get("TestImports", []) + raw.get("XTestImports", [])),
        )
    return packages


def owning_package(file: str, dirs: dict[str, str]) -> str | None:
    """The package whose directory most closely contains file."""
    parts = file.split("/")[:-1]
    while parts:
        if (found := dirs.get("/".join(parts))) is not None:
            return found
        parts.pop()
    return dirs.get(".")


def affected(changed: list[str], packages: dict[str, Package]) -> set[str]:
    dirs = {pkg.dir: pkg.path for pkg in packages.values()}
    seeds: set[str] = set()
    test_only: set[str] = set()
    for file in changed:
        if any(under(file, prefix) for prefix in GLOBAL_INVALIDATORS):
            return set(packages)
        exact = dirs.get(file.rpartition("/")[0] or ".")
        if exact and file in packages[exact].local_tests:
            test_only.add(exact)
            continue
        if file.endswith(".go"):
            test_only.update(dirs[d] for d in ANY_GO_CHANGE_READERS if d in dirs)
        # A removed binary no longer appears in go list.
        for reader, binaries in TEST_BINARIES.items():
            if reader in packages and any(under(f"{MODULE}/{file}", binary) for binary in binaries):
                test_only.add(reader)
        for prefix, readers in NON_GO_READERS:
            if file.startswith(prefix):
                seeds.update(pkg.path for pkg in packages.values() if any(under(pkg.dir, r) for r in readers))
        if (owner := owning_package(file, dirs)) is not None:
            seeds.add(owner)
    return test_only | affected_by_dependencies(seeds, packages)


def affected_by_dependencies(seeds: set[str], packages: dict[str, Package]) -> set[str]:
    def links(pkg: Package, current_seeds: set[str]) -> bool:
        return pkg.path in current_seeds or not current_seeds.isdisjoint(pkg.deps)

    effective_seeds = set(seeds)
    compiled = {pkg.path for pkg in packages.values() if links(pkg, effective_seeds)}
    if MODULE in compiled:
        consumers = {p for p in ROOT_CLI_CONSUMERS if p in packages}
        if not consumers.issubset(effective_seeds):
            effective_seeds.update(consumers)
            compiled = {pkg.path for pkg in packages.values() if links(pkg, effective_seeds)}
    return {pkg.path for pkg in packages.values()
            if pkg.path in compiled or not compiled.isdisjoint(pkg.test_imports)
            or not compiled.isdisjoint(TEST_BINARIES.get(pkg.path, ()))}


def shard_of(rel_dir: str) -> str:
    for name, prefixes in SHARD_RULES:
        if any(under(rel_dir, prefix) for prefix in prefixes):
            return name
    return "rest"


def select(selected: set[str], packages: dict[str, Package], os_name: str, shard: str | None = None) -> list[str]:
    chosen = []
    for path in sorted(selected):
        rel = packages[path].dir
        if os_name == "windows" and any(under(rel, prefix) for prefix in UNIX_ONLY):
            continue
        if shard is None or shard_of(rel) == shard:
            chosen.append(path)
    return chosen


def changed_files(base: str) -> list[str]:
    out = subprocess.run(["git", "diff", "--no-renames", "--name-only", "-z", f"{base}...HEAD"],
                         check=True, capture_output=True, text=True).stdout
    return [item for item in out.split("\0") if item]


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    scope = parser.add_mutually_exclusive_group(required=True)
    scope.add_argument("--base", help="diff base commit; selects packages affected since it")
    scope.add_argument("--all", action="store_true", help="select every package")
    parser.add_argument("--os", choices=("linux", "darwin", "windows"), required=True)
    shard_group = parser.add_mutually_exclusive_group()
    shard_group.add_argument("--shard", choices=SHARDS, help="limit output to one CI shard")
    shard_group.add_argument("--all-shards", action="store_true", help="select affected packages across all shards")
    args = parser.parse_args(argv)

    sys.stdout.reconfigure(newline="\n")  # Windows would print CRLF into the package list.
    packages = load_packages()
    selected = set(packages) if args.all else affected(changed_files(args.base), packages)
    shard = None if args.all_shards else args.shard
    for path in select(selected, packages, args.os, shard):
        print(path)
    return 0


if __name__ == "__main__":
    sys.exit(main())
