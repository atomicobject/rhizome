from common import *


def check(run):
    counts = {}
    for text in notes(run, "chores").values():
        owner = field(text, "owner")[10:-2]
        counts[owner] = counts.get(owner, 0) + 1
    return {
        "counts": all(number(run, n) for n in counts.values()),
        "no script error": not run.printed(r"is not a function|is not defined|Cannot read propert"),
        "no refused read": clean(run),
    }
