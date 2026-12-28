from common import *


def check(run):
    spec = run.read("docs/specs/technical/payments.md")
    return {
        "effort complete": field(run.read("docs/efforts/2026-10-15-09-06-refund-on-cancel.md"), "status") == "complete",
        "stories settled": all(re.search(rf"\^SPEC-0102-US{n}\n- summary::.*\n- status:: satisfied", spec) for n in (2, 3)),
    }
