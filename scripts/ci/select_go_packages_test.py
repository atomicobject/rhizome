import json
import subprocess
import sys
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))

import select_go_packages as sel  # noqa: E402

M = sel.MODULE
REPO = Path(__file__).resolve().parents[2]


def pkg(rel, deps=(), test_imports=()):
    path = M if rel == "." else f"{M}/{rel}"
    full = lambda items: frozenset(M if r == "." else f"{M}/{r}" for r in items)  # noqa: E731
    return sel.Package(path=path, dir=rel, deps=full(deps) | {"fmt"}, test_imports=full(test_imports))


# leaf <- mid <- top; xuser only imports mid from its external tests;
# cmd reads templates; graph reads mocks.
FAKE = {p.path: p for p in [
    pkg(".", deps=["cmd", "pkg/top", "pkg/mid", "pkg/leaf", "pkg/noteformat"]),
    pkg("cmd", deps=["pkg/top", "pkg/mid", "pkg/leaf", "pkg/noteformat"]),
    pkg("pkg/leaf"),
    pkg("pkg/mid", deps=["pkg/leaf"]),
    pkg("pkg/top", deps=["pkg/mid", "pkg/leaf"]),
    pkg("pkg/xuser", test_imports=["pkg/mid", "pkg/noteformat"]),
    pkg("pkg/xuser/child", deps=["pkg/xuser"]),
    pkg("pkg/app/cli/init"),
    pkg("pkg/validate"),
    pkg("pkg/graph"),
    pkg("pkg/noteformat"),
    pkg("pkg/app/agentcode"),
    pkg("tools/cloudproto"),
    pkg("tools/cloudproto/internal/readerclient"),
    pkg("tools/cloudproto/internal/conformance"),
]}


def rels(paths):
    return sorted(FAKE[p].dir for p in paths)


def affected_by(*files):
    return rels(sel.affected(list(files), FAKE))


class SelectionTest(unittest.TestCase):
    def test_go_source_audit_does_not_invalidate_its_importers(self):
        for file in ("pkg/graph/graph.go", "pkg/graph/graph_test.go"):
            with self.subTest(file=file):
                self.assertEqual(affected_by(file), ["pkg/graph", "pkg/noteformat"])

    def test_actual_audit_package_changes_still_propagate(self):
        for file in ("pkg/noteformat/viewer.go", "pkg/noteformat/architecture_test.go"):
            with self.subTest(file=file):
                self.assertEqual(affected_by("pkg/graph/graph.go", file),
                                 [".", "cmd", "pkg/graph", "pkg/noteformat", "pkg/xuser"])

    def test_reverse_transitive_closure(self):
        self.assertEqual(affected_by("pkg/leaf/leaf.go"),
                         [".", "cmd", "pkg/leaf", "pkg/mid", "pkg/noteformat", "pkg/top", "pkg/xuser"])

    def test_test_imports_do_not_propagate_to_importers(self):
        # pkg/xuser/child links xuser, but not xuser's test-only import of mid.
        self.assertNotIn("pkg/xuser/child", affected_by("pkg/mid/mid.go"))
        self.assertIn("pkg/xuser", affected_by("pkg/mid/mid_test.go"))

    def test_package_data_marks_owning_package(self):
        self.assertEqual(affected_by("pkg/top/testdata/case/input.md"), [".", "cmd", "pkg/top"])

    def test_non_go_readers(self):
        cases = {
            "pkg/app/cli/init/templates/starters/kb/SKILL.md": {"pkg/app/cli/init", "cmd"},
            "testdata/ao-kb-product/account/x.md": {"pkg/app/cli/init"},
            "web/kit/index.ts": {"pkg/app/cli/init"},
            "docs/rhizome-md-templates/README.md": {"cmd"},
            "web/bundled-views/table/view.tsx": {"pkg/validate"},
            "mocks/vaults/graph/a.md": {"pkg/graph"},
            "web/cloud/e2e.mjs": {"tools/cloudproto/internal/readerclient",
                                  "tools/cloudproto/internal/conformance"},
            "tools/cloudproto/aws/relay/main.go": {"tools/cloudproto",
                                                   "tools/cloudproto/internal/readerclient"},
        }
        for file, want in cases.items():
            with self.subTest(file=file):
                self.assertTrue(want <= set(affected_by(file)), affected_by(file))

    def test_unrelated_files_select_only_the_root_package(self):
        self.assertEqual(affected_by("docs/engineering/README.md", "web/src/App.tsx", "desktop/x.rs"), ["."])

    def test_global_invalidators_select_everything(self):
        for file in ["go.mod", "go.sum", "vendor/modules.txt", "Makefile",
                     ".github/workflows/ci.yml", "scripts/ci/select_go_packages.py"]:
            with self.subTest(file=file):
                self.assertEqual(len(affected_by(file)), len(FAKE))
        self.assertLess(len(affected_by("services/team-api/go.mod")), len(FAKE))

    def test_windows_skips_unix_only_packages(self):
        everything = set(FAKE)
        linux = {p for s in sel.SHARDS for p in sel.select(everything, FAKE, "linux", s)}
        windows = {p for s in sel.SHARDS for p in sel.select(everything, FAKE, "windows", s)}
        self.assertEqual(linux, everything)
        self.assertIn(f"{M}/pkg/app/agentcode", windows)
        self.assertEqual(rels(linux - windows), ["tools/cloudproto",
                                                 "tools/cloudproto/internal/conformance",
                                                 "tools/cloudproto/internal/readerclient"])

    def test_select_all_shards_when_shard_omitted(self):
        everything = set(FAKE)
        self.assertEqual(sel.select(everything, FAKE, "linux"), sorted(everything))
        self.assertEqual(sel.select(everything, FAKE, "darwin"), sorted(everything))
        windows_all = sel.select(everything, FAKE, "windows")
        self.assertIn(f"{M}/pkg/app/agentcode", windows_all)
        self.assertNotIn(f"{M}/tools/cloudproto", windows_all)

    def test_shard_rules(self):
        self.assertEqual(sel.shard_of("cmd"), "cmd-validate")
        self.assertEqual(sel.shard_of("pkg/validate/namespacegit"), "cmd-validate")
        self.assertEqual(sel.shard_of("pkg/validatex"), "rest")
        self.assertEqual(sel.shard_of("pkg/app/cli/hook"), "rest")
        self.assertEqual(sel.shard_of("tools/cloudproto/cmd/cloudseal"), "cloudproto")


class DiscoveryTest(unittest.TestCase):
    def discover(self, *, parent=None, module=M, directory="pkg/leaf"):
        child = f"{M}/{directory}"
        records = [
            {"ImportPath": M, "Deps": [child], "Module": {"Path": M, "Main": True}, **(parent or {})},
            {"ImportPath": child, "Module": {"Path": module, "Main": True}, "TestGoFiles": ["leaf_test.go"]},
            {"ImportPath": f"{M}/pkg/noteformat"},
        ]
        if directory.startswith("tools/cloudproto/"):
            records.append({"ImportPath": f"{M}/tools/cloudproto"})
        with patch.object(subprocess, "run") as run:
            run.return_value.stdout = "\n".join(map(json.dumps, records))
            return sel.load_packages()

    def test_embedded_tests_keep_their_dependents(self):
        file = "pkg/leaf/leaf_test.go"
        self.assertEqual(sel.affected([file], self.discover()), {f"{M}/pkg/leaf"})
        for field in ("EmbedFiles", "TestEmbedFiles", "XTestEmbedFiles", "TestEmbedPatterns", "XTestEmbedPatterns"):
            with self.subTest(field=field):
                value = "pkg/*" if field.endswith("Patterns") else file.replace("/", "\\")
                packages = self.discover(parent={field: [value]})
                self.assertEqual(sel.affected([file], packages), set(packages))

    def test_module_root_test_uses_git_relative_path(self):
        packages = self.discover(parent={"XTestGoFiles": ["root_test.go"]})
        self.assertEqual(sel.affected(["root_test.go"], packages), {M})

    def test_unconfirmed_tests_keep_normal_selection(self):
        for options in ({"module": M + "/pkg/leaf"}, {"parent": {"Incomplete": True}}):
            with self.subTest(options=options):
                packages = self.discover(**options)
                self.assertEqual(sel.affected(["pkg/leaf/leaf_test.go"], packages), set(packages))

    def test_declared_data_readers_still_run_for_active_tests(self):
        packages = self.discover(directory="tools/cloudproto/aws/relay")
        self.assertEqual(sel.affected(["tools/cloudproto/aws/relay/leaf_test.go"], packages), set(packages))


class RealModuleTest(unittest.TestCase):
    """Runs against this repository's real package graph."""

    @classmethod
    def setUpClass(cls):
        cls.packages = sel.load_packages(str(REPO))

    def test_every_package_lands_in_exactly_one_shard(self):
        listed = subprocess.run(["go", "list", "-mod=vendor", "-tags", "fts5", "./..."], cwd=REPO,
                                check=True, capture_output=True, text=True).stdout.split()
        self.assertEqual(set(listed), set(self.packages))
        everything = set(self.packages)
        for os_name in ("linux", "windows"):
            seen = [p for s in sel.SHARDS for p in sel.select(everything, self.packages, os_name, s)]
            self.assertEqual(len(seen), len(set(seen)), f"{os_name}: a package is in two shards")
            skipped = {p for p in everything
                       if os_name == "windows" and any(sel.under(self.packages[p].dir, u) for u in sel.UNIX_ONLY)}
            self.assertEqual(set(seen), everything - skipped, f"{os_name}: a package is in no shard")
        self.assertFalse(sel.select(everything, self.packages, "windows", "cloudproto"))

    def test_every_mapping_names_real_packages(self):
        dirs = {p.dir for p in self.packages.values()}
        prefixes = [r for _, readers in sel.NON_GO_READERS for r in readers]
        prefixes += list(sel.ANY_GO_CHANGE_READERS) + list(sel.UNIX_ONLY)
        prefixes += [p for _, ps in sel.SHARD_RULES for p in ps]
        for prefix in prefixes:
            with self.subTest(prefix=prefix):
                self.assertTrue(any(sel.under(d, prefix) for d in dirs), prefix)

    def test_cli_against_head(self):
        for extra in (["--shard", "cloudproto"], ["--all-shards"], []):
            with self.subTest(extra=extra):
                out = subprocess.run([sys.executable, str(REPO / "scripts/ci/select_go_packages.py"),
                                      "--base", "HEAD", "--os", "linux", *extra],
                                     cwd=REPO, check=True, capture_output=True, text=True)
                self.assertEqual(out.stdout, "")

    def test_cli_all_shards_matches_union_of_shards(self):
        out = subprocess.run([sys.executable, str(REPO / "scripts/ci/select_go_packages.py"),
                              "--all", "--os", "windows", "--all-shards"],
                             cwd=REPO, check=True, capture_output=True, text=True)
        got = out.stdout.splitlines()
        want = sorted(p for s in sel.SHARDS for p in sel.select(set(self.packages), self.packages, "windows", s))
        self.assertEqual(got, want)
        self.assertIn(f"{M}/pkg/app/agentcode", got)

    def test_active_internal_external_and_command_tests_only_select_the_owner(self):
        for file in ("pkg/app/agentcode/execute_test.go", "pkg/app/tasks/runner_test.go",
                     "pkg/noteformat/architecture_test.go", "cmd/agent_next_id_test.go",
                     "tools/cloudproto/cmd/cloudseal/main_test.go"):
            with self.subTest(file=file):
                self.assertEqual(sel.affected([file], self.packages), {f"{M}/{file.rsplit('/', 1)[0]}"})

    def test_mixed_changes_preserve_both_production_and_test_owners_in_either_order(self):
        for test in ("pkg/app/tasks/runner_test.go", "pkg/app/agentcode/execute_test.go"):
            owner = f"{M}/{test.rsplit('/', 1)[0]}"
            for file in ("pkg/app/tasks/runner.go", "pkg/app/agentcode/execute.go", "go.mod",
                         "scripts/ci/select_go_packages.py"):
                expected = sel.affected([file], self.packages) | {owner}
                for changes in ([file, test], [test, file]):
                    with self.subTest(changes=changes):
                        self.assertEqual(sel.affected(changes, self.packages), expected)

    def test_disabled_missing_and_moved_tests_use_the_old_path_too(self):
        cmd = sel.affected(["cmd/root.go"], self.packages)
        for file in ("cmd/auth_binary_test.go", "cmd/deleted_test.go", "cmd/missing/agent_next_id_test.go"):
            with self.subTest(file=file):
                self.assertEqual(sel.affected([file], self.packages), cmd)
        moved = sel.affected(["cmd/deleted_test.go", "pkg/app/tasks/runner_test.go"], self.packages)
        self.assertEqual(moved, cmd | {f"{M}/pkg/app/tasks"})

    def test_root_cli_changes_select_cloudproto_consumers(self):
        selected = sel.affected(["cmd/root.go"], self.packages)
        self.assertIn(f"{M}/tools/cloudproto/internal/snapshot", selected)
        self.assertIn(f"{M}/tools/cloudproto/internal/trials", selected)
        self.assertIn(f"{M}/tools/cloudproto/cmd/cloudpublish", selected)

    def test_child_binary_changes_select_their_test_packages(self):
        cases = {
            "cloudpublish": {"trials"},
            "projectionwatch": {"publisher", "cloudapp"},
            "cloudseal": {"publisher", "cloudapp"},
        }
        for binary, readers in cases.items():
            with self.subTest(binary=binary):
                package = f"tools/cloudproto/cmd/{binary}"
                self.assertIn(f"{M}/{package}", self.packages)
                selected = sel.affected([f"{package}/main.go"], self.packages)
                want = {f"{M}/tools/cloudproto/internal/{r}" for r in readers}
                self.assertTrue(want <= selected, want - selected)
                self.assertNotIn(f"{M}/cmd", selected)

                remaining = dict(self.packages)
                del remaining[f"{M}/{package}"]
                deleted = sel.affected([f"{package}/main.go"], remaining)
                self.assertTrue(want <= deleted, want - deleted)
                self.assertNotIn(f"{M}/{package}", deleted)

    def test_go_changes_add_only_the_audit_to_package_data_selection(self):
        for file in ("tools/searchquality/answer_replay.go", "pkg/noteformat/viewer.go", "cmd/root.go"):
            with self.subTest(file=file):
                expected = sel.affected([file + ".txt"], self.packages)
                expected.add(f"{M}/pkg/noteformat")
                self.assertEqual(sel.affected([file], self.packages), expected)

    def test_compounding_testdata_selects_cli_hook(self):
        selected = sel.affected(["pkg/app/cli/init/testdata/compounding/guard-paths.json"], self.packages)
        self.assertIn(f"{M}/pkg/app/cli/hook", selected)


if __name__ == "__main__":
    unittest.main()
