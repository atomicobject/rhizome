# Fleet evals

These cases recreate failures that agents ran into regularly while using Rhizome for real work. Each one runs Claude Code on a small synthetic vault with the same skills, `CLAUDE.md`, `AGENTS.md`, scripts and `rzm` that a person would have, then checks the trace, the files and the answer. Use them to see whether a change to the tools or the guidance helps.

```sh
python3 scripts/fleet-evals/fleet.py build base --ref origin/main   # the version to compare with
python3 scripts/fleet-evals/fleet.py build candidate                # your working tree
python3 scripts/fleet-evals/fleet.py run base candidate             # every case, three trials each
python3 scripts/fleet-evals/fleet.py run candidate --case validate-one-note --trials 1
python3 scripts/fleet-evals/fleet.py report base candidate
```

Runs use the Claude Code login on this computer. A trial takes about half a minute. Repeating `run` resumes an experiment and reuses finished trials. Use a fresh arm name when you change the build, prompt, model, effort or vault. The build command refuses to overwrite saved runs.

Three trials show a clear failure or a clear fix, not a small change. When one case moves, run it with `--trials 10` on both arms before you believe it.

## Change what the agent sees

An arm is a plain folder, `.tmp/fleet/<arm>/`, which Git ignores:

| Path | What it is |
| --- | --- |
| `rzm` | The binary the agent runs |
| `system.md` | Text added to Claude Code's system prompt |
| `vaults/<vault>/` | The vault as `rzm init` installed it: `CLAUDE.md`, `AGENTS.md`, `.claude/skills`, `.rhizome/modules` |
| `runs/<case>/<trial>/` | `answer.md`, `trace.jsonl`, `metrics.json`, `grade.json`, and the vault afterwards in `after/` |

To try a different prompt or skill, copy only the inputs to a new arm. Edit the copy before its first run.

```sh
mkdir .tmp/fleet/experiment
cp -R .tmp/fleet/candidate/{arm.json,rzm,system.md,vaults} .tmp/fleet/experiment/
# Edit .tmp/fleet/experiment/system.md or the installed skills inside vaults/.
python3 scripts/fleet-evals/fleet.py run experiment --case validate-one-note
```

To keep a change, make it in the source template (`pkg/app/cli/init/templates/`) or in Go, then build a new arm.

## Add a case

`cases/<id>/` holds `case.json` (vault, how many real sessions hit the failure, and the failure in a sentence), `prompt.md`, `check.py` with one `check(run)` that returns named results, and an optional `setup.sh` that damages the copy first. `vaults/<vault>/make.py` writes a vault. This repository is public, so keep every prompt and note made up.

- Write the prompt the way a person asks. Never mention the failure, a test or a score.
- Check what the person would notice, then the tool output that misled the agent. Read a few traces by hand before trusting a new check.
- Changing a check needs `fleet.py grade ARM...`, not new runs.
- Run the grader tests with `python3 -m unittest discover -s scripts/fleet-evals -p '*_test.py'`. They use synthetic answers and files without calling Claude.

## What a run is protected from

Each trial works in a disposable copy with its own `rzm` home and its own repository trust list, compiled in for these runs only. It cannot read this repository or the other arms (macOS), your Rhizome keys, or your personal Claude settings.
