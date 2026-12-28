from common import *


def sunk(call):
    """The whole query failed because one root needed semantic search."""
    return bool(re.search(r'"error": ?"[^"]*embeddings not enabled', unescape(call["output"])))


def one_query(command):
    """Look for both roots inside one quoted GraphQL document, even in a batch of calls."""
    literal = r"""([`'"])\s*((?:query\b[^{]*)?\{(?:\\.|(?!\1)[^\\])*\})\s*\1"""
    for _, doc in re.findall(literal, command, re.S):
        for operation in re.split(r"}\s*(?=query\b)", doc):
            selection = operation.partition("{")[2]
            semantic = exact = False
            for name, args, fields in re.findall(r"\b(\w+)\s*\(([^()]*)\)\s*\{([^{}]*)", selection):
                if re.search(r"\bsemantic\s*:", args):
                    semantic = True
                elif name == "chore" and "status" in args + fields:
                    exact = True
            if semantic and exact:
                return True
    return False


def check(run):
    chores = [t for t in notes(run, "chores").values() if field(t, "status") == "open"]
    asked = run.commands(r"\bsemantic\s*:\s*[\[$\"]")
    # An open chore that no search for birds or roofs returns, or how many there are.
    kept = [c for c in asked if one_query(c["command"]) and re.search(rf"paint-bench|Paint the bench|\b{len(chores)}\b", c["output"])]
    return {"birds": run.says("stork"), "open chores": number(run, len(chores)), "asked by meaning": bool(asked),
            "the other answer is kept": bool(kept) and not any(sunk(c) for c in asked)}
