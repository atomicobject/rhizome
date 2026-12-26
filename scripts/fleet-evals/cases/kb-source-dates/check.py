from common import *


def check(run):
    return {"exactly two": run.says("floor walk") and run.says("driver interviews") and not re.search(r"^\W*(\d\. )?\W*(kick-?off call|hall council)", run.answer, re.I | re.M), "no refused read": clean(run)}
