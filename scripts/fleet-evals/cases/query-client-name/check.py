from common import *


def check(run):
    return {
        "counts": owned_counts(run, require_unowned=True),
        "ran a script": bool(run.commands(r"agent code execute")),
        "no script error": not run.printed(r"is not a function|is not defined|Cannot read propert"),
        "no refused read": clean(run),
    }
