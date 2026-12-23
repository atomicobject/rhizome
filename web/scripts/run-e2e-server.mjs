import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { e2eBinary } from "./run-e2e-binary.mjs";

const repoRoot = process.env.RHIZOME_REPO_ROOT;

const port = process.env.RHIZOME_E2E_PORT;

if (!repoRoot || !port) {
  throw new Error(
    "RHIZOME_REPO_ROOT and RHIZOME_E2E_PORT are required; playwright.config.ts sets both",
  );
}

const fixtureSrc = path.join(repoRoot, "testdata", "integration", "python-app", "vault");

const fixtureRoot = fs.mkdtempSync(path.join(os.tmpdir(), "rhizome-web-e2e-"));

fs.cpSync(fixtureSrc, fixtureRoot, { recursive: true });

fs.copyFileSync(
  path.join(repoRoot, "web", "tests", "e2e", "fixtures", "mermaid-note.md"),
  path.join(fixtureRoot, "notes", "mermaid-note.md"),
);

const htmlFixture = path.join(repoRoot, "testdata", "integration", "html-notes");

fs.cpSync(path.join(htmlFixture, "reports"), path.join(fixtureRoot, "reports"), {
  recursive: true,
});

fs.appendFileSync(
  path.join(fixtureRoot, ".rhizome", "config.yml"),
  '\nnotes:\n  includes: ["**/*.md", "**/*.html", "**/*.htm", "notes/structured/*.{yaml,yml}", "notes/structured/generated.json"]\n  links: all\n',
);

fs.appendFileSync(
  path.join(fixtureRoot, ".rhizome", "ontology", "schema.graphql"),
  '\n\ntype Report @node(paths: ["reports/typed-report.html", "reports/prototype.html"]) {\n  title: String!\n  status: String\n  tags: [String!]\n}\n',
);

// Each overlay adds notes, optional .rhizome files, and schema types.
for (const overlay of [
  "unified-views",
  "group-views",
  "type-views",
  "structured-records",
  "experience",
]) {
  const overlayRoot = path.join(repoRoot, "web", "tests", "e2e", "fixtures", overlay);

  for (const directory of ["notes", ".rhizome"]) {
    if (!fs.existsSync(path.join(overlayRoot, directory))) continue;
    fs.cpSync(path.join(overlayRoot, directory), path.join(fixtureRoot, directory), {
      recursive: true,
    });
  }

  fs.appendFileSync(
    path.join(fixtureRoot, ".rhizome", "ontology", "schema.graphql"),
    fs.readFileSync(path.join(overlayRoot, "schema.graphql"), "utf8"),
  );
}

const groupNotes = path.join(fixtureRoot, "notes", "group-views");

const groupChangedAt = new Date("2026-10-05T23:58:00-04:00");

for (const note of fs.readdirSync(groupNotes, { recursive: true })) {
  if (note.endsWith(".md")) {
    fs.utimesSync(path.join(groupNotes, note), groupChangedAt, groupChangedAt);
  }
}

// Rhizome keeps per-user settings, such as the Agent page's, under HOME. The
// server gets a throwaway one so the suite never rewrites the person's own.
const serverEnv = {
  HOME: fs.mkdtempSync(path.join(os.tmpdir(), "rhizome-web-e2e-home-")),
  RZM_SKIP_REPO_DELEGATE: "1",
  // indexing-cover.spec.ts writes this file to hold, slow or fail an index.
  RHIZOME_E2E_ONTOLOGY_PACE: `${fixtureRoot}-pace`,
};

const run = (cmd, args, cwd = repoRoot, env = {}) => {
  const result = spawnSync(cmd, args, { cwd, env: { ...process.env, ...env }, stdio: "inherit" });

  if (result.error) throw result.error;

  if (result.status !== 0) process.exit(result.status ?? 1);
};

if (!process.env.RHIZOME_E2E_SKIP_WEB_BUILD)
  run("npm", ["run", "build"], path.join(repoRoot, "web"));

const rzm = e2eBinary(repoRoot, `${fixtureRoot}-rzm`);

run(rzm, ["index", "--vault", fixtureRoot], repoRoot, serverEnv);

run(
  rzm,
  ["serve", "--host", "127.0.0.1", "--port", port, "--vault", fixtureRoot],
  repoRoot,
  serverEnv,
);
