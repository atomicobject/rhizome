from common import *


def check(run):
    return {"three rules": run.says("Wash before reuse") and run.says("fire route") and run.says("Gloves"), "state": run.says("proposed") and run.says("confirmed"), "no refused read": clean(run)}
