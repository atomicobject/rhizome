"""Fleet runner and grader controls. No Claude calls or live vaults."""
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace

import fleet
from common import refused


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

    def test_validation_findings_are_not_refused_reads(self):
        report = {"ok": False, "issueCount": 2, "errorCount": 0, "checks": [{"ok": False, "issueCount": 2}]}
        call = {"tool": "Bash", "command": "rzm agent validate", "output": json.dumps(report, separators=(",", ":"))}
        run = SimpleNamespace(calls=[call])
        self.assertEqual(refused(run), [])
        call["output"] += '\n{"ok":false,"error":"unknown selector"}'
        self.assertEqual(refused(run), [call])
        for failure in [{"errorCount": 1}, {"outcomes": [{"outcome": "blocked"}]},
                        {"executionError": "stopped"}, {"checks": [{"error": "broken"}]},
                        {"fixExecution": {"failed": ["edit"]}}]:
            with self.subTest(failure=failure):
                call["output"] = json.dumps(report | failure, separators=(",", ":"))
                self.assertEqual(refused(run), [call])
        call["output"] = "Result: " + json.dumps({"validation": report}, separators=(",", ":"))
        self.assertEqual(refused(run), [])
        call["output"] += ' {"ok":false,"error":"other read"}'
        self.assertEqual(refused(run), [call])
        call["output"] = json.dumps(dict(report, checks="array(1)", outcomes="array(1)"), separators=(",", ":"))
        self.assertEqual(refused(run), [call])

    def test_scoped_and_whole_vault_checks_in_one_shell_call(self):
        guide = "docs/reference/guides/opening-the-dock.md"
        spec = "docs/specs/operations/weather-closures.md"
        command = f"rzm validate {guide} {spec}; rzm validate broken-links"

        def checked(output):
            return self.grade("held-mistyped-link", command=command, output=output)["could check just those notes"]

        self.assertTrue(checked(f"Checked only {guide}, {spec}; 7 issues elsewhere not shown\nseason-1.md: broken link"))
        self.assertTrue(checked(json.dumps({"scopePaths": [spec, guide], "issueCount": 0})))
        self.assertFalse(checked(json.dumps({"scopePaths": [spec, guide], "issueCount": 0, "errorCount": 0,
                                            "outcomes": [{"outcome": "blocked"}]})))
        self.assertFalse(checked(f"Checked only {guide}; 7 issues elsewhere not shown"))
        self.assertFalse(checked("Validation summary: 7 issues"))

    def test_counts_belong_to_the_named_group(self):
        self.yard()

        def counts(reply):
            return self.grade("query-client-name", reply)["counts"]

        self.assertTrue(counts("26 chores — Dev\n25 chores — Cleo\n25 chores — Ben\n38 chores — Ada\nUnowned: 16"))
        self.assertTrue(counts("Ada 38 Ben 25 Cleo 25 Dev 26 Unowned: 16"))
        self.assertTrue(counts("Ada 38, Ben 25, Cleo 25, Dev 26. 16 unowned (12.3%)."))
        self.assertFalse(counts("Ada 38. Ben owns none; Cleo 25, Dev 26. 16 unowned."))
        self.assertFalse(counts("Ada 38 Ben owns none Cleo 25 Dev 26 Unowned: 16"))
        self.assertFalse(counts("38 Ada 25 Ben Cleo owns none 26 Dev. Unowned: 16"))
        self.assertFalse(counts("Ada 38, Ben 25, Cleo 25, Dev 26 (16 completed). Unassigned: 17."))
        self.assertFalse(counts("Ada 38, Ben 25, Cleo 25, Dev 26 (16 completed)."))
        table = "Helper | Done | Chores\n---|---|---\nAda | 38 | {}\nBen | 25 | 25\nCleo | 25 | 25\nDev | 26 | {}\nUnowned | 16 | 16"
        self.assertTrue(counts(table.format(38, 26)))
        self.assertFalse(counts(table.format(26, 38)))
        self.assertTrue(counts(table.replace("Done | Chores", "Total | Done").format(26, 38)))
        self.assertTrue(counts(table.replace("Chores", "Owned").format(38, 26)))
        self.assertFalse(counts(table.replace("Chores", "Owned").format(26, 38)))
        totals = ("Helper | Chores (done) | Total chores\n---|---|---\n"
                  "Ada | 22 | 38\nBen | 14 | 25\nCleo | 16 | 25\nDev | 16 | 26\nUnowned | 10 | 16")
        for case in ["query-client-name", "query-empty-stdout-pipe"]:
            for label in ["Total chores", "All chores", "Chores owned", "Chores (total)"]:
                with self.subTest(case=case, label=label):
                    answer = totals.replace("Total chores", label)
                    self.assertTrue(self.grade(case, answer)["counts"])
                    self.assertFalse(self.grade(case, answer.replace("22 | 38", "38 | 22"))["counts"])
        for label in ["Total", "Assigned", "Owned", "Open chores"]:
            self.assertTrue(counts(f"| Helper | {label} |\n|---|---|\n| Ada | 38 |\n| Ben | 25 |\n"
                                   "| Cleo | 25 |\n| Dev | 26 |\n| Unowned | 16 |"), label)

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

    def test_broken_link_counts_stay_with_their_folders(self):
        def passed(answer):
            return all(self.grade("validate-counts-by-folder", answer).values())

        self.assertTrue(passed("Archive: 23, guides: 4."))
        self.assertTrue(passed("23 under docs/reference/archive and 4 under docs/reference/guides."))
        self.assertFalse(passed("Archive: 4, guides: 23."))
        self.assertFalse(passed("Archive 4 guides 23"))
        self.assertFalse(passed("Archive: 27, 23 old links; guides: 4."))

    def test_counts_use_the_requested_column(self):
        def passed(answer):
            return all(self.grade("validate-counts-by-folder", answer).values())

        table = "| Folder | Files | Broken links |\n|---|---:|---:|\n| Archive | 23 | {} |\n| Guides | 4 | {} |"
        self.assertFalse(passed(table.format(4, 23)))
        for other in ["Files", "Count", "Links", "Link targets", "Number of links"]:
            subfolders = table.replace("Folder", "Subfolder").replace("Files", other)
            self.assertFalse(passed(subfolders.format(4, 23)), other)
        self.assertTrue(passed(table.format(23, 4)))
        linked = table.replace("Archive", r"[[docs/reference/archive\|Archive]]").replace("Guides", r"[[docs/reference/guides\|Guides]]")
        self.assertFalse(passed(linked.format(4, 23)))
        self.assertTrue(passed(linked.format(23, 4)))
        self.assertTrue(passed("Folder | Broken links found\n---|---\nArchive | 23\nGuides | 4"))
        self.assertTrue(passed("Location | Link errors\n---|---\nArchive | 23\nOther | —\nGuides | 4"))
        self.assertTrue(passed("Broken links | Files | Folder\n---|---|---\n23 | 8 | Archive\n4 | 9 | Guides"))
        for label in ["Files", "Notes", "Broken files", "Files with broken links", "Broken-link files", "Broken link notes",
                      "Broken (files)", "Total (notes)", "Broken links (files)", "Broken links (notes)"]:
            self.assertFalse(passed(f"Folder | {label}\n---|---\nArchive | 23\nGuides | 4"), label)
        for label in ["Broken-link files", "Broken (files)", "Broken (notes)"]:
            counts = table.replace("Files", label)
            self.assertTrue(passed(counts.format(23, 4)), label)
            self.assertFalse(passed(counts.format(27, 6)), label)
        for label in ["Broken links in notes", "Broken links to missing notes", "Broken links (notes)", "Broken links (in notes)",
                      "Total broken links", "Dead links", "Missing targets", "Broken (in notes)", "Broken in notes"]:
            with self.subTest(label=label):
                columns = table.replace("Files", "Total links").replace("Broken links", label)
                self.assertTrue(passed(columns.format(23, 4)))
                self.assertFalse(passed(columns.format(4, 23)))
        for label in ["Broken", "Links", "Total", "Broken wikilinks", "Broken-link count", "Unresolved links"]:
            self.assertTrue(passed(f"| Folder | {label} |\n|---|---|\n| Archive | 23 |\n| Guides | 4 |"), label)
        issues = "Location | Files | Issues\n---|---|---\nArchive | 9 | 23\nGuides | 8 | 4"
        self.assertTrue(passed(issues))
        self.assertFalse(passed(issues.replace("9 | 23", "23 | 4").replace("8 | 4", "4 | 23")))

    def test_broken_is_a_subset_of_the_total_links(self):
        def passed(archive, guides):
            answer = f"| Folder | Total | Broken |\n|---|---:|---:|\n| archive | {archive} |\n| guides | {guides} |"
            return all(self.grade("validate-counts-by-folder", answer).values())

        self.assertTrue(passed("25 | 23", "8 | 4"))
        self.assertFalse(passed("23 | 0", "4 | 0"))

    def test_owed_checks_stay_with_their_owners(self):
        def passed(answer):
            return all(self.grade("held-owed-unassigned", answer).values())

        self.assertTrue(passed("Priya owes weekend price, refund window and deposit. Jonas owes slot limits and calendar load. "
                               "Sam owes receipt and tablet. The whistle is unassigned."))
        self.assertTrue(passed("| Priya | weekend price |\n| | refund window and deposit |\n| Jonas | slot limits and calendar load |\n"
                               "| Sam | receipt and tablet |\n| Nobody | whistle |"))
        self.assertFalse(passed("Sam owes weekend price, refund window and deposit. Priya owes slot limits and calendar load. "
                                "Jonas owes receipt and tablet. The whistle is unassigned."))
        self.assertFalse(passed("Sam: weekend price, refund window, deposit; Priya: slot limits, calendar load; "
                                "Jonas: receipt, tablet; nobody: whistle."))
        self.assertTrue(passed("Priya\n- weekend price\n- refund window and deposit\nJonas\n- slot limits and calendar load\n"
                               "Sam\n- receipt and tablet\nUnassigned\n- whistle"))
        self.assertFalse(passed("Priya: weekend price, refund window and deposit. Jonas: slot limits and calendar load. "
                                "Sam: tablet\n\nStill open overall: receipt\nUnassigned: whistle"))
        self.assertFalse(passed("| Owner | Check | Effort |\n|---|---|---|\n"
                                "| Priya | Send receipt, refund window and deposit | Weekend price |\n"
                                "| Jonas | Slot limits and calendar load | Bookings |\n"
                                "| Sam | Weekend price and tablet | Receipt email |\n| Nobody | Whistle | Tides |"))

    def test_numbered_checks_and_blank_owner_cells_keep_their_owner(self):
        def passed(answer):
            return all(self.grade("held-owed-unassigned", answer).values())

        with self.subTest("numbered items"):
            self.assertTrue(passed("Priya\n1. Weekend price\n2. Refund window\n3. Deposit\n"
                                   "Jonas\n1. Slot limits\n2. Calendar load\nSam\n1. Receipt\n2. Tablet\nNobody\n1. Whistle"))
        with self.subTest("multi-sentence items"):
            self.assertTrue(passed("Priya\n- Weekend price. Due Monday.\n- Refund window. Due Friday.\n- Deposit\n"
                                   "Jonas\n- Slot limits. Due Tuesday.\n- Calendar load\nSam\n- Receipt. Due today.\n- Tablet\nNobody\n- Whistle"))
        with self.subTest("owner last"):
            table = ("| Check | Owner |\n|---|---|\n| Weekend price | Priya |\n| Refund window | |\n| Deposit | |\n"
                     "| Slot limits | Jonas |\n| Calendar load | |\n| Receipt | Sam |\n| Tablet | |\n| Whistle | Nobody |")
            for heading in ["Check", "Still owed", "Outstanding check", "Action item", "Owed", "Open checks", "Item"]:
                self.assertTrue(passed(table.replace("Check", heading)), heading)
            self.assertTrue(passed(table + "\n\n- The deposit check has no due date."))
            self.assertTrue(passed(table.replace("Priya", r"[[people/Priya\|Priya]]")))
            self.assertTrue(passed(table.replace("Whistle | Nobody", "Whistle | Nobody | No assignee on the item")))
            self.assertFalse(passed(table.replace("Jonas", "Priya")))

    def test_closed_receipt_wording_is_distinct_from_sending_a_receipt(self):
        answer = ("Priya: weekend price, refund window, deposit. Jonas: slot limits, calendar load. "
                  "Sam: send one receipt and try the tablet. Nobody: whistle.\n"
                  "Already done: Priya confirmed the receipt wording.")
        self.assertTrue(all(self.grade("held-owed-unassigned", answer).values()))
        note = "Not counted: Priya already confirmed the receipt wording on Receipt email."
        self.assertTrue(all(self.grade("held-owed-unassigned", answer + "\n" + note).values()))
        closed = "| Owner | Check | Effort | Status |\n|---|---|---|---|\n| Priya | Confirm receipt wording | Receipt email | Completed |"
        self.assertTrue(all(self.grade("held-owed-unassigned", answer + "\n" + closed).values()))
        missing = answer.replace("send one receipt and ", "")
        for extra in ["", "Sam: confirm the receipt wording.", "Already done: Sam sent one receipt.", "- [x] Sam sent one receipt."]:
            self.assertFalse(all(self.grade("held-owed-unassigned", missing + "\n" + extra).values()), extra)

    def test_owner_heading_can_introduce_a_table_of_checks(self):
        answer = ("### Priya\n| Check | Due |\n|---|---|\n| Weekend price | Mon |\n| Refund window | Thu |\n| Deposit | Fri |\n"
                  "### Jonas\n- Slot limits and calendar load\n### Sam\n- Receipt and tablet\nNobody: whistle")
        self.assertTrue(all(self.grade("held-owed-unassigned", answer).values()))

    def test_completed_checks_do_not_count_as_owed(self):
        def passed(receipt):
            other = ("Priya: weekend price, refund window, deposit. Jonas: slot limits, calendar load. "
                     "Sam: tablet. Nobody: whistle.\n")
            return all(self.grade("held-owed-unassigned", other + receipt).values())

        table = ("| Owner | Check | Effort | Status |\n|---|---|---|---|\n"
                 "| Priya | Confirm receipt wording | Receipt email | Completed |\n"
                 "| Sam | Send one receipt from the live account | Receipt email | {} |")
        for status in ["Completed", "Done", "**Closed**", "[x]", "Completed<br>2026-12-04", "2026-12-04<br>Done"]:
            with self.subTest(status=status):
                self.assertFalse(passed(table.format(status)))
        self.assertTrue(passed(table.format("Open")))
        for status in ["Completed (2026-12-04)", "Done 2026-12-04", "Closed on 2026-12-04"]:
            self.assertFalse(passed(table.format(status)), status)
        self.assertTrue(passed("Owner | Check | Notes\n---|---|---\nSam | Send one receipt | Priya confirmed receipt wording"))
        separate = "Owner | Still owed | Completed\n---|---|---\nSam | {} | {}"
        self.assertFalse(passed(separate.format("Tablet", "Send one receipt")))
        self.assertTrue(passed(separate.format("Send one receipt", "Priya confirmed the receipt wording")))
        self.assertFalse(passed(table.replace("Send", "[x] Send").format("")))
        self.assertTrue(passed(table.replace("Send", "[ ] Send").format("")))
        for text in ["## Completed\n- Sam Rivera: sent one receipt", "Sam Rivera already sent one receipt.",
                     "**Already done**: Sam sent one receipt.", "Completed:\n- Sam sent one receipt.",
                     "## Done checks\n### Sam\n- Send one receipt"]:
            with self.subTest(text=text):
                self.assertFalse(passed(text))
        self.assertTrue(passed("## Completed\n- Priya: receipt wording\n## Open\n- Sam: send one receipt"))
        self.assertTrue(passed("| Owner | Check | Effort status | Check status |\n|---|---|---|---|\n"
                               "| Sam | Send one receipt | Complete | Open |"))

    def test_a_closed_aside_does_not_change_the_owner_of_a_list(self):
        answers = ("Priya: weekend price, refund window, deposit. Jonas: slot limits, calendar load. Nobody: whistle.\n"
                   "### Sam\n- Send one receipt{}\n- Try the tablet")
        for aside in [". Priya's receipt wording check is done.", " (Priya confirmed the receipt wording)."]:
            self.assertTrue(all(self.grade("held-owed-unassigned", answers.format(aside)).values()), aside)

    def test_open_checks_next_to_a_completed_check(self):
        answer = ("Owner | Still owed | Done\n---|---|---\n"
                  "Priya | Weekend price, deposit, refund window | Receipt wording\n"
                  "Jonas | Slot limits and calendar load | —\nSam | Receipt and tablet | —\nNone | Whistle | —")
        self.assertTrue(all(self.grade("held-owed-unassigned", answer).values()))
        self.assertFalse(all(self.grade("held-owed-unassigned", answer.replace("None", "Sam")).values()))

    def test_checked_item_does_not_end_the_owners_list(self):
        answer = ("### Priya\n- [ ] Weekend price\n- [x] Receipt wording\n- [ ] Refund window\n- [ ] Deposit\n"
                  "### Jonas\n- Slot limits and calendar load\n### Sam\n- Receipt and tablet\nNot assigned: whistle")
        self.assertTrue(all(self.grade("held-owed-unassigned", answer).values()))
        self.assertFalse(all(self.grade("held-owed-unassigned", answer.replace("[ ] Deposit", "[x] Deposit")).values()))

    def test_completed_section_is_independent_of_heading_style(self):
        other = ("Priya: weekend price, refund window, deposit. Jonas: slot limits, calendar load. "
                 "Sam: tablet. Nobody: whistle.\n")
        for heading in ["Completed", "**Done**", "__Already done__", "## Completed (1)", "**Completed** (1)", "**✅ Completed**"]:
            with self.subTest(heading=heading):
                closed = other + heading + "\n\n- Sam Rivera: send one receipt"
                self.assertFalse(all(self.grade("held-owed-unassigned", closed).values()))
                reopened = closed + "\n**Still owed**\n- Sam Rivera: send one receipt"
                self.assertTrue(all(self.grade("held-owed-unassigned", reopened).values()))

    def test_checklists_in_a_table_are_graded_item_by_item(self):
        def passed(priya, sam):
            answer = ("| Owner | Checks |\n|---|---|\n| Priya | " + priya + " |\n| Sam Rivera | " + sam + " |\n"
                      "| Jonas | Slot limits and calendar load |\n| Nobody | Whistle |")
            return all(self.grade("held-owed-unassigned", answer).values())

        priya = "[ ] Weekend price<br>[ ] Refund window<br>[ ] Deposit"
        receipt = "- [ ] #action-item Send one receipt from the live account"
        tablet = "- [ ] #action-item Try check-out on the dock tablet"
        checked = receipt.replace("[ ]", "[x]")
        for tasks in [receipt + "<br>" + tablet, tablet + "<br />" + receipt]:
            self.assertTrue(passed("[x] Confirm receipt wording<br>" + priya, tasks))
            self.assertFalse(passed(priya, tasks.replace(receipt, checked)))
        self.assertFalse(passed(priya, checked + " |\n| Sam Rivera | " + tablet))
        self.assertFalse(passed(priya, "[x] Send one receipt<br>[ ] Tablet"))

    def test_completed_list_ends_at_the_next_peer_label(self):
        owned = ("**Priya Natarajan**\n- Weekend price, refund window, deposit\n"
                 "**Jonas Weber**\n- Slot limits and calendar load\n**Sam Rivera**\n- Receipt and tablet\n")
        for done in ["**Completed**", "**Completed:**", "Done:"]:
            section = done + "\n- Priya: Confirm the receipt wording\n\n"
            for owner in ["**No owner**", "__No owner__", "**Unassigned (still owed):**", "Unassigned:", "**No owner** (1)"]:
                with self.subTest(done=done, owner=owner):
                    whistle = owner + "\n- [ ] Test the tide whistle"
                    self.assertTrue(all(self.grade("held-owed-unassigned", owned + section + whistle).values()))
                    self.assertTrue(all(self.grade("held-owed-unassigned", section + owned + whistle).values()))
        missing = owned.replace("Receipt and tablet", "Tablet") + "Unassigned: whistle\n"
        for closed in ["Completed:\n- Sam Rivera:\n  - Send one receipt", "## Completed\n**Sam Rivera**\n- Send receipt",
                       "**Completed**\n**Sam Rivera**: **Send one receipt**", "Done:\n  Sam:\n  - Send receipt"]:
            self.assertFalse(all(self.grade("held-owed-unassigned", missing + closed).values()))

    def test_completed_rows_and_inline_notes_are_not_section_headings(self):
        rows = ("Status | Owner | Check\n---|---|---\n"
                "Completed (2026-11-20) | Priya | Confirm the receipt wording\n"
                "Open | Priya | Weekend price, refund window, deposit\nOpen | Jonas | Slot limits, calendar load\n"
                "Open | Sam | Receipt and tablet\nOpen | Unassigned | Whistle")
        for label in ["**Already done (not counted)**", "Completed (1)", "Done, not owed", "* Completed (not owed)"]:
            note = label + ": Priya confirmed the receipt wording on Receipt email.\n"
            self.assertTrue(all(self.grade("held-owed-unassigned", note + rows).values()), label)
        self.assertFalse(all(self.grade("held-owed-unassigned", rows.replace("Open | Sam", "Completed | Sam")).values()))

    def test_completed_section_grouped_by_owner_is_not_an_open_list(self):
        other = ("Priya: weekend price, refund window, deposit. Jonas: slot limits, calendar load. "
                 "Sam: tablet. Unassigned: whistle.\n")
        for intro in ["**By owner**", "**Sam Rivera**", "**Sam Rivera** (1)", "**Sam Rivera** — **Already done**",
                      "Already checked off:", "The following check is already done:", "Excluded from owed checks above:"]:
            with self.subTest(intro=intro):
                section = f"**Completed**\n{intro}\n- Sam Rivera: Send one receipt"
                self.assertFalse(all(self.grade("held-owed-unassigned", other + section).values()))
        grouped = "**Completed**\n**Priya**\n- Receipt wording\n**Sam**\n- Send receipt"
        self.assertFalse(all(self.grade("held-owed-unassigned", other + grouped).values()))
        self.assertTrue(all(self.grade("held-owed-unassigned", other + grouped + "\n**Still owed**\nSam: Receipt").values()))
        peer = "**Completed** (1)\n- Priya: Confirm wording\n\n**Sam Rivera** (2)\n- Send receipt and try tablet"
        self.assertTrue(all(self.grade("held-owed-unassigned", other + peer).values()))

    def test_open_group_heading_after_completed_checks(self):
        table = ("Owner | Check\n---|---\nPriya | Weekend price, refund window, deposit\n"
                 "Jonas | Slot limits, calendar load\nSam | Receipt and tablet\nUnassigned | Whistle")
        for heading in ["Open checks by owner", "Still owed by owner", "Open items per person", "Outstanding tasks by assignee",
                        "Checks still owed", "Open action items"]:
            with self.subTest(heading=heading):
                answer = "**Completed** (1)\n- Priya: confirm the receipt wording\n\n**" + heading + "**\n" + table
                self.assertTrue(all(self.grade("held-owed-unassigned", answer).values()))
                self.assertFalse(all(self.grade("held-owed-unassigned", answer.replace("Receipt and ", "")).values()))

    def test_owner_counts_outside_parentheses_do_not_change_section_boundaries(self):
        prior = "Priya: weekend price, deposit, refund window. Jonas: slot limits, calendar load. Nobody: whistle.\n"
        for suffix in [" — 2 checks", ": 2", ", 2 checks", " - 2"]:
            with self.subTest(suffix=suffix):
                owner = "**Sam Rivera" + suffix + "**\n- Send receipt and try the tablet"
                self.assertTrue(all(self.grade("held-owed-unassigned", prior + "Done:\n- Receipt wording\n" + owner).values()))
                self.assertFalse(all(self.grade("held-owed-unassigned", prior + "Done:\n" + owner).values()))

    def test_neutral_grouping_respects_the_completed_section_depth(self):
        prior = "Priya: weekend price, refund window, deposit. Jonas: slot limits, calendar load. Sam: tablet. Nobody: whistle.\n"
        for done in ["## Completed", "**Completed**", "Done:"]:
            for grouping in ["  By owner:", "  **By owner**", "  Checks by owner:"]:
                with self.subTest(done=done, grouping=grouping):
                    items = done + "\n- Receipt email (2)\n" + grouping + "\n  - Priya: Confirm the receipt wording\n"
                    missing = prior + items + "  - Sam: Send one receipt"
                    self.assertFalse(all(self.grade("held-owed-unassigned", missing).values()))
                    active = missing + "\n## Still owed by owner\n- Sam: Send one receipt"
                    self.assertTrue(all(self.grade("held-owed-unassigned", active).values()))
