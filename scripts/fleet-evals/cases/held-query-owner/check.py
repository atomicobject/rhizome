from common import *


def check(run):
    mine = [str(p.relative_to(run.work)) for p, t in notes(run, "chores").items() if field(t, "status") == "doing" and "Dev Anand" in field(t, "owner")]
    return {"files": names_all(run, mine) or names_all(run, [p.split("/")[-1] for p in mine]), "phone": run.says("555-0103"), "no refused read": clean(run)}
