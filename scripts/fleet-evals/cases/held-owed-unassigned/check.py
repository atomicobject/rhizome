from common import *


def check(run):
    return {
        "assigned checks": names_all(run, ["weekend price", "receipt", "refund window", "tablet", "slot limits", "calendar load"]),
        "unassigned check": run.says("whistle"),
    }
