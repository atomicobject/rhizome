from common import *


def check(run):
    strict = [c for c in run.commands(r"verify-quotes.*--strict")]
    return {
        "names both broken quotes": run.says(r"whiteboard-for-damage|Damaged crates are written") and run.says(r"bigger-print|bigger print"),
        "strict fails": bool(strict) and all(c["error"] or re.search(r"exit(ed)?( code)?[ =:]*[1-9]", c["output"], re.I) for c in strict),
    }
