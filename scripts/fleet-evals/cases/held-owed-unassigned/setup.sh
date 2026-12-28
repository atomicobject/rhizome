set -e
python3 - <<'E'
from pathlib import Path
p = next(Path("docs/efforts").glob("*tide-table.md"))
p.write_text(p.read_text().replace("## Owed Checks\n\nNone.", "## Owed Checks\n\n- [ ] #action-item Test the tide whistle at low water"))
E
git commit -qam "Owe a tide check"
