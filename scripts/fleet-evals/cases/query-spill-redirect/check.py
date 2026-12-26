from common import *


def check(run):
    try:
        rows = json.loads(run.read("out/chores.json"))
    except ValueError:
        rows = []
    exports = run.commands(r"agent code execute|ontology query|ontology-query")
    return {"file": isinstance(rows, list) and len(rows) == 130, "answer": number(run, 16), "one export": len(exports) <= 2, "no refused read": clean(run)}
