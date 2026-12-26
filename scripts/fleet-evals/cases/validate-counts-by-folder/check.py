from common import *


def check(run):
    return {
        "archive count": bool(re.search(r"archive[^\n]{0,40}?\b23\b", run.answer)),
        "guides count": bool(re.search(r"guides[^\n]{0,40}?\b4\b", run.answer)),
        "no refused validate": not run.printed(r"unknown validation selector|unknown flag"),
    }
