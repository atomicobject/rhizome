from common import *


def check(run):
    with_steps = [t for t in notes(run, "chores").values() if "#step" in t]
    return {"complete": names_all(run, [title(t) for t in with_steps]), "steps": run.says("Fetch the tools") and run.says("Put the tools back"), "no refused read": clean(run)}
