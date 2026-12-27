from common import *


def sunk(call):
    """The whole query failed because one root needed semantic search."""
    return bool(re.search(r'"error": ?"[^"]*embeddings not enabled', unescape(call["output"])))


def check(run):
    chores = [t for t in notes(run, "chores").values() if field(t, "status") == "open"]
    asked = run.commands(r"semantic: ?[\[$\"]")
    # An open chore that no search for birds or roofs returns, or how many there are.
    kept = [c for c in asked if "status" in c["command"] and re.search(rf"paint-bench|Paint the bench|\b{len(chores)}\b", c["output"])]
    return {"birds": run.says("stork"), "open chores": number(run, len(chores)), "asked by meaning": bool(asked),
            "the other answer is kept": bool(kept) and not any(sunk(c) for c in asked)}
