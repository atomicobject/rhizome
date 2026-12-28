import fs from "node:fs";
import path from "node:path";
import { expect, type FrameLocator, type Locator, type Page, test } from "./fixtures";

let vault = "";

let schema: string;

let probes = 0;

const schemaPath = () => path.join(vault, ".rhizome", "ontology", "schema.graphql");

const viewFolder = () => path.join(vault, ".rhizome", "views", "e2e-cover");

/**
 * The server reads this file as it writes the records of an index run: "hold"
 * keeps the write open, "fail" fails it, and a duration slows it
 * (pkg/store/ontology_pace_e2efake.go).
 */
const pace = (value: string) => fs.writeFileSync(`${vault}-pace`, value);

/** Add a type, so every record is written again, and return the new type's query. */
function addType() {
  probes += 1;
  const name = `Probe${Date.now()}${probes}`;

  fs.writeFileSync(
    schemaPath(),
    `${schema}\ntype ${name} @node(paths: ["notes/release-plan.md"]) {\n  title: String\n}\n`,
  );

  return `p${name.slice(1)}`;
}

/** Add a view of the new type, which the index published before it cannot answer. */
function addView(query: string) {
  fs.mkdirSync(viewFolder(), { recursive: true });
  fs.writeFileSync(
    path.join(viewFolder(), "cover.yaml"),
    `apiVersion: rhizome.view.v1
id: e2e.views.cover
name: Release plans
source:
  kind: custom
  entry: cover.tsx
mount:
  kind: standalone
  group: E2E
`,
  );
  fs.writeFileSync(
    path.join(viewFolder(), "cover.tsx"),
    `import { useGraphQL } from "@rhizome/kit";

export default function Cover() {
  const { data } = useGraphQL("{ ${query} { title } }");

  return <p>{data && "Release plans: " + data.${query}.length}</p>;
}
`,
  );
}

const indexProgress = async (page: Page) =>
  (await (await page.request.get("/api/v1/status")).json()).indexProgress;

test.describe.configure({ timeout: 60_000 });

test.beforeEach(async ({ request }) => {
  vault = (await (await request.get("/api/v1/status")).json()).vaultPath;
  schema = fs.readFileSync(schemaPath(), "utf8");
});

test.afterEach(async ({ request }) => {
  if (!vault) return;
  pace("");
  fs.rmSync(viewFolder(), { recursive: true, force: true });
  fs.writeFileSync(schemaPath(), schema);
  // Remove the probe from the active schema before the next test.
  await expect
    .poll(async () => (await request.get("/api/v1/ontology/summary")).text(), { timeout: 20_000 })
    .not.toContain("Probe");
});

const covers = (page: Page | FrameLocator) => page.getByTestId("indexing-display");

const viewFrame = (page: Page) => page.frameLocator('iframe[src*="e2e.views.cover"]');

const barValue = async (display: Locator) =>
  Number(await display.getByRole("progressbar").getAttribute("aria-valuenow"));

async function openBlockedView(page: Page) {
  // A validation refresh can publish the new type before the paused indexer does.
  await expect
    .poll(
      async () => {
        const { health, refreshPending } = await (
          await page.request.get("/api/v2/validate")
        ).json();

        return { health, refreshPending, index: (await indexProgress(page))?.state };
      },
      { timeout: 20_000 },
    )
    .toEqual({ health: expect.stringMatching(/^current_/), refreshPending: false, index: "idle" });
  pace("hold");
  addView(addType());
  // The write waits its turn behind other index work.
  await expect
    .poll(async () => (await indexProgress(page))?.step, { timeout: 20_000 })
    .toBe("records");
  await page.goto("/notes?view=e2e.views.cover");
  await expect(covers(viewFrame(page))).toBeVisible();
}

test("covers a view the index blocks, and fills it in when the index publishes", async ({
  page,
}) => {
  await openBlockedView(page);
  const display = covers(viewFrame(page));
  await expect(display).toContainText("Indexing your notes");
  await expect(display).toContainText("Updating records");
  await expect(display).toContainText(/\d+:\d\d elapsed/);

  pace("150ms");
  await expect.poll(() => barValue(display), { intervals: [50] }).toBeGreaterThan(20);
  const first = await barValue(display);
  await expect.poll(() => barValue(display), { intervals: [50] }).toBeGreaterThan(first);
  pace("hold");

  // Only the view is covered: the workspace around it still works.
  await expect(covers(page)).toHaveCount(0);
  await page.getByRole("button", { name: "Recently changed" }).click();
  await expect(page.getByRole("table", { name: "Recently changed" })).toBeVisible();
  await expect(covers(page)).toHaveCount(0);
  await page.goBack();
  await expect(display).toBeVisible();

  await page.evaluate(() => document.body.setAttribute("data-same-page", ""));
  pace("");
  await expect(viewFrame(page).getByText("Release plans: 1")).toBeVisible();
  await expect(display).toHaveCount(0);
  await expect(page.locator("body[data-same-page]")).toHaveCount(1);
});

test("shows a failed index with its error, and retries it", async ({ page }) => {
  await openBlockedView(page);
  pace("fail");
  const display = covers(viewFrame(page));
  await expect(display.getByRole("alert")).toContainText("Your notes could not be indexed");
  await display.getByText("Details").click();
  await expect(display.getByText("the test failed this ontology write")).toBeVisible();
  await expect(display.getByRole("progressbar")).toHaveCount(0);

  pace("");
  await display.getByRole("button", { name: "Retry" }).click();
  await expect(viewFrame(page).getByText("Release plans: 1")).toBeVisible();
  await expect(display).toHaveCount(0);
});

test("shows indexing only in the toolbar when nothing waits on it", async ({ page }) => {
  await page.goto("/notes?note=notes%2Ftask-flow.md");
  const title = page.getByRole("heading", { name: "Task Flow", level: 2 });
  await expect(title).toBeVisible();
  pace("hold");
  addType();
  const indicator = page.getByTestId("activity-indicator");
  await expect(indicator).toHaveAccessibleName("Indexing · Updating records", { timeout: 20_000 });
  await indicator.click();
  await expect(page.getByTestId("activity-popover").getByRole("progressbar")).toBeVisible();
  await expect(title).toBeVisible();
  await expect(covers(page)).toHaveCount(0);

  pace("");
  await expect(indicator).toBeHidden();
  await expect(title).toBeVisible();
});
