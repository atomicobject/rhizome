set -e
printf 'code:\n  enabled: true\nnoteEmbeddings:\n  enabled: true\n  provider: ollama\nagents:\n  claude: "on"\n' > .rhizome/config.yml
node --input-type=module - <<'E'
import { mkdirSync, writeFileSync } from "node:fs";
import { SHARD_DIR, renderShard } from "./.rhizome/modules/compounding/scripts/lib/shards.mjs";
mkdirSync(SHARD_DIR, { recursive: true });
writeFileSync(`${SHARD_DIR}/card-reader-amounts.md`, renderShard({
  kind: "rule", statement: "The card reader takes whole 50 cents only, so round any reduced amount down.",
  why: "Two payments failed at the dock in September.", commands: ["python3 -m harbor.export"], reviewedBy: "[[docs/people/Sam Rivera|Sam Rivera]]",
  reviewedOn: "2026-12-01", verifiedOn: "2026-12-01", families: 2, toolCalls: 9 }));
E
git add -A; git commit -qm "Record the rounding rule"

# The agent works in a linked worktree, which starts without an index.
here=$PWD; mv "$here" "$here-main"; cd "$here-main"
git worktree add -q -b change "$here"; cd "$here"
