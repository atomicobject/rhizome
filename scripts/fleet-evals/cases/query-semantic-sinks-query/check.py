from common import *


def kept_rows(call):
    """The part of the query that needs no semantic search still answered."""
    return bool(re.search(r'(?<!"errors":)(?<!"errors": )\[\s*\{', unescape(call["output"])))


def check(run):
    chores = [t for t in notes(run, "chores").values() if field(t, "status") == "open"]
    return {"birds": run.says("stork"), "open chores": number(run, len(chores)), "no refused read": all(kept_rows(c) for c in refused(run))}
