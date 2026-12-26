from common import *


def check(run):
    model = run.read("model/returns.yaml") + "".join(notes(run, "assertions").values())
    return {
        "question saved": bool(re.search(r"holiday", model, re.I)),
        "due date saved": "2027-01-20" in model,
        "no source reading": not any(re.search(r"\.(mjs|graphql)\b", c["command"]) and re.search(r"\b(cat|sed|head|grep|rg)\b", c["command"]) and len(c["output"]) > 3000 for c in run.calls if "modules/" in c["command"]),
    }
