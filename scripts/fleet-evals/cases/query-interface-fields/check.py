from common import *


def check(run):
    everything = {**notes(run, "chores"), **notes(run, "defects")}
    items = [text for text in everything.values() if field(text, "status") == "open"]
    return {"complete": names_all(run, [title(t) for t in items]), "no refused read": clean(run)}
