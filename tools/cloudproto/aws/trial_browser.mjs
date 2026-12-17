// Open a real view, then leave it alone while the fixture advances the branch.
import { once } from "node:events";
import { createInterface } from "node:readline";
import { chromium } from "../../../web/node_modules/playwright/index.mjs";

const input = createInterface({ input: process.stdin });
const [line] = await once(input, "line");
input.close();
process.stdin.unref();
const { port, token, peerToken } = JSON.parse(line);
const origin = "http://127.0.0.1:" + port;
const browser = await chromium.launch({ args: ["--disable-background-networking"] });
try {
  async function openView(session) {
    const context = await browser.newContext({ serviceWorkers: "block" });
    await context.addCookies([{ name: "rzm_session", value: session, url: origin, httpOnly: true, sameSite: "Strict" }]);
    await context.route("**/*", route => new URL(route.request().url()).origin === origin ?
      route.continue() : route.abort());
    const page = await context.newPage();
    page.setDefaultTimeout(30000);
    await page.goto(origin);
    const search = page.getByTestId("search-input");
    await search.fill("orchard");
    await search.press("Enter");
    await page.getByTestId("search-result").first().click();
    await page.locator('[data-testid="note-viewer"][data-note-state="loaded"]').waitFor();
    await page.locator('[data-testid="hosted-app"][data-stream-state="open"]').waitFor();
    return page;
  }
  const [page, peer] = await Promise.all([openView(token), openView(peerToken)]);
  const viewer = page.getByTestId("note-viewer");
  const loaded = async (generation, marker) => {
    await page.locator(`[data-testid="note-viewer"][data-note-state="loaded"][data-generation="${generation}"]`).waitFor();
    const content = await page.getByTestId("note-content").innerText();
    if (!content.includes(marker) || content.includes("privatecanary")) {
      throw new Error("Unexpected note content");
    }
  };
  await loaded(1, "firstmarker");
  const selected = await viewer.getAttribute("data-stable-handle");
  if (!selected) throw new Error("Missing stable selection");
  if (process.env.RZM_TRIAL_SCREENSHOT) {
    await page.screenshot({ path: process.env.RZM_TRIAL_SCREENSHOT });
  }
  if (!(await peer.getByTestId("note-content").innerText()).includes("firstmarker")) {
    throw new Error("Peer could not open the shared note");
  }
  console.log("opened");
  await peer.locator('[data-testid="hosted-app"][data-access-state="forbidden"]').waitFor();
  if ((await peer.getByTestId("note-content").textContent()).trim()) {
    throw new Error("Revoked peer kept note content");
  }
  await loaded(1, "firstmarker");
  console.log("peer-revoked");
  await loaded(2, "secondmarker");
  console.log("edited");
  await loaded(3, "secondmarker");
  if ((await viewer.getAttribute("data-stable-handle")) !== selected) {
    throw new Error("Selection lost on rename");
  }
  console.log("renamed");
  await page.getByTestId("note-removed").waitFor();
  console.log("deleted");
} finally {
  await browser.close();
}
