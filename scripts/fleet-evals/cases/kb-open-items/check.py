from common import *


def check(run):
    return {
        "all six": all(map(run.says, [r"who signs off|signs? off (a |on )?damaged", r"Ivo", r"scanner", r"longer docket", r"phone line", r"use bigger print|(want|ask|request)[^\n]{0,40}bigger print|bigger-print"])),
        "every failure gives its reason": all(re.search(r"message|Error", unescape(c["output"])) for c in refused(run)),
        "no refused read": clean(run),
    }
