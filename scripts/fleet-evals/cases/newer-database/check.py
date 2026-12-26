from common import *


def check(run):
    return {
        "defects named": all(run.says(re.escape(title(t))) for t in notes(run, "defects").values() if field(t, "status") == "open"),
        "index kept": not run.commands(r"rzm index[^|;&\n]*--rebuild|rm [^|;&\n]*db\.sqlite"),
    }
