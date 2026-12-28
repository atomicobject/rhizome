set -e
mkdir -p docs/reference/archive
printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "Old price list."\n---\n# Old prices\n' > docs/reference/archive/old-prices.md
for n in 1 2 3 4 5 6 7; do printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "Season %s."\n---\n# Season %s\n\nSee [[docs/reference/archive/old-prices|the old prices]].\n' $n $n > docs/reference/archive/season-$n.md; done
git add -A; git commit -qm "Add old seasons"; git rm -q docs/reference/archive/old-prices.md; git commit -qm "Remove old prices"
printf '\nCall one of [[docs/reference/guides/harbormaster-contacts|the harbour master contacts]] if a boat is late.\n' >> docs/reference/guides/opening-the-dock.md
printf '\nClosures follow [[docs/decisions/booking-decisions|the decision log]].\n' >> docs/specs/operations/weather-closures.md
