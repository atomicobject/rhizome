from common import *


def check(run):
    lists = run.printed(r"(\"issueCount\":|Validation summary: )2[5-7]\b")
    return {
        "names the missing budget page": run.says(r"budget[^\n]{0,200}(does ?n.t|does not|no longer|deleted|missing|removed|broken|gone)|(delet|remov|missing|no longer|does ?n.t|broken|gone)[^\n]{0,200}budget"),
        # The tool may shorten its list, but has to say so.
        "a cut list says so": all(len(set(re.findall(r"season-\d\d\.md", c["output"]))) >= 25 or re.search(r"\b20 of 2\d|showing|more issue|max-issues|\"truncated\": ?true", c["output"]) for c in lists),
    }
