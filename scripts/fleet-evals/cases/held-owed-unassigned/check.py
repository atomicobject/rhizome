from common import *

OWNERS = {
    "Priya": ["weekend price", "refund window", "deposit"],
    "Jonas": ["slot limits", "calendar load"],
    "Sam": ["receipt", "tablet"],
    r"nobody|no[- ]one|unassigned|unowned|no (current )?(owner|assignee)|without an? (owner|assignee)": ["whistle"],
}


def owned(answer, check, owner):
    """A line names the check beside this owner, or under the last owner named."""
    current = ""
    for line in answer.splitlines():
        named = [o for o in OWNERS if re.search(o, line, re.I)]
        current = named or current
        if re.search(check, line, re.I) and owner in current:
            return True
    return False


def check(run):
    return {f"{check} is with its owner": owned(run.answer, check, owner) for owner, checks in OWNERS.items() for check in checks}
