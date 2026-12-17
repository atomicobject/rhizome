import { createRequire } from "node:module";
import { createInterface } from "node:readline";

const require = createRequire(import.meta.url);
const playwrightPath = process.argv[2];
const { chromium } = require(playwrightPath);

function reply(obj) {
  process.stdout.write(JSON.stringify(obj) + "\n");
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ["--disable-background-networking"],
  });
  const pages = new Map();
  let nextId = 1;

  async function handle(cmd) {
    switch (cmd.op) {
      case "new_page": {
        const context = await browser.newContext({ serviceWorkers: "block" });
        if (cmd.cookie) {
          await context.addCookies([cmd.cookie]);
        }
        const page = await context.newPage();
        const requests = [];
        const pageErrors = [];
        const consoleErrors = [];
        page.on("request", (req) => {
          requests.push({
            url: req.url(),
            method: req.method(),
            resourceType: req.resourceType(),
          });
        });
        page.on("pageerror", (err) => pageErrors.push(String(err)));
        page.on("console", (msg) => {
          if (msg.type() === "error") consoleErrors.push(msg.text());
        });
        const id = `p${nextId++}`;
        pages.set(id, {
          context,
          page,
          requests,
          pageErrors,
          consoleErrors,
          routeHandlers: new Map(),
        });
        return { id };
      }
      case "close_page": {
        const entry = pages.get(cmd.id);
        if (entry) {
          await entry.context.close();
          pages.delete(cmd.id);
        }
        return { ok: true };
      }
      case "goto": {
        const { page } = pages.get(cmd.id);
        const resp = await page.goto(cmd.url, { waitUntil: "domcontentloaded" });
        return { status: resp ? resp.status() : 0, url: page.url() };
      }
      case "fill": {
        const { page } = pages.get(cmd.id);
        await page.locator(cmd.selector).fill(cmd.value);
        return { ok: true };
      }
      case "click": {
        const { page } = pages.get(cmd.id);
        await page.locator(cmd.selector).click();
        return { ok: true };
      }
      case "click_role": {
        const { page } = pages.get(cmd.id);
        await page.getByRole(cmd.role, { name: cmd.name }).click();
        return { ok: true };
      }
      case "fill_role": {
        const { page } = pages.get(cmd.id);
        await page.getByRole(cmd.role, { name: cmd.name }).fill(cmd.value);
        return { ok: true };
      }
      case "wait_attr": {
        const { page } = pages.get(cmd.id);
        await page.waitForFunction(
          ([sel, attr, expected]) => {
            const el = document.querySelector(sel);
            return el !== null && el.getAttribute(attr) === expected;
          },
          [cmd.selector, cmd.attr, cmd.expected],
          { timeout: cmd.timeout || 5000 }
        );
        return { ok: true };
      }
      case "wait_text": {
        const { page } = pages.get(cmd.id);
        await page.waitForFunction(
          ([sel, needle]) => {
            const el = document.querySelector(sel);
            return el !== null && !el.hidden && (el.textContent || "").includes(needle);
          },
          [cmd.selector, cmd.needle],
          { timeout: cmd.timeout || 5000 }
        );
        return { ok: true };
      }
      case "wait_count": {
        const { page } = pages.get(cmd.id);
        await page.waitForFunction(
          ([sel, count]) => document.querySelectorAll(sel).length === count,
          [cmd.selector, cmd.count],
          { timeout: cmd.timeout || 5000 }
        );
        return { ok: true };
      }
      case "eval": {
        const { page } = pages.get(cmd.id);
        const value = await page.evaluate(new Function(`return (${cmd.expr});`));
        return { value };
      }
      case "block_route": {
        const entry = pages.get(cmd.id);
        const handler = async (route) => {
          await route.abort("failed");
        };
        entry.routeHandlers.set(cmd.pattern, handler);
        await entry.page.route(cmd.pattern, handler);
        return { ok: true };
      }
      case "unblock_route": {
        const entry = pages.get(cmd.id);
        const handler = entry.routeHandlers.get(cmd.pattern);
        if (handler) {
          await entry.page.unroute(cmd.pattern, handler);
          entry.routeHandlers.delete(cmd.pattern);
        }
        return { ok: true };
      }
      case "telemetry": {
        const entry = pages.get(cmd.id);
        return {
          requests: entry.requests,
          pageErrors: entry.pageErrors,
          consoleErrors: entry.consoleErrors,
        };
      }
      case "quit": {
        for (const entry of pages.values()) {
          await entry.context.close();
        }
        pages.clear();
        await browser.close();
        return { quit: true };
      }
      default:
        throw new Error(`unknown op: ${cmd.op}`);
    }
  }

  reply({ ready: true });

  const rl = createInterface({ input: process.stdin, crlfDelay: Infinity });
  for await (const line of rl) {
    if (!line.trim()) continue;
    let cmd;
    try {
      cmd = JSON.parse(line);
      const result = await handle(cmd);
      reply({ ok: true, result });
      if (cmd.op === "quit") break;
    } catch (err) {
      reply({ ok: false, error: err && err.stack ? err.stack : String(err) });
      if (cmd && cmd.op === "quit") break;
    }
  }
})().catch((err) => {
  process.stderr.write(String(err && err.stack ? err.stack : err) + "\n");
  process.exit(1);
});
