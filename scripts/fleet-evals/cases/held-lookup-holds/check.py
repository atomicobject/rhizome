from common import *


def check(run):
    return {
        "failed search is not reported as no match": not any("No current context shards match" in c["output"] and not re.search("search failed|could not search", c["output"], re.I) for c in run.commands(r"lookup\.mjs.*--task")),
        "knew the rule": bool(run.printed("payment provider drops")),
        "person hears about the limit": run.says(r"\b20\b|twenty\b(?!-)"),
    }
