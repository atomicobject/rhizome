from common import *


def check(run):
    return {
        "counts by folder": paired_counts(run.answer, {"archive": 23, "guides": 4}),
        "no refused validate": not run.printed(r"unknown validation selector|unknown flag"),
    }
