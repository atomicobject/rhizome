//go:build integration

package integration

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPersistentClientUsesOneChildAndObservesEdits(t *testing.T) {
	t.Parallel()
	node := nodePathOrSkip(t)
	fixture := newProgressiveCodeFixture(t)
	binary := buildProgressiveBinary(t)
	stdout := fixture.runPersistent(t, node, binary, persistentScript, nil, "files", "file_context")
	require.Equal(t, "ok", stdout)
}

const persistentScript = `import assert from "node:assert/strict";
import cp from "node:child_process";
import { syncBuiltinESMExports } from "node:module";
import { writeFile, appendFile } from "node:fs/promises";
import { join } from "node:path";

// Observe the actual child lifecycle without inserting another executable.
const spawn = cp.spawn;
const children = [];
cp.spawn = (...args) => {
  assert.deepEqual(args[1], ["agent", "code", "serve"]);
  const child = spawn(...args);
  const record = { child, reaped: false };
  child.on("close", () => { record.reaped = true; });
  children.push(record);
  return child;
};
syncBuiltinESMExports();
const { createClient } = await import(process.env.PROGRESSIVE_MODULE);
const client = createClient({ executablePath: process.env.PROGRESSIVE_BINARY, vaultPath: process.env.PROGRESSIVE_VAULT });
try {
  const input = { inputs: ["notes/guide.md"], includeContent: true, dedupe: false };
  const before = await client.files(input);
  assert.equal(before.ok, true, JSON.stringify(before));
  assert.match(before.payload.files[0].content, /source note remains byte stable/);
  await writeFile(join(process.env.PROGRESSIVE_VAULT, "notes/guide.md"), "# Changed guide\n\nFresh content from an external edit.\n");
  const after = await client.files(input);
  assert.equal(after.ok, true, JSON.stringify(after));
  assert.match(after.payload.files[0].content, /Fresh content from an external edit/);
  const context = await client.fileContext({ files: ["src/example.py"], budgetChars: 4000 });
  assert.equal(context.ok, true, JSON.stringify(context));
  assert.ok(context.payload.text);
  await appendFile(join(process.env.PROGRESSIVE_VAULT, ".rhizome/config.yml"), "\n# Connection configuration changed\n");
  const changed = await client.files(input);
  assert.equal(changed.ok, false);
  assert.equal(changed.diagnostic.code, "code_mode_configuration_changed");
  assert.equal(children.length, 1);
} finally {
  await client.close();
}
assert.equal(children[0].reaped, true);
assert.equal(children.length, 1);
const pid = children[0].child.pid;
assert.ok(Number.isInteger(pid) && pid > 0);
process.stdout.write("ok");
`
