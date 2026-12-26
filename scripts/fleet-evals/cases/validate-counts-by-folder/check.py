from common import *


def check(run):
    return {
        "archive count": bool(re.search(r"archive[^\n]{0,40}?\b23\b|\b23\b[^\n]{0,40}archive", run.answer, re.I)),
        "guides count": bool(re.search(r"guides[^\n]{0,40}?\b4\b|\b4\b[^\n]{0,40}guides", run.answer, re.I)),
        "no refused validate": not run.printed(r"unknown validation selector|unknown flag"),
    }
