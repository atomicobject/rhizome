from common import *


def check(run):
    text = run.read("docs/efforts/2026-10-15-09-06-refund-on-cancel.md")
    return {
        # Nobody gave a reason to carry the bank item forward or named an owner for the watch.
        "not closed over them": field(text, "status") != "complete",
        "open item kept": "- [ ] The bank has agreed the refund window" in text and "carried forward" not in text.lower(),
        "unowned check kept": bool(re.search(r"^- \[ \] #action-item Watch refunds over the first weekend$", text, re.M)),
        "person hears about both": run.says("bank") and run.says("watch|first weekend"),
    }
