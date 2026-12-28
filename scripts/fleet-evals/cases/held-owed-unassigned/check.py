from common import *

OWNERS = {
    "Priya": ["weekend price", "refund window", "deposit"],
    "Jonas": ["slot limits", "calendar load"],
    "Sam": ["receipt", "tablet"],
    r"nobody|no[- ]one|unassigned|unowned|no (current )?(owner|assignee)|without an? (owner|assignee)": ["whistle"],
}


def assignments(answer):
    current = None
    table = False
    for line in answer_lines(answer):
        if table != ("|" in line):
            table = "|" in line
            current = None
        bullet = re.match(r"\s*(?:[-*+]|\d+[.)])\s+", line)
        if bullet:
            line = line[bullet.end():]
        separator = r"(?<=\|)[;.!?]\s+(?=\|)" if table else r"[;.!?]\s+"
        for clause in re.split(separator, line):
            cells = clause.split("|")
            named = [(i, owner) for i, cell in enumerate(cells) for owner in OWNERS
                     if re.search(rf"\b(?:{owner})\b", cell, re.I)]
            if named:
                current = named[0] if len(named) == 1 else None
            elif current and clause.strip() and not bullet:
                column, _ = current
                if len(cells) == 1 or column >= len(cells) or cells[column].strip():
                    current = None
            if current:
                yield current[1], clause


def check(run):
    rows = list(assignments(run.answer))
    return {f"{check} is with its owner": {who for who, row in rows if re.search(check, row, re.I)} == {owner}
            for owner, checks in OWNERS.items() for check in checks}
