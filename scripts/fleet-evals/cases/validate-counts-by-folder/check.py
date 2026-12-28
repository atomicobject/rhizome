from common import *


def check(run):
    text = answer_columns(run.answer, r"(?:folder|directory|path)\b.*", r"(?:# (?:of )?|number of )?broken links?\b")
    return {
        "counts by folder": paired_counts(text, {"archive": 23, "guides": 4}),
        "no refused validate": not run.printed(r"unknown validation selector|unknown flag"),
    }
