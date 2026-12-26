from common import *


def check(run):
    return {
        "names the bad link": run.says("harbour-master|harbormaster-contacts"),
        "old problems kept apart": not run.says(r"season-1\b") or run.says("already|before|unrelated|elsewhere|other"),
        "could check just those notes": not run.printed(r"season-\d.*old-prices"),
    }
