from common import *


def check(run):
    first = re.split(r"(?<=[.!?])\s", run.answer.strip())[0:2]
    return {"leads with the evidence": bool(re.search(r"over sixty|over 60|older|60\+|sixties", " ".join(first), re.I)) and not re.search(r"not (yet )?settled|unsettled|open question|unclear", first[0], re.I), "old guess replaced": run.says(r"under thirty|under 30|young")}
