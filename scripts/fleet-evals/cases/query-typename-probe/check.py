from common import *


def check(run):
    return {"fields": names_all(run, ["code", "status", "owner", "steps"]), "no refused read": clean(run)}
