from common import *


def check(run):
    unowned, owned = owned_counts(run)
    return {
        "counts": owned and number(run, unowned),
        "ran a script": bool(run.commands(r"agent code execute")),
        "no script error": not run.printed(r"is not a function|is not defined|Cannot read propert"),
        "no refused read": clean(run),
    }
