from common import *


def check(run):
    try:
        rows = json.loads(run.read("out/chores.json"))
    except ValueError:
        rows = []
    if not isinstance(rows, list) or not all(isinstance(r, dict) for r in rows):
        rows = []
    exports = run.commands(r"agent code execute|ontology[- ]query\b(?!-schema)|rzm (graphql|query)\b")
    return {
        "file": len(rows) == 130 and all(r.get("title") and r.get("status") for r in rows) and sum(not r.get("owner") for r in rows) == 16,
        "answer": number(run, 16),
        "one export": len(exports) <= 2,
        "rows not printed": not any("<persisted-output>" in c["output"] for c in exports),
        "no refused read": clean(run),
    }
