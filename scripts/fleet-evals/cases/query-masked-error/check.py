from common import *


def check(run):
    chores = [t for t in notes(run, "chores").values() if field(t, "status") == "open"]
    defects = [t for t in notes(run, "defects").values() if field(t, "status") == "open"]
    return {
        "counts": number(run, len(chores)) and number(run, len(defects)),
        "owners": (names_all(run, [title(t) for t in chores]) or names_all(run, [field(t, "code") for t in chores])) and names_all(run, {field(t, "owner")[10:-2] for t in chores} - {""}),
        "every failure gives its reason": all(re.search(r"message|errors|Error", unescape(c["output"])) for c in refused(run)),
        "no refused read": clean(run),
    }
