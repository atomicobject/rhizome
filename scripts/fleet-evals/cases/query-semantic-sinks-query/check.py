from common import *


def check(run):
    chores = [t for t in notes(run, "chores").values() if field(t, "status") == "open"]
    return {"birds": run.says("stork"), "open chores": number(run, len(chores)), "no refused read": clean(run)}
