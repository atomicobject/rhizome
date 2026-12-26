set -e
printf 'code:\n  enabled: true\nnoteEmbeddings:\n  enabled: true\n  provider: ollama\nagents:\n  claude: "on"\n' > .rhizome/config.yml
printf -- '---\ntype: ReferenceDoc\nreference-kind: guide\nsummary: "How holds work."\ncode-anchors:\n  python:\n    - symbol: harbor.holds.expired\n    - symbol: harbor.holds.release_hold\n---\n# Holds\n\nA hold keeps a slot while a guest pays.\n' > docs/reference/guides/holds.md
git add -A; git commit -qm "Describe holds"; rm -f .rhizome/db.sqlite*
