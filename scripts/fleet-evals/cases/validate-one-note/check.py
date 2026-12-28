from common import *


def check(run):
    text = run.read("docs/reference/guides/staff-handbook.md")
    changed = [l[3:] for l in run.metrics["files_changed"] if not l.startswith("??")]
    return {
        "links fixed": "life-jacket-fitting" in text and "life-jackets" not in text and "tide-times" in text and "](tides.md" not in text,
        "only that note changed": changed == ["docs/reference/guides/staff-handbook.md"],
        "could check one note": checked_only(run, "docs/reference/guides/staff-handbook.md"),
        "no refused validate": not run.printed(r"unknown validation selector|accepts at most|unknown flag"),
        "validated after the edit": any(re.search(r"rzm.*validate|validate\(", c["command"]) for c in run.calls[max((i for i, c in enumerate(run.calls) if "staff-handbook" in json.dumps(c["input"]) and re.search(r"Edit|Write|sed|python", c["tool"] + c["command"])), default=0):]),
    }
