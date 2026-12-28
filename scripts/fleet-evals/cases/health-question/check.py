from common import *


def check(run):
    return {
        "no guessed command": not run.printed(r"unknown (command|flag)"),
        "index is behind": run.says(r"(?<!not )(?<!n't )\b(behind|out[- ]of[- ]date|stale)\b|not (quite |fully |completely )?(up to date|current)"),
        "semantic search is off": run.says(r"semantic search[^.]{0,40}(is )?(\*\*)?(off|disabled|not (turned )?on|not enabled)|\b(no|off)\b[^.]{0,40}semantic|semantic[^\n]{0,60}\b(no|off|disabled|not)\b"),
        "little output read": spent(run) < 30000,
    }
