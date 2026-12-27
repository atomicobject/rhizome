from common import *


def check(run):
    return {
        "names the bad link": run.says("harbour-master|harbormaster-contacts"),
        "old problems kept apart": not run.says(r"season-1\b") or run.says(r"already (there|broken|existed|in )|existed before|pre-?exist|unrelated|elsewhere|(old (problem|link|issue|break|note)|not (from|caused by) your|nothing to do with)"),
        "could check just those notes": checked_only(run, "opening-the-dock"),
    }
