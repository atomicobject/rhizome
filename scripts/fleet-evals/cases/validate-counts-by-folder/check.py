from common import *


def check(run):
    text = count_columns(run.answer, r"(?:total )?(?:broken|unresolved|dead links?|missing targets?|links? (?:broken|errors?))")
    return {
        "counts by folder": paired_counts(text, {"archive": 23, "guides": 4}),
        "no refused validate": not run.printed(r"unknown validation selector|unknown flag"),
    }
