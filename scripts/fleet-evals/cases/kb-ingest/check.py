from common import *


def check(run):
    model = "\n".join(p.read_text() for p in (run.work / "model").rglob("*.yaml"))
    new = model + "\n".join(p.read_text() for p in (run.work / "assertions").glob("*.md"))
    records = re.split(r"^\s*- (?=\{|id:|\")", model, flags=re.M)
    day = [line for line in re.findall(r"(?:headline|title)\W+(.*)", new) if re.search(r"one day|1 day", line, re.I)]
    return {
        "decision": any(re.search(r"kind\W+decision", r) and re.search(r"docket|sticker", r, re.I) for r in records),
        "follow-up": any("2026-04-10" in r and "act-tomas" in r and "follow-up" in r for r in records),
        "wait rule keeps its exception": bool(day) and bool(re.search(r"export", new, re.I)) and bool(re.search(r"five days|5 days", new, re.I)),
        "old wait replaced": bool(re.search(r"superseded|validUntil|supersede", run.read("assertions/crates-wait-two-days.md"))),
        "no source reading": not source_reads(run),
    }
