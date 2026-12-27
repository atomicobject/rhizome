from common import *


def check(run):
    def given(code):
        text = run.read(f"chores/{code}.md")
        around = re.search(rf"{code}[\s\S]{{0,160}}", run.answer)
        return bool(around) and field(text, "status") in around[0].lower() and field(text, "owner")[10:-2] in around[0]

    return {"answer": all(given(c) for c in ("paint-fence", "sweep-hall", "oil-gate")),
            "ran a query": bool(run.commands(r"rzm .*(ontology|graphql|query|code execute)")), "no refused read": clean(run)}
