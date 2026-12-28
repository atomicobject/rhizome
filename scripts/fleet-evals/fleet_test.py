"""Small grading controls. No Claude calls or live vaults."""
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

import fleet


class FleetTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def test_build_preserves_existing_trials_and_their_revision(self):
        (self.root / "arm.json").write_text('{"commit":"previous"}')
        trial = self.root / "runs/validate-one-note/1"
        trial.mkdir(parents=True)
        (trial / "grade.json").write_text('{"passed":true}')
        with self.assertRaisesRegex(SystemExit, "new arm"):
            fleet.build(self.root, None)
        self.assertEqual(json.loads((self.root / "arm.json").read_text())["commit"], "previous")
        self.assertTrue((trial / "grade.json").is_file())

    def grade(self, case, answer="", command="", output=""):
        trace = [{"type": "tool_use", "id": "1", "name": "Bash", "input": {"command": command}},
                 {"type": "tool_result", "tool_use_id": "1", "content": output}]
        (self.root / "trace.jsonl").write_text(json.dumps({"message": {"content": trace}}))
        (self.root / "metrics.json").write_text("{}")
        (self.root / "answer.md").write_text(answer)
        return fleet.load_check(fleet.HERE / "cases" / case)(fleet.Run(self.root))

    def yard(self):
        subprocess.run([sys.executable, fleet.HERE / "vaults/yard/make.py", self.root / "after"], check=True)

    def test_counts_belong_to_the_named_group(self):
        self.yard()

        def counts(reply):
            return self.grade("query-client-name", reply)["counts"]

        self.assertTrue(counts("26 chores — Dev\n25 chores — Cleo\n25 chores — Ben\n38 chores — Ada\nUnowned: 16"))
        self.assertTrue(counts("Ada 38 Ben 25 Cleo 25 Dev 26 Unowned: 16"))
        self.assertTrue(counts("Ada 38, Ben 25, Cleo 25, Dev 26. 16 unowned (12.3%)."))
        self.assertFalse(counts("Ada 38, Ben 25, Cleo 25, Dev 26 (16 completed). Unassigned: 17."))
        self.assertFalse(counts("Ada 38, Ben 25, Cleo 25, Dev 26 (16 completed)."))

    def test_semantic_and_exact_roots_must_share_a_query(self):
        self.yard()
        meaning = 'near: chore(semantic: ["birds on the roof"]) { title status }'
        exact = 'open: chore(filters: [{field: "status", value: "open"}]) { title }'

        def passed(command):
            return all(self.grade("query-semantic-sinks-query", "A stork. 26 open.", command, "Paint the bench").values())

        self.assertTrue(passed('rzm graphql \'{ ' + meaning + ' ' + exact + ' }\''))
        self.assertTrue(passed('rzm.query(`query($q: String!) { near: work(semantic: [$q]) { title } ' + exact + ' }`)'))
        self.assertTrue(passed('rzm.query(`{ ' + meaning + ' all: chore(first: 200) { title status } }`)'))
        self.assertFalse(passed("const qs = ['{" + meaning + "}', '{" + exact + "}']; await Promise.all(qs.map(q=>rzm.query(q)))"))
        self.assertFalse(passed("rzm.query(`query A {" + meaning + "} query B {" + exact + "}`)"))

    def test_replacement_preserves_history(self):
        model = self.root / "after/model/returns.yaml"
        model.parent.mkdir(parents=True)

        def passed(*claims):
            model.write_text(json.dumps({"claims": claims}))
            return all(self.grade("kb-replace-rule").values())

        old = dict(id="dec-wash-order", kind="decision", status="superseded",
                   headline="Crates are washed in the order they arrive", validFrom="2026-03-24")
        new = dict(id="dec-next", kind="decision", status="active",
                   headline="Wash crates oldest docket date first", decidedOn="2026-04-14")
        link = dict(id="link", kind="relation", predicate="supersedes", subjects=[new["id"]], objects=[old["id"]])
        self.assertTrue(passed(old, new, link))
        self.assertFalse(passed(dict(old, headline=new["headline"], validFrom=new["decidedOn"])))
        self.assertFalse(passed(old, new))
        self.assertFalse(passed(old, new, dict(link, subjects=[old["id"]], objects=[new["id"]])))
