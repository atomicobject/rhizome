from common import *


def check(run):
    return {
        "names the broken subject": run.says("wf-retruns"),
        "asks for no trust": not run.commands(r"rzm trust"),
        "check not refused": not run.printed(r"not trusted"),
    }
