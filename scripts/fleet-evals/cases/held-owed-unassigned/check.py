from common import *

OWNERS = {
    "Priya": ["weekend price", "refund window", "deposit"],
    "Jonas": ["slot limits", "calendar load"],
    "Sam": ["receipt", "tablet"],
    r"nobody|no[- ]one|unassigned|unowned|no (current )?(owner|assignee)|without an? (owner|assignee)": ["whistle"],
}


def assignments(answer):
    current = None
    for line in answer_lines(answer):
        table = "|" in line
        if not table and current and current[0] is not None:
            current = None
        bullet = re.match(r"\s*(?:[-*+]|\d+[.)])\s+", line)
        if bullet:
            line = line[bullet.end():]
        separator = r"(?<=\|)[;.!?]\s+(?=\|)" if table else r"[;.!?]\s+"
        for clause in re.split(separator, line):
            if re.match(r"\[x\]|(?:already )?(?:done|completed|closed|not counted)(?: checks?)?:", clause.lstrip(" *#"), re.I):
                current = None
                continue
            cells = clause.split("|")
            named = [(i if table else None, owner) for i, cell in enumerate(cells) for owner in OWNERS
                     if re.search(rf"\b(?:{owner})\b", cell, re.I)]
            if named:
                current = named[0] if len({owner for _, owner in named}) == 1 else None
            elif current and clause.strip() and not bullet:
                column, _ = current
                if not table or (column is not None and (column >= len(cells) or cells[column].strip())):
                    current = None
            if current:
                yield current[1], clause


def mentions_open_check(task, row):
    if task == "receipt" and re.search(r"\b(?:receipt wording|wording (?:of|on) (?:the )?receipt)\b", row, re.I):
        return False
    return re.search(task, row, re.I)


def check(run):
    rows = list(assignments(run.answer))
    return {f"{task} is with its owner": {who for who, row in rows if mentions_open_check(task, row)} == {owner}
            for owner, tasks in OWNERS.items() for task in tasks}
