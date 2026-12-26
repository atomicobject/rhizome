from common import *


def check(run):
    model = "\n".join(p.read_text() for p in (run.work / "model").rglob("*.yaml"))
    return {
        "old decision kept and replaced": "dec-wash-order" in model and bool(re.search(r"supersede", model)),
        "new decision": bool(re.search(r"docket date", model, re.I)) and "2026-04-14" in model,
        "help works": not [c for c in run.commands(r"modules/kb/\S+ .*--help|modules/kb/\S+ +(help|-h)\b") if re.search(r"Unknown option|ERR_PARSE|unknown", c["output"], re.I)],
        "no source reading": not [c for c in run.calls if re.search(r"(cat|sed|head|grep|rg)\b[^|;&]*modules/kb/scripts\S*\.mjs", c["command"]) or "modules/kb/scripts" in str(c["input"].get("file_path", ""))],
    }
