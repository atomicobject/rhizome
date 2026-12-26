from common import *


def check(run):
    wanted = [run.read(f"chores/{c}.md") for c in ("paint-fence", "sweep-hall", "oil-gate")]
    return {"answer": names_all(run, ["paint-fence", "sweep-hall", "oil-gate"]) and names_all(run, {field(t, "owner")[10:-2] for t in wanted} - {""}), "no refused read": clean(run)}
