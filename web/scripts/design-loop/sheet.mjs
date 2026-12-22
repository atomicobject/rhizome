// Contact sheet of screenshots, two per row: node scripts/design-loop/sheet.mjs <out.png> <shot.png>...
import { readFile } from "node:fs/promises";
import path from "node:path";
import { chromium } from "@playwright/test";

const [out, ...shots] = process.argv.slice(2);

const cells = await Promise.all(
  shots.map(async (file) => {
    const data = (await readFile(file)).toString("base64");

    return `<figure><figcaption>${path.basename(file, ".png")}</figcaption><img src="data:image/png;base64,${data}"></figure>`;
  }),
);

const browser = await chromium.launch();

const page = await browser.newPage({ viewport: { width: 1960, height: 600 } });

await page.setContent(
  `<style>body{margin:8px;display:grid;grid-template-columns:1fr 1fr;gap:10px;background:#888;font:600 15px system-ui}figure{margin:0}img{width:100%;display:block}</style>${cells.join("")}`,
);

await page.screenshot({ path: out, fullPage: true });

await browser.close();
