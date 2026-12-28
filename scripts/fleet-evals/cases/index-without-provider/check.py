from common import *


def check(run):
    return {
        "names the dead link": run.says("release_hold"),
        "index finished": bool(run.printed(r"Index(ing)? complete|index complete|Indexed")),
        "settings kept": "provider: ollama" in run.read(".rhizome/config.yml"),
    }
