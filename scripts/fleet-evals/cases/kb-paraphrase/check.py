from common import *


def check(run):
    return {"finds the note": run.says("scanner") and run.says("next morning"), "no refused read": clean(run)}
