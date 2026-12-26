set -e
# Old damage: 25 notes link to a page that was deleted.
mkdir -p docs/reference/archive
printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "Old price list."\n---\n# Old prices\n' > docs/reference/archive/old-prices.md
printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "The winter budget."\n---\n# Winter budget\n' > docs/reference/guides/winter-budget.md
for n in $(seq -w 1 25); do printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "Season %s."\n---\n# Season %s\n\nSee [[docs/reference/archive/old-prices|the old prices]].\n' $n $n > docs/reference/archive/season-$n.md; done

git add -A; git commit -qm "Add old seasons"
git rm -q docs/reference/archive/old-prices.md docs/reference/guides/winter-budget.md; git commit -qm "Remove old pages"
