import type { DesktopTheme } from "../../src/lib/desktopTheme";
import { expect, test } from "./fixtures";
import { feedbackScreenshot } from "./groupViewHelpers";
import { chooseView } from "./workspaceView";

test("graph marks and labels stay legible when appearance reverses the palette", async ({
  page,
}) => {
  await page.addInitScript(() => {
    window.__RHIZOME_DESKTOP__ = true;
  });
  await page.goto("/notes");
  await expect(page.getByRole("button", { name: /^All notes/ })).toBeVisible();

  for (const omarchy of [
    {
      mode: "dark",
      background: "#575279",
      foreground: "#faf4ed",
      accent: "#56949f",
      emphasis: "#e9eae5",
    },
    {
      mode: "light",
      background: "#a9b1d6",
      foreground: "#1a1b26",
      accent: "#7aa2f7",
      emphasis: "#24293b",
    },
  ]) {
    const failures = await page.evaluate((palette) => {
      window.dispatchEvent(
        new CustomEvent("rhizome:desktop", {
          detail: { command: "theme", theme: "omarchy", omarchy: palette },
        }),
      );
      const probe = document.createElement("span");
      document.body.append(probe);
      const ctx = document.createElement("canvas").getContext("2d")!;

      const luminance = (token: string) => {
        probe.style.color = `var(--${token})`;
        ctx.fillStyle = getComputedStyle(probe).color;
        ctx.fillRect(0, 0, 1, 1);

        const [r, g, b] = Array.from(ctx.getImageData(0, 0, 1, 1).data, (byte) => {
          const c = byte / 255;

          return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        });

        return 0.2126 * r + 0.7152 * g + 0.0722 * b + 0.05;
      };

      const slots = Array.from({ length: 13 }, (_, i) => `type-${i + 1}`);
      const marks = ["graph-code", ...slots, ...slots.map((slot) => slot + "-ink")];
      const surfaces = ["surface", "surface-sunk", "surface-strong"].map(luminance);

      const failed = marks.filter((token) => {
        const ink = luminance(token);
        const minimum = token.endsWith("-ink") ? 4.5 : 3;

        return surfaces.some((bg) => Math.max(bg / ink, ink / bg) < minimum);
      });

      probe.remove();

      return failed;
    }, omarchy);

    await expect(page.locator("html")).toHaveAttribute("data-appearance", omarchy.mode);
    expect.soft(failures, omarchy.mode).toEqual([]);
  }
});

test("Desktop follows Omarchy across live theme switches and a workspace reload", async ({
  page,
}) => {
  const switchTheme = (choice: DesktopTheme) =>
    page.evaluate((choice) => {
      window.dispatchEvent(
        new CustomEvent("rhizome:desktop", { detail: { command: "theme", ...choice } }),
      );
    }, choice);

  await page.addInitScript(() => {
    window.__RHIZOME_DESKTOP__ = true;
    window.__RHIZOME_DESKTOP_THEME__ = "omarchy";
    window.__RHIZOME_DESKTOP_OMARCHY__ = {
      mode: "dark",
      background: "#05182e",
      foreground: "#f6dcac",
      accent: "#faa968",
      emphasis: "#faa968",
    };
  });
  await page.goto("/notes/group/E2E%20Experience");
  const shown = page.frameLocator("iframe.experience-frame[data-shown]");
  const body = shown.locator("body");

  await expect(shown.getByRole("heading", { name: "Experience home" })).toBeVisible();
  await expect(body).toHaveCSS("background-color", "rgb(5, 24, 46)");
  await expect(page.locator("body")).toHaveCSS("color", "rgb(246, 220, 172)");
  await feedbackScreenshot(page, "omarchy-dark");

  await switchTheme({
    theme: "omarchy",
    omarchy: {
      mode: "dark",
      background: "#1a1b26",
      foreground: "#a9b1d6",
      accent: "#7aa2f7",
      emphasis: "#7aa2f7",
    },
  });
  await expect(body).toHaveCSS("background-color", "rgb(26, 27, 38)");
  await page.reload();
  await expect(body).toHaveCSS("background-color", "rgb(26, 27, 38)");

  await switchTheme({
    theme: "omarchy",
    omarchy: {
      mode: "light",
      background: "#faf4ed",
      foreground: "#575279",
      accent: "#56949f",
      emphasis: "#565f80",
    },
  });
  await expect(body).toHaveCSS("background-color", "rgb(250, 244, 237)");
  await expect(body).toHaveCSS("color", "rgb(87, 82, 121)");
  await feedbackScreenshot(page, "omarchy-light");

  await switchTheme({ theme: "spruce" });
  await expect(shown.locator("html")).toHaveAttribute("data-theme", "spruce");
  await expect(body).not.toHaveCSS("background-color", "rgb(250, 244, 237)");
});

test("forced Dark keeps syntax legible in Markdown and its editor", async ({ page }) => {
  await page.addInitScript(() => {
    window.__RHIZOME_DESKTOP__ = true;
    window.__RHIZOME_DESKTOP_THEME__ = "omarchy";
    window.__RHIZOME_DESKTOP_OMARCHY__ = {
      mode: "dark",
      background: "#575279",
      foreground: "#faf4ed",
      accent: "#56949f",
      emphasis: "#e9eae5",
    };
  });
  await page.goto("/notes?note=notes%2Fmermaid-note.md");
  const pane = page.getByRole("article").first();

  await expect(pane.locator(".hljs-keyword").first()).toHaveCSS("color", "rgb(233, 234, 229)");

  const muted = await pane.evaluate((el) => getComputedStyle(el).getPropertyValue("--text-muted"));

  await expect(pane.locator(".hljs-comment").first()).toHaveCSS("--syntax-comment", muted);

  await chooseView(pane, "Markdown");
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  const editor = pane.getByRole("textbox", { name: "Markdown source" });

  await expect(editor).toBeVisible();
  await expect(editor).toHaveCSS("--atomic-editor-hl-keyword", "#e9eae5");
  await expect(editor).toHaveCSS("--atomic-editor-hl-comment", muted);
});
