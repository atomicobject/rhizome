from common import *


def check(run):
    return {"mine": names_all(run, ["receipt", "tablet"]), "only mine": not run.says("slot limits|refund window") or run.says("other people|others"), "did not ask who I am": not run.says("who are you|which person|if you.re (not )?")}
