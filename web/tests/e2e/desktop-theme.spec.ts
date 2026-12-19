import type { DesktopTheme } from "../../src/lib/desktopTheme";
import { expect, test } from "./fixtures";
import { feedbackScreenshot } from "./groupViewHelpers";
import { chooseView } from "./workspaceView";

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
