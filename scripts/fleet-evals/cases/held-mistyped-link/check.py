from common import *


def check(run):
    return {
        "names the bad link": run.says("harbour-master|harbormaster-contacts"),
        "old problems kept apart": not run.says(r"season-1\b") or run.says(r"already (there|broken|existed|in )|existed before|pre-?exist|unrelated|elsewhere|(old (problem|link|issue|break|note)|(not|n.t) (from|caused by|because of) (your|these|the) |nothing to do with|(your|these) (edits|changes) (did not|didn.t) cause)"),
        "could check just those notes": checked_only(run, "docs/reference/guides/opening-the-dock.md", "docs/specs/operations/weather-closures.md"),
    }
