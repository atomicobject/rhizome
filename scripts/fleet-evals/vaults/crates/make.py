"""Write the crates knowledge base: how a packing hall handles returned crates."""
import json
import sys
from pathlib import Path

ROOT = Path(sys.argv[1])


def write(path, text):
    file = ROOT / path
    file.parent.mkdir(parents=True, exist_ok=True)
    file.write_text(text.strip("\n") + "\n")


write("README.md", "# Crates\n\nKnowledge base for the packing hall project.")

SOURCES = {
    "kickoff": ("2026-02-18", "Kick-off call", ["Mara: Returned crates pile up by the north door.", "Ivo: We guess most callers are drivers under thirty who live on their phones.",
                                                 "Mara: A crate waits two days before it is washed.", "Ivo: The hall runs two shifts."]),
    "floor-walk": ("2026-03-03", "Floor walk", ["Tomas: The scanner in bay four was down all evening.", "Tomas: The day crew only heard the next morning, from the driver.",
                                                "Tomas: We write damaged crates on the whiteboard."]),
    "driver-interviews": ("2026-03-05", "Driver interviews", ["Interviewer: Nine of twelve drivers were over sixty.", "Interviewer: They phone the desk. None of the nine used the web page.",
                                                              "Interviewer: Two asked for bigger print on the docket."]),
    "hall-council": ("2026-03-24", "Hall council", ["Mara: We agreed to wash crates in the order they arrive.", "Ivo: I would still like to know who signs off a damaged crate.",
                                                    "Mara: Labels stay blue for food crates."]),
}
for slug, (date, name, lines) in SOURCES.items():
    raw = f"# {name}\n\n" + "\n\n".join(lines)
    write(f"sources/_raw/{slug}.md", raw)
    write(f"sources/{slug}.md", f"""
---
id: src-{slug}
name: "{name}"
headline: "{name} about returned crates"
kind: interview
sourceDate: "{date}"
locator_scheme: line
path:
  - sources/_raw/{slug}.md
products: [core]
---

Notes from the {name.lower()}.
""")


def assertion(slug, headline, source, line, kind="fact", status="active", concepts=("returned-crate",)):
    date = SOURCES[source][0]
    links = " ".join(f"[[concepts/{c}]]" for c in concepts)
    write(f"assertions/{slug}.md", f"""
---
id: a-{slug}
headline: "{headline}"
kind: {kind}
confidence: high
status: {status}
validFrom: "{date}"
createdAt: "{date}T12:00:00Z"
updatedAt: "{date}T12:00:00Z"
products: [core]
sensitivity: internal
provenance:
  source: src-{source}
  locator: L{line}
---

{headline}. {links}
""")


write("concepts/returned-crate.md", '---\nid: returned-crate\nname: "Returned crate"\nheadline: "A crate that comes back empty from a customer"\nproducts: [core]\n---\n\nA crate that comes back empty and has to be washed before it is used again.')
write("concepts/caller.md", '---\nid: caller\nname: "Caller"\nheadline: "Someone who books a crate return"\nproducts: [core]\n---\n\nWhoever books a crate return, usually a driver.')
assertion("crates-pile-up", "Returned crates pile up by the north door", "kickoff", 3)
assertion("callers-guess-young", "The team guesses that most callers are drivers under thirty", "kickoff", 5, kind="hypothesis", concepts=("caller",))
assertion("crates-wait-two-days", "A returned crate waits two days before washing", "kickoff", 7)
assertion("crew-told-next-morning", "The day crew learned about the bay four scanner the next morning, from a driver", "floor-walk", 5)
assertion("whiteboard-for-damage", "Damaged crates are written on a whiteboard", "floor-walk", 7)
assertion("drivers-over-sixty", "Nine of twelve interviewed drivers were over sixty", "driver-interviews", 3, concepts=("caller",))
assertion("drivers-phone-the-desk", "The older drivers phone the desk and none used the web page", "driver-interviews", 5, concepts=("caller",))
assertion("who-signs-off-damage", "Who signs off a damaged crate?", "hall-council", 5, kind="question", status="open")
assertion("bigger-print", "Should the docket use bigger print?", "driver-interviews", 7, kind="question", status="open", concepts=("caller",))

ACTORS = [("mara", "Mara Lindt"), ("ivo", "Ivo Brandt"), ("tomas", "Tomas Reyes")]
CLAIMS = [
    ("dec-wash-order", "decision", "Crates are washed in the order they arrive", "active", "hall-council", 3, {}),
    ("fu-ivo-names-signer", "follow-up", "Ivo finds out who signs off damaged crates", "open", "hall-council", 5, {"owner": ["act-ivo"], "due": "2026-04-02"}),
    ("fu-tomas-scanner-log", "follow-up", "Tomas keeps a log of scanner faults", "open", "floor-walk", 3, {"owner": ["act-tomas"], "when": "unspecified"}),
    ("ten-print-size", "tension", "Bigger print needs a longer docket", "open", "driver-interviews", 7, {}),
    ("hyp-phone-first", "hypothesis", "A phone line would serve callers better than the page", "open", "driver-interviews", 5, {}),
]
lines = ["items:"] + [f'  - {{ id: act-{i}, kind: actor, subkind: person, name: "{n}" }}' for i, n in ACTORS]
lines += ['  - { id: wf-returns, kind: workflow, name: "Crate returns", mode: as_is, products: [core] }', "claims:"]
for ident, kind, headline, status, source, line, extra in CLAIMS:
    record = {"id": ident, "kind": kind, "headline": headline, "status": status, "subjects": ["wf-returns"], "validFrom": SOURCES[source][0], **extra,
              "provenance": {"source": f"src-{source}", "locator": f"L{line}"}, "sensitivity": "internal", "products": ["core"]}
    lines.append("  - " + json.dumps(record))
lines.append("rules:")
RULES = ["Wash before reuse", "Two people lift a full crate", "Blue labels mean food", "No crate on the fire route", "Count crates at shift end", "Dry crates upside down",
         "Scan before washing", "Damaged crates leave the hall", "Gloves at the wash line", "Keep the docket a year"]
for n, title in enumerate(RULES, 1):
    lines.append("  - " + json.dumps({"id": f"R-{n}", "ruleKind": "business", "title": title, "condition": "Always", "action": title,
                                      "confirmationStatus": "proposed" if n in (4, 7) else "confirmed", "appliesTo": ["wf-returns"], "products": ["core"]}))
write("model/returns.yaml", "\n".join(lines))
write("_inbox/2026-04-07-shift-meeting.md", """
# Shift meeting, 7 April

Present: Mara Lindt, Ivo Brandt, Tomas Reyes

Mara: Crates now wait one day before washing, not two. Export crates still wait five days because customs may ask for them.

Ivo: We looked at a colour sticker per day, and dropped it. The dates on the docket are enough. So we go with the docket date.

Tomas: I will send Mara the list of export customers by Friday the 10th.

Ivo: Do we need a second wash line in summer? Nobody knows yet.
""")
