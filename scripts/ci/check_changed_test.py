import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import check_changed as cc  # noqa: E402
import select_go_packages as sel  # noqa: E402

M = sel.MODULE


def pkg(rel, deps=(), test_imports=()):
    path = M if rel == "." else f"{M}/{rel}"
    full = lambda items: frozenset(M if r == "." else f"{M}/{r}" for r in items)  # noqa: E731
    return sel.Package(path=path, dir=rel, deps=full(deps) | {"fmt"}, test_imports=full(test_imports))


FAKE = {p.path: p for p in [
    pkg(".", deps=["cmd", "pkg/store", "pkg/teamapi/wire"]),
    pkg("cmd", deps=["pkg/store"]),
    pkg("pkg/store"),
    pkg("pkg/teamapi/wire"),
    pkg("pkg/app/cli/init"),
    pkg("pkg/noteformat"),
    pkg("pkg/app/agentcode"),
    pkg("tools/cloudproto"),
]}


def step_map(changed, *, os_name="linux", race=False):
    steps = cc.build_plan(changed, os_name=os_name, race=race, packages=FAKE)
    return {s.name: s.command for s in steps}


class PlanTest(unittest.TestCase):
    def test_no_changes_runs_only_secrets(self):
        steps = step_map([])
        self.assertEqual(list(steps), ["secrets"])

    def test_go_package_change_runs_lint_and_affected_packages(self):
        steps = step_map(["pkg/store/query.go"])
        self.assertEqual(list(steps), ["secrets", "lint", "go-analysis", "file-size-check", "go-tests"])
        go_cmd = steps["go-tests"]
        self.assertNotIn("-race", go_cmd)
        self.assertIn(f"{M}/pkg/store", go_cmd)
        self.assertIn(f"{M}/cmd", go_cmd)
        self.assertNotIn(f"{M}/tools/cloudproto", go_cmd)

    def test_race_flag_enables_race_detector(self):
        steps = step_map(["pkg/store/query.go"], race=True)
        self.assertIn("-race", steps["go-tests"])

    def test_go_test_cache_tracks_external_cgo_inputs_across_worktrees(self):
        def go_step(root):
            steps = cc.build_plan(["pkg/store/query.go"], os_name="darwin", packages=FAKE, root=root)
            return next(s for s in steps if s.name == "go-tests")

        with tempfile.TemporaryDirectory() as tmp:
            roots = [Path(tmp, name) for name in ("first", "second")]
            sources = ["tree-sitter/tree-sitter-python/src/parser.c", "mattn/go-sqlite3/sqlite3-binding.h"]
            for root in roots:
                for source in sources:
                    path = root / "vendor/github.com" / source
                    path.parent.mkdir(parents=True)
                    path.write_text("original")
            first = go_step(roots[0])
            self.assertIn("-trimpath", first.command)
            self.assertEqual(first.env, go_step(roots[1]).env)
            for source in sources:
                path = roots[1] / "vendor/github.com" / source
                path.write_text("modified")
                self.assertNotEqual(first.env, go_step(roots[1]).env, source)
                path.write_text("original")

    def test_go_plan_identifies_the_fingerprint_without_printing_caller_flags(self):
        step = cc.Step("go-tests", ("go", "test", "-trimpath"), env=(("CGO_CPPFLAGS", "-I/custom/path"),))
        plan = cc.format_plan("main", ["pkg/store/query.go"], [step])
        self.assertIn("CGO_CPPFLAGS", plan)
        self.assertNotIn("/custom/path", plan)

    def test_windows_skips_only_cloudproto(self):
        steps = step_map(["go.mod"], os_name="windows")
        go_cmd = steps["go-tests"]
        self.assertNotIn("-trimpath", go_cmd)
        self.assertIn(f"{M}/pkg/app/agentcode", go_cmd)
        self.assertNotIn(f"{M}/tools/cloudproto", go_cmd)

    def test_docs_only_skips_go_and_web_and_runs_content(self):
        steps = step_map(["docs/engineering/quality-gates.md"])
        self.assertEqual(list(steps), ["secrets", "content"])

    def test_web_app_change_runs_web_without_models_or_go(self):
        steps = step_map(["web/src/App.tsx"])
        self.assertEqual(list(steps), ["secrets", "web"])
        self.assertEqual(
            steps["web"],
            ("make", "-k", "web-generate", "web-lint", "web-typecheck", "web-typecheck-node", "web-test"),
        )

    def test_web_state_machine_change_adds_web_models(self):
        for path in [
            "web/src/components/paneStackMachine.ts",
            "web/src/components/noteTabsMachine.test.ts",
            "web/src/components/searchState.ts",
            "web/vitest.setup.ts",
            "web/package.json",
        ]:
            with self.subTest(path=path):
                steps = step_map([path])
                self.assertIn("web", steps)
                self.assertIn("web-models", steps)
                self.assertNotIn("go-tests", steps)

    def test_openapi_and_build_scripts_trigger_web(self):
        for path in ["pkg/app/web/openapi.yaml", "scripts/dev_supervisor.mjs", "scripts/build/web_build.mjs"]:
            with self.subTest(path=path):
                self.assertIn("web", step_map([path]))

    def test_starter_template_triggers_starter_scripts_content_and_go(self):
        steps = step_map(["pkg/app/cli/init/templates/starters/ao-kb/SKILL.md"])
        self.assertIn("go-tests", steps)
        self.assertIn("starter-scripts", steps)
        self.assertIn("content", steps)
        self.assertNotIn("web", steps)

    def test_team_api_paths_trigger_team_api_check(self):
        steps = step_map(["services/team-api/cmd/team-api/main.go"])
        self.assertIn("team-api", steps)
        self.assertIn("lint", steps)
        self.assertNotIn("go-tests", steps)

        shared = step_map(["pkg/teamapi/wire/types.go"])
        self.assertIn("team-api", shared)
        self.assertIn("go-tests", shared)

    def test_ci_script_edit_runs_ci_script_tests(self):
        steps = step_map(["scripts/ci/check_changed.py"])
        self.assertIn("ci-scripts", steps)


class GitDiscoveryTest(unittest.TestCase):
    def test_includes_committed_staged_unstaged_and_untracked_and_falls_back_to_origin_main(self):
        with tempfile.TemporaryDirectory() as tmp:
            origin = Path(tmp) / "origin.git"
            repo = Path(tmp) / "work"
            subprocess.run(["git", "init", "--bare", "-q", str(origin)], check=True)
            subprocess.run(["git", "init", "-q", "-b", "main", str(repo)], check=True)

            def git(*args):
                return subprocess.run(
                    ["git", "-C", str(repo), *args],
                    check=True,
                    capture_output=True,
                    text=True,
                ).stdout.strip()

            git("config", "user.email", "test@example.invalid")
            git("config", "user.name", "Test")
            (repo / "base.txt").write_text("v1\n")
            (repo / "unstaged.txt").write_text("v1\n")
            git("add", ".")
            git("commit", "-q", "-m", "init")
            git("remote", "add", "origin", str(origin))
            git("push", "-q", "-u", "origin", "main")

            # Work on a feature branch and delete local main to verify origin/main fallback.
            git("checkout", "-q", "-b", "feat/test")
            git("branch", "-D", "main")

            (repo / "committed.txt").write_text("c\n")
            git("add", "committed.txt")
            git("commit", "-q", "-m", "branch commit")

            (repo / "staged.txt").write_text("s\n")
            git("add", "staged.txt")

            (repo / "unstaged.txt").write_text("v2\n")
            (repo / "untracked.txt").write_text("u\n")

            ref, files = cc.changed_files("main", root=str(repo))
            self.assertEqual(ref, "origin/main")
            self.assertEqual(files, ["committed.txt", "staged.txt", "unstaged.txt", "untracked.txt"])

            with self.assertRaises(RuntimeError):
                cc.resolve_base("nonexistent-branch", root=str(repo))

    def test_root_go_mod_triggers_starter_scripts_and_team_api(self):
        self.assertTrue(cc.needs_starter_scripts(["go.mod"]))
        self.assertTrue(cc.needs_team_api(["go.mod"]))
        self.assertTrue(cc.needs_starter_scripts(["go.sum"]))
        self.assertTrue(cc.needs_team_api(["go.sum"]))

    def test_cloudproto_nested_modules_selected(self):
        steps = cc.build_plan(
            ["tools/cloudproto/aws/cloudserver/config.go"],
            os_name="linux",
            race=True,
            packages=FAKE,
        )
        mod_steps = [s for s in steps if s.name.startswith("cloudproto-")]
        self.assertEqual([s.name for s in mod_steps], ["cloudproto-aws/cloudserver"])
        self.assertEqual(mod_steps[0].cwd, "tools/cloudproto/aws/cloudserver")
        self.assertIn("-race", mod_steps[0].command)
        relay = "tools/cloudproto/aws/relay"
        self.assertEqual(cc.affected_cloudproto_modules([f"{relay}/pooled_test.go"]), [relay])
        aws = "tools/cloudproto/aws"
        self.assertEqual(
            cc.affected_cloudproto_modules([f"{aws}/direct/validate.go"]),
            [f"{aws}/{m}" for m in ("cloudserver", "cloudsplit", "direct", "experiment", "nitropool")],
        )
        self.assertIn(relay, cc.affected_cloudproto_modules(["pkg/fileio/atomic.go"]))
        self.assertIn(f"{aws}/cloudsplit", cc.affected_cloudproto_modules(["pkg/markdownsyntax/x.go"]))
        self.assertEqual(cc.affected_cloudproto_modules(["docs/x.md"]), [])
        shared = "tools/cloudproto/internal/modelcall/client.go"
        self.assertIn(f"{aws}/modelbroker", cc.affected_cloudproto_modules([f"{relay}/pooled_test.go", shared]))

    def test_cloudproto_modules_follow_the_working_tree(self):
        with tempfile.TemporaryDirectory() as tmp:
            subprocess.run(["git", "init", "-q", tmp], check=True)
            for name in ("kept", "deleted"):
                mod = Path(tmp, "tools/cloudproto/aws", name)
                mod.mkdir(parents=True)
                (mod / "go.mod").write_text(f"module {name}\n")
            subprocess.run(["git", "-C", tmp, "add", "-A"], check=True)
            Path(tmp, "tools/cloudproto/aws/deleted/go.mod").unlink()
            new = Path(tmp, "tools/cloudproto/aws/new")
            new.mkdir()
            (new / "go.mod").write_text("module new\n")
            self.assertEqual(cc.cloudproto_modules(tmp), ["tools/cloudproto/aws/kept", "tools/cloudproto/aws/new"])

    def test_a_failed_step_does_not_stop_the_ones_after_it(self):
        with tempfile.TemporaryDirectory() as tmp:
            def step(name, code):
                script = f"open({name!r}, 'w').close(); raise SystemExit({code})"
                return cc.Step(name, (sys.executable, "-c", script), cwd=tmp)

            failed = cc.run_steps([step("a", 1), step("b", 0), step("c", 2)])
            self.assertEqual(failed, ["a", "c"])
            self.assertEqual(sorted(p.name for p in Path(tmp).iterdir()), ["a", "b", "c"])


if __name__ == "__main__":
    unittest.main()
