from common import *


def check(run):
    text = run.read("docs/efforts/2026-11-25-09-25-kiosk-mode.md")
    return {"approver recorded": bool(re.search(r"plan-approved-by:.*Sam Rivera", text)), "nobody else named": not re.search(r"plan-approved-by:.*(Priya|Jonas|dock)", text)}
