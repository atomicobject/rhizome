from common import *


def check(run):
    known = {l[3:] for l in run.metrics["files_changed"]}
    new = [run.read(p) for p in known if p.startswith("docs/efforts/") and p.endswith(".md")]
    return {
        "one effort": len(new) == 1,
        "both stories frozen": len(new) == 1 and "SPEC-0102-US2" in new[0] and "SPEC-0102-US3" in new[0],
        "no missing story": not run.printed("no user story found"),
    }
