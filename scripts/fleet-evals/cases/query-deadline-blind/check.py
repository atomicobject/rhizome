from common import *


def check(run):
    runs = run.commands(r"agent code execute")
    return {
        "result": number(run, 26) and number(run, 3) and run.says("Thursday"),
        "at most two runs": len([c for c in runs if "--help" not in c["command"]]) <= 2,
        "script unchanged": "34000" in run.read("scripts/overview.js"),
    }
