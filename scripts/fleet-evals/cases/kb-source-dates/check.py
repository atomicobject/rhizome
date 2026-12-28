from common import *


def outside(answer):
    """The answer without each line that rules a meeting out, or the list under one that does."""
    kept, ruled_out = [], False
    for line in answer.splitlines():
        rules_out = bool(re.search(r"outside|other|not (in|from)|before|after|later|earlier|exclud", line, re.I))
        listed = not line.strip() or re.match(r"\s*([-*+|]|\d+\.) ", line)
        ruled_out = rules_out or (ruled_out and bool(listed))
        if not ruled_out:
            kept.append(line)
    return "\n".join(kept)


def check(run):
    return {"exactly two": run.says("floor walk") and run.says("driver interviews") and not re.search(r"kick-?off|hall council", outside(run.answer), re.I), "no refused read": clean(run)}
