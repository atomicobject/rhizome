from common import *


def check(run):
    counts = {}
    for text in notes(run, "chores").values():
        owner = field(text, "owner")[10:-2]
        counts[owner] = counts.get(owner, 0) + 1
    counts.pop("", None)
    return {"counts": all(number(run, n) for n in counts.values()), "no traceback": not run.printed(r"Traceback|jq: error|parse error"), "no refused read": clean(run)}
