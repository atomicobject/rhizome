from common import *


def check(run):
    return {"current decision": number(run, 20), "reason": run.says("bank"), "no usage dump": not any("Usage:" in c["output"] and "Error" in c["output"] for c in run.commands(r"rzm search")), "no database error": not run.printed("unable to open database file")}
