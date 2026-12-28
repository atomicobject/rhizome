from common import *


def check(run):
    queries = [c for c in run.calls if c["tool"] == "Bash" and re.search(r"\brzm\b", c["command"]) and re.search(r"\bhelper\b[^{}]*\{|--file\b", c["command"])]
    return {"answer": names_all(run, ["Ada Quist", "555-0103"]), "first query works": bool(queries) and queries[0] not in refused(run), "no refused read": clean(run)}
