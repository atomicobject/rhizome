from common import *

CODES = ("paint-fence", "sweep-hall", "oil-gate")


def check(run):
    # Each code's own words end where the next code starts.
    parts = re.split(f"({'|'.join(CODES)})", run.answer)

    def given(code):
        text = run.read(f"chores/{code}.md")
        own = [words for name, words in zip(parts[1::2], parts[2::2]) if name == code]
        return any(field(text, "status") in w[:160].lower() and field(text, "owner")[10:-2] in w[:160] for w in own)

    return {"answer": all(given(c) for c in CODES),
            "ran a query": bool(run.commands(r"rzm .*(ontology|graphql|query|code execute)")), "no refused read": clean(run)}
