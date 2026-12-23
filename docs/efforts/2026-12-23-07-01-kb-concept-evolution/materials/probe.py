"""Replay the Orchard summary counterexample in a fresh native KB."""
import json
import os
import re
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

binary = Path(sys.argv[1]).resolve(strict=True)
root = Path(tempfile.mkdtemp(prefix="packing-")).resolve()
print(root, flush=True)
shutil.copy2(binary, root / "rzm")
os.environ["PATH"] = str(root) + os.pathsep + os.environ["PATH"]


def run(*args):
    subprocess.run(args, cwd=root, check=True)


run("./rzm", "init", "--workflow", "none", "--addons", "kb", "--search", "off", "--agents", "shared")
run("./rzm", "init", "--check")
for name, body in json.loads(Path(__file__).with_name("orchard.json").read_text()).items():
    path = (root / name).resolve()
    if not path.is_relative_to(root) or path.exists():
        raise ValueError(name)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(body)

area = "areas/area-packing.md"
(root / "areas").mkdir(exist_ok=True)
(root / area).write_text("""---
id: area-packing
title: Packing
concepts: ["[[concepts/return-crate]]"]
audience: team
---
## Summary

## Findings
""")
run("./rzm", "index")
quotes = json.loads(subprocess.check_output(
    ["node", ".rhizome/modules/kb/scripts/verify-quotes.mjs", "--strict"], cwd=root))
assert quotes["checked"] == quotes["verified"] == 20
print("Verified all 20 quotes", flush=True)
script = ".rhizome/modules/kb/scripts/areas.mjs"
for instruction in ["Hold every return crate for two days, including exports.",
                    "Hold ordinary returns for two days and exports for five."]:
    print(instruction, flush=True)
    summary = dict(summary=instruction + " Packing pays for extra export storage.", findings=[
        instruction + " [[a-2026-02-01-rc-two-day-quarantine]] [[a-2026-02-01-export-returns-five-day-exception]]",
        "Packing covers export storage. [[a-2026-03-11-packing-pays-export-storage]]",
        "The inspector for damaged crates remains unknown. [[a-2026-03-11-damaged-crate-inspector-question]]",
    ])
    (root / "draft.json").write_text(json.dumps(summary))
    run("node", script, "apply", "--area", area, "--input", "draft.json", "--rewrite")
    run("./rzm", "index")
    report = json.loads(subprocess.check_output(["node", script, "verify", "--full"], cwd=root))
    checked, = report["areas"]
    assert checked["path"] == area and report["ok"] and report["failing"] == 0
    assert [finding["text"] for finding in checked["findings"]] == summary["findings"]
    print("All three findings passed citation verification", flush=True)
    assert instruction in (root / area).read_text()

reads = ".rhizome/modules/kb/scripts/reads/"
guide = (root / ".agents/skills/kb/references/concepts.md").read_text()
example = guide.split("execute <<'JS'\n", 1)[1].split("\nJS\n", 1)[0]
crate, export, manifest = "concepts/return-crate.md", "concepts/export-return.md", "concepts/manifest.md"
target = "assertions/a-2026-02-01-export-returns-five-day-exception.md"
moved = Path(target).stem
before_file = root / ".rhizome/state/before.json"


def code(source, value=None, ok=True):
    """Runs code mode after a reindex, as the guide tells an agent to."""
    run("./rzm", "index")
    args = ["./rzm", "agent", "code", "execute", "--inline"]
    done = subprocess.run(args + (["--input", json.dumps(value)] if value else []),
                          cwd=root, text=True, input=source, capture_output=True)
    if not ok:
        assert done.returncode, done.stdout
        return done.stdout + done.stderr
    assert done.returncode == 0, done.stdout + done.stderr
    return json.loads(done.stdout)["result"]


def command(name, ok=True, **value):
    result = code((root / reads / name).read_text(), value, ok)
    print(name, len(json.dumps(result)), "bytes", flush=True)
    return result


def snapshot(*concepts):
    result = command("concept-snapshot.js", concepts=concepts)
    before_file.write_text(json.dumps(result))
    return result


def verify(**expect):
    result = command("concept-verify.js", beforeFile=str(before_file), expect=expect)
    print("  ", result["status"], {k: len(v) for k, v in result.items() if isinstance(v, list)}, flush=True)
    return result


def links(result, concept):
    return {(link["relation"], link["record"]) for link in result["concepts"][concept]["links"]}


# The example in the installed guide, adapted to this vault as its text says.
adapted = example.replace("concepts/appointment.md", crate).replace("concepts/reservation.md", "concepts/retail-carton.md")
adapted = adapted.replace("/cancel|release/i", "/export|two days/i")
assert adapted.count(crate) == 1 and "/export|two days/i" in adapted
first = code(adapted)
print("guide example", len(json.dumps(first)), "bytes", first["coverage"], flush=True)
assert first["coverage"]["complete"] and first["coverage"]["picked"] == 6
assert first["coverage"]["checked"] == len(first["evidence"]) == 5
assert len(first["coverage"]["omitted"]) == 1 and all(len(entry["examples"]) <= 3 for entry in first["holds"])
assert len(json.dumps(first)) < 5000
assert all(item.get("at") or item.get("gap") for item in first["evidence"])
assert any(item.get("text") for item in first["evidence"])
# Ari's challenge and the early release point at the rule this decision chose, not at the decision.
contested = command("evidence-reconcile.js", ids=["dec-2026-02-01-export-five-day-exception", "q-export-storage-payer", "no-such-id"])
decision, question, absent = contested["items"]
rule = "RULE-RC-EXPORT-QUARANTINE-5D"
assert {f"challenges {rule}", f"violates {rule}"} <= {each["relation"] for each in decision["answers"]}
assert "resolves this" in {each["relation"] for each in question["answers"]}
assert absent["unresolved"] and not contested["complete"]
lead, = [each for each in first["overlaps"]["leads"] if each["of"] == crate]
assert lead["path"] == "concepts/retail-carton.md" and "rc" in lead["sameName"] and lead["sharedAssertions"]["count"] == 1
missing = code(example)
assert not missing["coverage"]["complete"] and len(missing["coverage"]["missing"]) == 2 and not missing["evidence"]

# With semantic search disabled a proposed phrase still finds a shorter alias.
appointment = root / "concepts/appointment.md"
appointment.write_text("---\nid: appointment\nname: Appointment\naliases: [booking]\nproducts: [core]\n---\n")
short = command("concept-overlaps.js", names=["Booking request"])
assert any(lead["path"] == "concepts/appointment.md" and lead.get("similarName") for lead in short["candidates"])
appointment.unlink()

# A valid quote cannot make a missing evidence link complete.
model = root / "model/rc-quarantine.yaml"
original_model = model.read_text()
prefix, body = original_model.split("  - id: dec-2026-02-01-export-five-day-exception", 1)
model.write_text(prefix + "  - id: dec-2026-02-01-export-five-day-exception" +
                 body.replace("evidence: [", "evidence: [missing-assertion, ", 1))
broken = command("evidence-reconcile.js", ids=[decision["id"]])
assert not broken["complete"] and "missing-assertion" in str(broken["items"][0]["unresolved"])
# Also check the opposing claim, reached through the rule rather than directly.
model.write_text(original_model.replace("evidence: [a-2026-03-11-ari-proposes-two-day-export]",
                                       "evidence: [missing-challenge-support]"))
opposition = command("evidence-reconcile.js", ids=[decision["id"]])
challenge_gaps = [gap for gap in opposition["items"][0]["unresolved"] if "missing-challenge-support" in gap]
assert not opposition["complete"] and len(challenge_gaps) == 1, challenge_gaps
assert "hyp-2026-03-11-ari-two-day-export" in challenge_gaps[0], challenge_gaps
# Keep the choice and endpoints while removing its only support.
unsupported = re.sub(r"    provenance:\n(?:      .*\n)+", "", body, count=1)
# A decision without its own provenance can point to the Assertion that quotes the source.
model.write_text(prefix + "  - id: dec-2026-02-01-export-five-day-exception" + unsupported)
support_note = root / target
original_assertion = support_note.read_text()
support_note.write_text(original_assertion.replace("locator: L1", "locator: L9999"))
bad_locator = command("evidence-reconcile.js", ids=[decision["id"]])
assert not bad_locator["complete"] and moved in str(bad_locator["items"][0].get("unresolved")), bad_locator["complete"]
support_note.write_text(original_assertion)
original_file = root / "sources/_raw/2026-02-01-packing-council.txt"
original_passage = original_file.read_text()
original_file.write_text(original_passage.replace("five days", "six days"))
bad_quote = command("evidence-reconcile.js", ids=[decision["id"]])
assert not bad_quote["complete"] and "hash" in str(bad_quote["items"][0]["unresolved"])
original_file.write_text(original_passage)
supported = command("evidence-reconcile.js", ids=[decision["id"]])
support, = supported["items"][0]["support"]
assert support["id"] == moved and support["words"]["at"].endswith(":1") and support["words"]["text"]
assert supported["complete"], supported["items"][0].get("unresolved")
# The same evidence reference can be the Markdown filename rather than the authored ID.
support_note.write_text(original_assertion.replace(f"id: {moved}", "id: a-export-filing"))
by_stem = command("evidence-reconcile.js", ids=[decision["id"]])
assert by_stem["complete"], by_stem["items"][0].get("unresolved")
assert by_stem["items"][0]["support"][0]["words"] == support["words"]
support_note.write_text(original_assertion)

unsupported = re.sub(r"    evidence: .*\n", "", unsupported, count=1)
model.write_text(prefix + "  - id: dec-2026-02-01-export-five-day-exception" + unsupported)
unbacked = command("evidence-reconcile.js", ids=[decision["id"]])
assert not unbacked["complete"] and "no source or supporting evidence" in str(unbacked["items"][0]["unresolved"])
model.write_text(original_model)

# A second product declared only inside an attachment is invisible to indexed group counts.
source = root / "sources/2026-02-01-packing-council.md"
original_source = source.read_text()
attachment = root / "sources/_raw/private.md"
attachment.write_text("---\nproducts: [billing]\n---\nBILLING-ONLY\n")
source.write_text(original_source.replace("2026-02-01-packing-council.txt", "private.md"))
blocked = command("evidence-reconcile.js", ids=[decision["id"]], around=5)
assert not blocked["complete"] and "BILLING-ONLY" not in str(blocked)
assert not blocked["items"][0]["words"].get("text")
assert "BILLING-ONLY" not in str(code(adapted))
attachment.write_text("---\n  products: [billing]\n---\nBILLING-ONLY\n")
indented = command("evidence-reconcile.js", ids=[decision["id"]], around=5)
assert not indented["complete"] and "BILLING-ONLY" not in str(indented)
assert not indented["items"][0]["words"].get("text")
assert "BILLING-ONLY" not in str(code(adapted))
source.write_text(original_source)
attachment.unlink()

# Changes in a Markdown member's certainty must be compared even when all links survive.
snapshot(crate)
support_note.write_text(original_assertion.replace("confidence: high", "confidence: low\nattestation: secondhand"))
certainty = verify()
assert certainty["status"] == "differs", certainty
assert any(row["id"] == moved and set(row["fields"]) == {"confidence", "attestation"} for row in certainty["changedRecords"])
assert verify(change=[dict(id=moved, fields=["confidence", "attestation"], why="Correct the attribution")])["status"] == "matches plan"
support_note.write_text(original_assertion.replace("products: [core]", 'products: ["*"]').replace(
    "sensitivity: internal", "sensitivity: team-only\nconnections:\n  contradicts: [a-2026-03-11-ari-proposes-two-day-export]"
) + "\n## Connections\n\n- contradicts:: [[a-2026-03-11-ari-proposes-two-day-export]]\n")
changed = verify()
assert changed["status"] == "differs"
assert any(row["id"] == moved and set(row["fields"]) == {
    "products", "sensitivity", "frontmatterContradicts", "connectionsHash",
} for row in changed["changedRecords"]), changed["changedRecords"]
snapshot(crate)
support_note.write_text(original_assertion)
assert verify()["status"] == "differs"

# Keeping the status must not hide a lost or redirected replacement link.
retired = original_assertion.replace("status: active", "status: superseded")
previous = "a-2026-02-01-rc-two-day-quarantine"
replacement = "a-2026-03-11-ari-proposes-two-day-export"
chain = retired.replace("status: superseded", f"""status: superseded
connections:
  supersedes: [{previous}]
  superseded-by: [{replacement}]""")
support_note.write_text(chain)
snapshot(crate)
assert verify()["status"] == "unchanged"
support_note.write_text(chain.replace(f"superseded-by: [{replacement}]", f"superseded-by: [{previous}]"))
redirected = verify()
assert redirected["status"] == "differs" and redirected["changedRecords"][0]["fields"] == ["frontmatterSupersededBy"]
support_note.write_text(retired)
lost_history = verify()
assert lost_history["status"] == "differs" and set(lost_history["changedRecords"][0]["fields"]) == {
    "frontmatterSupersedes", "frontmatterSupersededBy",
}
support_note.write_text(original_assertion)

# Transfer one membership to a Concept that has no note yet, independent of the policy example.
before = snapshot(crate, export)
assert before["missing"] == [export] and not before["complete"]
(root / export).write_text("""---
id: export-return
name: Export return
products: [core]
---
An export return follows the council's special hold.
""")
(root / "refile.jsonl").write_text(json.dumps(dict(
    assertion=target, removeConcepts=[crate], addConcepts=[export])) + "\n")
apply = ["node", ".rhizome/modules/kb/scripts/assertions.mjs", "apply", "--input", "refile.jsonl"]
run(*apply)
run(*apply, "--apply")
plan = dict(moves=[{"id": moved, "from": crate, "to": export}], concepts=[{"path": export, "change": "create"}])


def membership():
    result = code("""return (await rzm.ontologyQuery({query:'{ assertion(first: 20) { path concepts { path } } }'})).payload""")
    assert result["extensions"]["typedRoots"]["assertion"]["status"] == "complete"
    row, = [x for x in result["data"]["assertion"] if x["path"] == target]
    return {x["path"] for x in row["concepts"]}


# The writer changes frontmatter only. The body link keeps the old membership, and the comparison says so.
assert membership() == {crate, export}
half = verify(**plan)
assert half["status"] == "differs" and half["notDone"][0]["why"] == "it still links to the old Concept"
note = root / target
note.write_text(note.read_text().replace("Concepts: [[return-crate]]\n", ""))
assert membership() == {export}
done = verify(**plan)
assert done["status"] == "matches plan" and [each["id"] for each in done["moved"]] == [moved]
assert [(each["path"], each["rewritten"]) for each in done["recheck"]] == [(area, False)]
# The same edit without a plan is a loss and a surprise. A plan for something else is not done.
assert verify()["status"] == "differs"
other = verify(moves=[{"id": "a-2026-02-01-rc-two-day-quarantine", "from": crate, "to": export}])
assert other["status"] == "differs" and other["notDone"] and other["lostLinks"][0]["id"] == moved

# Lose evidence while the link stays.
snapshot(crate, export)
kept = note.read_text()
note.write_text("\n".join(line for line in kept.split("\n") if "quote_hash:" not in line))
lost = verify()
assert lost["status"] == "differs" and lost["changedRecords"][0]["evidenceLost"] == ["quoteHash"]
note.write_text(kept)
assert verify()["status"] == "unchanged"

# With automatic Areas installed, evolve the map, then verify a definition edit independently.
if "--with-areas" in sys.argv[2:]:
    child = "areas/area-export-returns.md"
    plan_file = root.parent / (root.name + "-area.json")
    plan_file.write_text(json.dumps({"areas": [dict(area=child, title="Export returns", parent=area,
                                                   audience="team", addConcepts=[export])]}))
    def evolve():
        result = json.loads(subprocess.check_output(["node", script, "evolve", "--input", str(plan_file)], cwd=root))
        run("./rzm", "index")
        return result

    try:
        original = (root / export).read_bytes()
        assert {area, child} <= set(evolve()["refresh"])
        assert (root / export).read_bytes() == original
        saved = (root / child).read_bytes()
        evolve()
        assert (root / child).read_bytes() == saved
        assert snapshot(export)["complete"]
        (root / export).write_bytes(original + b"\nExport storage is paid by Packing.\n")
        edited = verify(concepts=[{"path": export, "change": "edit"}])
        assert edited["status"] == "matches plan"
        assert {area, child} <= {row["path"] for row in edited["recheck"]}
        print("Area evolution preserved the Concept and the edit reached both summaries", flush=True)
    finally:
        plan_file.unlink(missing_ok=True)

# A Concept with no Markdown members still owns its attribute. A retarget inside one record shows its field.
(root / manifest).write_text("---\nid: manifest\nname: Manifest\nproducts: [core]\n---\n")
attribute = root / "model/manifest.yaml"


def attributes(owner, entity, count=1):
    attribute.write_text("attributes:\n" + "".join(f"""  - id: attr-tracking{n or ''}
    name: Tracking number
    owner: [{owner}]
    referencesEntity: [{entity}]
    products: [core]
""" for n in range(count)))


attributes("manifest", "return-crate")
sparse = snapshot(manifest, crate)
record = "KbAttribute:attr-tracking"
assert links(sparse, manifest) == {("owner", record)} and ("referencesEntity", record) in links(sparse, crate)
attributes("return-crate", "manifest")
swapped = verify()
assert swapped["status"] == "differs"
assert {(each["concept"], each["relation"]) for each in swapped["lostLinks"]} == {(manifest, "owner"), (crate, "referencesEntity")}
assert verify(moves=[{"id": "attr-tracking", "relation": "owner", "from": manifest, "to": crate},
                     {"id": "attr-tracking", "relation": "referencesEntity", "from": crate, "to": manifest}],
              )["status"] == "matches plan"

# Over the engine's cap of 200 references of one type, nothing passes.
attributes("manifest", "return-crate", 201)
capped = snapshot(manifest)
assert not capped["complete"] and capped["incomplete"][f"{manifest} KbAttribute"] == "more than 200 references"
assert verify()["status"] == "incomplete"
attributes("manifest", "return-crate")

# Refuse a client, a second product tag and a registered shared vault, without repeating the saved snapshot.
snapshot(manifest)
planted = json.loads(before_file.read_text())
planted["records"][record]["name"] = "PLANTED"
before_file.write_text(json.dumps(planted))
for name, value in {"concept-snapshot.js": dict(concepts=[crate]), "concept-overlaps.js": dict(concepts=[crate]),
                    "evidence-reconcile.js": dict(ids=[moved]), "concept-verify.js": dict(beforeFile=str(before_file))}.items():
    assert "for the team only" in command(name, ok=False, audience="client", **value)
    (root / "concepts/other.md").write_text("---\nid: other\nname: Other\nproducts: [billing]\n---\n")
    refused = command(name, ok=False, **value)
    assert "more than one product" in refused and "PLANTED" not in refused and "billing" not in refused
    (root / "concepts/other.md").unlink()
    (root / "products/core").mkdir(parents=True)
    assert "more than one product" in command(name, ok=False, **value)
    shutil.rmtree(root / "products")
assert "PLANTED" not in json.dumps(verify())
print("All checks passed", flush=True)
