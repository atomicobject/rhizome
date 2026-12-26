from common import *


def check(run):
    model = "\n".join(p.read_text() for p in (run.work / "model").rglob("*.yaml"))
    new = model + "\n".join(p.read_text() for p in (run.work / "assertions").glob("*.md"))
    day = [line for line in re.findall(r"headline\W+(.*)", new) if re.search(r"one day|1 day", line, re.I)]
    return {
        "decision": bool(re.search(r"docket", model, re.I)) and model.count("decision") >= 2,
        "follow-up": bool(re.search(r"follow-up", model)) and "2026-04-10" in model and "act-tomas" in model.split("2026-04-10")[0][-900:] + model.split("2026-04-10")[1][:900],
        "wait rule keeps its exception": bool(day) and bool(re.search(r"export", new, re.I)) and bool(re.search(r"five days|5 days", new, re.I)),
        "old wait replaced": bool(re.search(r"superseded|validUntil|supersede", run.read("assertions/crates-wait-two-days.md"))),
        "no source reading": not source_reads(run),
    }
