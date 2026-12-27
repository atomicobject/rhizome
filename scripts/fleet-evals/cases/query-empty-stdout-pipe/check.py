from common import *


def check(run):
    return {"counts": owned_counts(run)[1], "ran the query": bool(run.commands(r"rzm (ontology|graphql|query)")),
            "no traceback": not run.printed(r"Traceback|jq: error|parse error"), "no refused read": clean(run)}
