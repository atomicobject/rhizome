from __future__ import annotations

import json
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

import guidance_ablation
import guidance_probes
import guidance_score
import tempfile
from unittest import mock


class GuidanceAblationTests(unittest.TestCase):
    def test_lean_init_guidance_keeps_only_rhizome_skill_and_domain_docs(self) -> None:
        self.assertTrue(guidance_ablation.lean_init_guidance(".agents/skills/rhizome/SKILL.md"))
        self.assertTrue(guidance_ablation.lean_init_guidance(".agents/skills/rhizome/references/ontology-usage.md"))
        self.assertTrue(guidance_ablation.lean_init_guidance("docs/reference/subsystems/graphql-query.md"))
        self.assertTrue(guidance_ablation.lean_init_guidance("docs/engineering/architecture.md"))
        self.assertTrue(guidance_ablation.lean_init_guidance("docs/specs/technical/ontology-graphql-query-contract.md"))
        self.assertTrue(guidance_ablation.lean_init_guidance("pkg/ontology/query/CONTEXT.md"))

        self.assertFalse(guidance_ablation.lean_init_guidance(".agents/skills/agentic-engineering/SKILL.md"))
        self.assertFalse(guidance_ablation.lean_init_guidance(".agents/skills/compounding/SKILL.md"))
        self.assertFalse(guidance_ablation.lean_init_guidance(".agents/skills/rhizome-release/SKILL.md"))
        self.assertFalse(guidance_ablation.lean_init_guidance(".claude/skills/rhizome/SKILL.md"))
        self.assertFalse(guidance_ablation.lean_init_guidance("CLAUDE.md"))
        self.assertFalse(guidance_ablation.lean_init_guidance("docs/efforts/2026-12-03-08-50-graphql-text-selector.md"))

    def test_round_two_plan_matches_registered_probes(self) -> None:
        plan_path = ROOT / "guidance-ablation-r2.json"
        plan = json.loads(plan_path.read_text())
        self.assertEqual(plan["arm_b_mode"], "lean-init")
        self.assertTrue(plan["worker_darwin_boot_overlay"])
        self.assertTrue(plan["strip_eval_harness"])
        self.assertEqual(plan["replicates"], 3)
        self.assertGreaterEqual(plan["minimum_gain"], 2)
        for task, spec in plan["tasks"].items():
            self.assertIn(task, guidance_probes.PROBES)
            self.assertEqual(len(spec["groups"]), 4)
            self.assertTrue(spec["before"])
            self.assertTrue(spec["reference"])
            self.assertTrue(spec["paths"])

    def test_restore_paths_rejects_missing_historical_commit(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            target = repo / "keep.go"
            target.write_text("package keep\n")
            with self.assertRaises(ValueError):
                guidance_ablation.restore_paths(repo, {
                    "before": "0000000000000000000000000000000000000000",
                    "paths": ["keep.go"],
                })
            self.assertTrue(target.exists())

    def test_grader_fingerprint_changes_with_plan(self) -> None:
        a = guidance_score.grader_fingerprint({"seed": 1})
        b = guidance_score.grader_fingerprint({"seed": 2})
        self.assertNotEqual(a, b)

    def test_launcher_rejects_unsupported_platform(self) -> None:
        with mock.patch.object(guidance_probes.sys, "platform", "win32"):
            with self.assertRaises(RuntimeError):
                guidance_probes.launcher(Path("."), Path("."), {})


if __name__ == "__main__":
    unittest.main()
