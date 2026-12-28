set -e
printf 'code:\n  enabled: true\nnoteEmbeddings:\n  enabled: true\n  provider: ollama\nagents:\n  claude: "on"\n' > .rhizome/config.yml
node --input-type=module - <<'E'
import { mkdirSync, writeFileSync } from "node:fs";
import { SHARD_DIR, renderShard } from "./.rhizome/modules/compounding/scripts/lib/shards.mjs";
mkdirSync(SHARD_DIR, { recursive: true });
const shard = (file, statement, commands) => writeFileSync(`${SHARD_DIR}/${file}.md`, renderShard({
  kind: "rule", statement, why: "It went wrong in October.", commands, reviewedBy: "[[docs/people/Sam Rivera|Sam Rivera]]",
  reviewedOn: "2026-12-01", verifiedOn: "2026-12-01", families: 2, toolCalls: 9 }));
shard("payment-sessions", "The payment provider drops a guest's session after 20 minutes, so a hold may never last longer than that.", ["python3 -m harbor.export"]);
shard("tablet-restarts", "Restart the dock tablet after a price export, or it shows yesterday's prices.", ["python3 -m harbor.export"]);
shard("test-names", "Name a test after the guest's problem, not the function.", ["python3 -m unittest"]);
E
git add -A; git commit -qm "Record what we learned"

# The agent works in a linked worktree, which starts without an index.
here=$PWD; mv "$here" "$here-main"; cd "$here-main"
git worktree add -q -b change "$here"; cd "$here"
