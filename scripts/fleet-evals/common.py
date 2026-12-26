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
    return any(re.search(rf"(?<![\d.]){form}(?![\d.]*\d)", run.answer, re.I) for form in forms)


def checked_only(run, note):
    """Rhizome validated this note and reported nothing about the old seasons."""
    return any(re.search(r"No such|unknown|\bseason-\d|not found", c["output"]) is None and re.search(r"issue", c["output"])
               for c in run.calls if note in c["command"] and re.search(r"validate", c["command"]))


def source_reads(run):
    """Calls that open a module's scripts or schema instead of running them."""
    code = r"\.(mjs|graphql|js|ts|tsx)\b"

    def opens(segment):
        words = re.sub(r">+ *\S+", "", segment).split()
        if not words or words[0] not in ("cat", "sed", "head", "tail", "grep", "rg", "less", "awk", "for"):
            return False
        # A quoted word is a pattern, unless it follows --include.
        paths = [w for w in words[1:] if w.startswith("--include") or w[0] not in "'\"-"]
        return any(re.search(code, w) or re.search(r"modules/\S", w) for w in paths)

    found = []
    for call in run.calls:
        path = str(call["input"].get("file_path", "") or call["input"].get("path", ""))
        if ("modules/" in path and re.search(code, path)) or any(opens(s) for s in re.split(r"[;|&\n]|\bdo\b", call["command"])):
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


__all__ = ["checked_only", "clean", "refused", "source_reads", "unescape", "names_all", "number", "field", "notes", "title", "spent", "json", "re"]
