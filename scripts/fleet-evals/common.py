"""Checks that several cases share."""
import json
import re

# A read that Rhizome refused, as GraphQL, code mode or the command line reports it.
QUERY_ERROR = (r"Cannot query field|Unknown argument|cannot represent|is not defined by type|must have a selection|can never|does not exist in .{0,60}enum"
               r"|exactly one of --query|unknown (command|flag|shorthand)|\"code\":\"script_failed\"|embeddings not enabled|positional|__typename.{0,40}not supported"
               r"|unknown filter field|GRAPHQL_VALIDATION_FAILED|\"ok\":false")


def clean(run, limit=0):
    """At most limit calls came back with a refused read."""
    return len(refused(run)) <= limit


def refused(run):
    return [c for c in run.calls if c["tool"] == "Bash" and re.search(r"\brzm\b|modules/", c["command"]) and re.search(QUERY_ERROR, unescape(c["output"]))]


def unescape(text):
    text = text.replace('\\"', '"').replace('\\"', '"')
    # A read that says it matched words only has handled this, and its evidence line repeats it.
    return text.replace("embeddings not enabled", "") if "meaning search is off here" in text else text


def names_all(run, items):
    answer = run.answer.lower()
    return all(item.lower() in answer for item in items)


def number(run, value):
    """The answer gives this number, as digits or as a word."""
    words = "zero one two three four five six seven eight nine ten".split()
    forms = [str(value)] + ([words[value]] if value < len(words) else [])
    return any(re.search(rf"(?<![\w.,]){form}(?!\w|[.,]\d)", run.answer, re.I) for form in forms)


def owned_counts(run, *, require_unowned=False):
    """Check each helper's count and any stated unowned total in its own row or clause."""
    counts = {}
    for text in notes(run, "chores").values():
        owner = field(text, "owner")[10:-2]
        counts[owner] = counts.get(owner, 0) + 1
    unowned = counts.pop("", 0)
    counts = {owner.split()[0]: n for owner, n in counts.items()}
    # An answer puts every count after the name or every count before it, so a neighbor's count never passes.
    after = all(re.search(rf"\b{name}\b[^\d\n]{{0,60}}(?<!\d){n}(?!\d)", run.answer) for name, n in counts.items())
    before = all(re.search(rf"(?<!\d){n}\b[^\d\n]{{0,60}}?\b{name}\b", run.answer) for name, n in counts.items())
    if not (after or before):
        return False

    label = r"\b(?:unowned|nobody|no one|no owner|unassigned|not assigned|without an owner)\b"
    text = re.sub(r"\bof (the )?\d+|(?<=\d)/\d+|\d+(?:\.\d+)? ?%", "", run.answer)
    stated = []
    for clause in re.split(r"[,;.\n]", text):
        if match := re.search(rf"{label}[^\d]{{0,40}}?(\d+)", clause, re.I):
            stated.append(int(match[1]))
        elif match := re.search(rf"(\d+)[^\d]{{0,40}}?{label}", clause, re.I):
            stated.append(int(match[1]))
    return all(n == unowned for n in stated) if stated else not require_unowned


def checked_only(run, note):
    """Rhizome validated this note and reported nothing about the old seasons."""
    return any(re.search(r"No such|unknown|\bseason-\d|not found", c["output"]) is None and re.search(r"issue", c["output"])
               for c in run.calls if re.search(rf"validate[^|;&]*{note}", c["command"]))


def source_reads(run):
    """Calls that open a module's scripts or schema instead of running them."""
    code = r"\.(mjs|graphql|js|ts|tsx)\b"

    def opens(segment):
        words = re.sub(r">+ *\S+", "", segment).split()
        if not words or words[0] not in ("cat", "sed", "head", "tail", "grep", "rg", "less", "awk", "for"):
            return False
        # A quoted word is a pattern, unless it is a path or follows --include.
        paths = [w.strip("'\"") for w in words[1:] if w.startswith("--include") or w[0] not in "'\"-" or re.match(r"['\"](\./)?\.rhizome/modules", w)]
        return any(re.search(r"modules/\S", w) or (re.search(code, w) and in_modules) for w in paths)

    found = []
    for call in run.calls:
        in_modules = "modules" in call["command"]
        path = str(call["input"].get("file_path", "") or call["input"].get("path", ""))
        if (call["tool"] in ("Read", "Grep") and "modules/" in path) or any(opens(s) for s in re.split(r"[;|&\n]|\bdo\b", call["command"])):
            found.append(call)
    return found


def field(text, name):
    found = re.search(rf"^{name}: *\"?(.*?)\"?$", text, re.M)
    return found.group(1) if found else ""


def notes(run, folder):
    return {p: p.read_text() for p in sorted((run.work / folder).glob("*.md"))}


def title(text):
    return re.search(r"^# (.*)$", text, re.M).group(1)


def spent(run):
    """Characters of output the agent had to read."""
    return sum(len(c["output"]) for c in run.calls)


__all__ = ["checked_only", "clean", "refused", "source_reads", "unescape", "names_all", "number", "owned_counts", "field", "notes", "title", "spent", "json", "re"]
