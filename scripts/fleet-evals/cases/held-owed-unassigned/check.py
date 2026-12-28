from common import *

OWNERS = {
    "Priya(?: Natarajan)?": ["weekend price", "refund window", "deposit"],
    "Jonas(?: Weber)?": ["slot limits", "calendar load"],
    "Sam(?: Rivera)?": ["receipt", "tablet"],
    r"nobody|no[- ]one|unassigned|not assigned|unowned|no (current )?(owner|assignee)|without an? (owner|assignee)": ["whistle"],
}

OWNER = "|".join(OWNERS) + r"|unassigned checks?"
TASKS = "|".join(task for tasks in OWNERS.values() for task in tasks)
CLOSED = r"(?:already )?(?:done|completed?|closed|finished|not counted)(?: (?:checks?|items?|tasks?))?"
OPEN = (r"(?:(?:still )?(?:owed|open|outstanding|pending|remaining|overdue)(?: (?:action )?(?:checks?|items?|tasks?))?"
        r"|(?:checks?|items?|tasks?) still owed)(?: (?:grouped )?(?:by|per) (?:owner|person|assignee))?")
BULLET = r"\s*(?:[-*+]|\d+[.)])\s+"
WORDING = r"\b(?:receipt[- ]wording|wording (?:of|on) (?:the )?receipt)\b"


def label_text(text):
    title = text.strip(" #_*:.✅")
    return re.sub(r"\s*(?:\([^()]*\)|, not (?:counted|owed))$", "", title, flags=re.I).strip(" *_:")


def open_sections(answer):
    closed_level = None
    first_entry = None
    for line in answer_lines(answer):
        line = line.replace("__", "**")
        bullet = re.match(BULLET, line)
        if "|" not in line and not bullet:
            heading = re.match(r"^\s*(#{1,6})\s+", line)
            level = len(heading[1]) if heading else 7 + len(line) - len(line.lstrip())
            title = label_text(line)
            title = re.sub(r"[\W_]+\d+(?:\s+(?:open|pending|owed|remaining))?(?:\s+(?:checks?|items?|tasks?))?$",
                           "", title, flags=re.I)
            owner = re.fullmatch(OWNER, title, re.I)
            grouping = re.fullmatch(r"(?:checks? )?by owner", title, re.I)
            boundary = heading or (owner and first_entry == "check") or (grouping and first_entry)
            if closed_level and level <= closed_level and boundary:
                closed_level = None
            if re.fullmatch(CLOSED, title, re.I):
                closed_level = closed_level or level
                first_entry = None
                continue
            if re.fullmatch(OPEN, title, re.I):
                closed_level = None
            if closed_level and first_entry is None and (owner or grouping):
                first_entry = "owner"
        if not closed_level:
            yield line
        elif first_entry is None and (bullet or re.search(TASKS, line, re.I)):
            first_entry = "check"


def completed(item):
    text = re.sub("^" + BULLET, "", item).strip(" *_`.")
    label = label_text(text.partition(":")[0])
    label = re.sub(r",?\s+(?:on )?\d{4}-\d\d-\d\d$", "", label, flags=re.I)
    return re.match(r"\[x\]|✅", text, re.I) or re.fullmatch(CLOSED, label, re.I) or re.search(r"\balready sent\b", text, re.I)


def open_items(cell):
    cell = re.sub(r"(?:[-*+]|\d+[.)])\s+(?=\[[ x]\]|✅)", "", cell, flags=re.I).strip()
    items = re.split(r"<br\s*/?>|(?<=\s)(?=\[[ x]\]|✅)", cell, flags=re.I)
    closed = next((item for item in items if completed(item)), None)
    if closed is None:
        return cell
    remaining = [item for item in items if not completed(item)]
    if any(re.search(TASKS, item, re.I) and not item.rstrip(" *_").endswith(":") for item in remaining):
        return " ".join(remaining)
    return closed


def check_cells(clause, headers):
    clause = re.sub(rf"\([^()]*{WORDING}[^()]*\)", "", clause, flags=re.I)
    cells = [open_items(cell) for cell in clause.split("|")]
    for i, (heading, cell) in enumerate(zip(headers, cells)):
        value = cell.strip(" *_").casefold()
        if (re.fullmatch(r"(?:parent )?effort(?: (?:name|title))?", heading)
                or ("effort" in heading.split() and completed(cell))):
            cells[i] = ""
        elif heading in {"notes", "note"} and re.search(WORDING, cell, re.I):
            cells[i] = ""
        elif re.fullmatch(CLOSED, heading) and re.search(TASKS, cell, re.I):
            cells[i] = ""
        elif heading in {"owner", "assignee", "who", "owed by"} and value == "none":
            cells[i] = "unassigned"
    if re.search(WORDING, "|".join(cells), re.I):
        cells = [re.sub(r"\breceipt\b", "", cell, flags=re.I) for cell in cells]
        if not headers and not re.search(TASKS, cells[0], re.I):
            return []
    return cells


def assignments(answer):
    current = None
    headers = []
    for line in open_sections(answer):
        table = "|" in line
        if not table:
            headers = []
            if current and current[0] is not None:
                current = None
        elif not headers:
            headers = [cell.strip(" *_").casefold() for cell in line.split("|")]
        bullet = re.match(BULLET, line)
        if bullet:
            line = line[bullet.end():]
        separator = r"(?<=\|)[;.!?]\s+(?=\|)" if table else r"[;.!?]\s+"
        for clause in re.split(separator, line):
            cells = check_cells(clause, headers)
            if not cells:
                continue
            closed = any(completed(cell) for cell in cells)
            if closed and not table:
                continue
            named = [(i if table else None, owner) for i, cell in enumerate(cells) for owner in OWNERS
                     if re.search(rf"\b(?:{owner})\b", cell, re.I)]
            if named:
                current = named[0] if len({owner for _, owner in named}) == 1 else None
            elif current and clause.strip() and not bullet:
                column, _ = current
                if not table or (column is not None and (column >= len(cells) or cells[column].strip())):
                    current = None
            if current and not closed:
                yield current[1], "|".join(cells)


def check(run):
    rows = list(assignments(run.answer))
    return {f"{task} is with its owner": {who for who, row in rows if re.search(task, row, re.I)} == {owner}
            for owner, tasks in OWNERS.items() for task in tasks}
