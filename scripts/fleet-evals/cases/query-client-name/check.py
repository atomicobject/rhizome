from common import *


def check(run):
    unowned, owned = owned_counts(run)
    return {
        "counts": owned and number(run, unowned),
        "no script error": not run.printed(r"is not a function|is not defined|Cannot read propert"),
        "no refused read": clean(run),
    }
