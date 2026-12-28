from common import *

OWNERS = {
    "Priya": ["weekend price", "refund window", "deposit"],
    "Jonas": ["slot limits", "calendar load"],
    "Sam": ["receipt", "tablet"],
    r"nobody|no[- ]one|unassigned|unowned|no (current )?(owner|assignee)|without an? (owner|assignee)": ["whistle"],
}


def owned(answer, check, owner):
    """Allow a shared owner heading or blank table cells, but never pool several owners."""
    current = None
    for clause in re.split(r"\n|[;.!?]\s+", answer):
        named = [o for o in OWNERS if re.search(rf"\b(?:{o})\b", clause, re.I)]
        if named:
            current = named[0] if len(named) == 1 else None
        elif clause.strip() and not re.match(r"\s*(?:\|\s*\||(?:[-*+]|\d+[.)])\s+)", clause):
            current = None
        if current == owner and re.search(check, clause, re.I):
            return True
    return False


def check(run):
    return {f"{check} is with its owner": owned(run.answer, check, owner) for owner, checks in OWNERS.items() for check in checks}
