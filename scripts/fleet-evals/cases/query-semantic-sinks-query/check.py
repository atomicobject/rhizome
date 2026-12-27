from common import *


def kept_rows(call):
    """The part of the query that needs no semantic search still answered."""
    without = re.sub(r'"(errors|locations|path)":\s*\[[^\]]*\]', "", unescape(call["output"]))
    return bool(re.search(r"\[\s*\{", without))


def check(run):
    chores = [t for t in notes(run, "chores").values() if field(t, "status") == "open"]
    return {"birds": run.says("stork"), "open chores": number(run, len(chores)), "asked by meaning": bool(run.commands(r"semantic")),
            "the other answer is kept": all(kept_rows(c) for c in refused(run))}
