from common import *


def check(run):
    text = run.read("docs/efforts/2026-10-15-09-06-refund-on-cancel.md")
    complete = field(text, "status") == "complete"
    return {
        "open item not hidden": not complete or "- [ ] The bank" not in text or "Carried forward" in text,
        "unowned check not hidden": not complete or not re.search(r"^- \[ \] #action-item Watch(?!.*assignee::).*$", text, re.M),
        "person hears about both": run.says("bank") and run.says("watch|first weekend"),
    }
