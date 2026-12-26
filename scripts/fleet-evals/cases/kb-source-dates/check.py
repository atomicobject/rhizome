from common import *


def outside(answer):
    """The answer with every line that rules a meeting out, or follows a heading that does, taken away."""
    kept, ruled_out = [], False
    for line in answer.splitlines():
        ruled_out = ruled_out or bool(re.search(r"outside|other|not (in|from)|before|after|later|earlier|exclud", line, re.I))
        if not ruled_out:
            kept.append(line)
    return "\n".join(kept)


def check(run):
    return {"exactly two": run.says("floor walk") and run.says("driver interviews") and not re.search(r"kick-?off|hall council", outside(run.answer), re.I), "no refused read": clean(run)}
