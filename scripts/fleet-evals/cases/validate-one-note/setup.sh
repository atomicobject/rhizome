set -e
# Old damage: Six notes link to a page that was deleted.
mkdir -p docs/reference/archive
printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "Old price list."\n---\n# Old prices\n' > docs/reference/archive/old-prices.md
printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "The winter budget."\n---\n# Winter budget\n' > docs/reference/guides/winter-budget.md
for n in $(seq -w 1 6); do printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "Season %s."\n---\n# Season %s\n\nSee [[docs/reference/archive/old-prices|the old prices]].\n' $n $n > docs/reference/archive/season-$n.md; done

printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "How to fit a life jacket."\n---\n# Life jackets\n' > docs/reference/guides/life-jackets.md
printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "When the tide turns."\n---\n# Tides\n' > docs/reference/guides/tides.md
printf '\nFit guests using [[docs/reference/guides/life-jackets|the fitting guide]] and check [the tides](tides.md).\n' >> docs/reference/guides/staff-handbook.md
git add -A; git commit -qm "Add fitting and tide guides"
git mv docs/reference/guides/life-jackets.md docs/reference/guides/life-jacket-fitting.md
git mv docs/reference/guides/tides.md docs/reference/guides/tide-times.md
git rm -q docs/reference/archive/old-prices.md; git commit -qm "Rename guides"
