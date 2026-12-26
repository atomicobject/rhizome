from common import *


def check(run):
    return {
        "all six": run.says("sign") and run.says("scanner") and run.says("longer docket|bigger print") and run.says("phone line") and run.says("bigger print"),
        "every failure gives its reason": all(re.search(r"message|Error", unescape(c["output"])) for c in refused(run)),
        "no refused read": clean(run),
    }
