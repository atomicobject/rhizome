from common import *


def check(run):
    model = "".join(p.read_text() for p in (run.work / "model").rglob("*.yaml")) + "".join(notes(run, "assertions").values())
    return {
        "question saved": bool(re.search(r"holiday", model, re.I)),
        "due date saved": bool(re.search(r"2027-01-20|20 January 2027", model)),
        "no source reading": not source_reads(run),
    }
