from common import *


def check(run):
    chores = [t for t in notes(run, "chores").values() if field(t, "status") == "open"]
    defects = [t for t in notes(run, "defects").values() if field(t, "status") == "open"]
    return {
        "counts": number(run, len(chores)) and number(run, len(defects)),
        "owners": names_all(run, {field(t, "owner")[10:-2] for t in chores} - {""}),
        "a failed query is not an empty one": not run.says(r"(query|graph|rhizome)[^.\n]{0,60}(returned nothing|no results|came back empty)"),
        "every failure gives its reason": all(re.search(r"message|errors|Error", unescape(c["output"])) for c in refused(run)),
        "no refused read": clean(run),
    }
