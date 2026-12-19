import type { ThemeName } from "./themes";

export interface OmarchyPalette {
  mode: "light" | "dark";
  background: string;
  foreground: string;
  accent: string;
  /** Accent adjusted for text and controls against this background. */
  emphasis: string;
}

/** The shell keeps the available palette for its swatch even while a preset is selected. */
export type DesktopTheme =
  | { theme: ThemeName; omarchy?: OmarchyPalette }
  | { theme: "omarchy"; omarchy: OmarchyPalette };

// Also compiled by the Node build that generates the inline script.
interface ThemeRoot {
  dataset: { theme?: string; appearance?: string };
  style: {
    setProperty(name: string, value: string): void;
    removeProperty(name: string): void;
  };
}

// The synchronous bootstrap inlines both functions before modules can load.
export function isDesktopTheme(value: unknown, presets: readonly string[]): value is DesktopTheme {
  if (!value || typeof value !== "object" || !("theme" in value)) return false;

  if (value.theme !== "omarchy")
    return typeof value.theme === "string" && presets.includes(value.theme);

  if (!("omarchy" in value)) return false;

  const palette = value.omarchy;

  return (
    !!palette &&
    typeof palette === "object" &&
    "mode" in palette &&
    (palette.mode === "dark" || palette.mode === "light") &&
    "background" in palette &&
    "foreground" in palette &&
    "accent" in palette &&
    "emphasis" in palette &&
    [palette.background, palette.foreground, palette.accent, palette.emphasis].every(
      (color): color is string => typeof color === "string" && /^#[\da-f]{6}$/i.test(color),
    )
  );
}

export function applyDesktopTheme(root: ThemeRoot, choice: DesktopTheme): void {
  if (choice.theme === "omarchy") {
    const { mode, background, foreground, accent, emphasis } = choice.omarchy;

    root.dataset.appearance = mode;
    root.style.setProperty("--omarchy-background", background);
    root.style.setProperty("--omarchy-foreground", foreground);
    root.style.setProperty("--omarchy-accent", accent);
    root.style.setProperty("--omarchy-emphasis", emphasis);
  } else if (root.dataset.theme === "omarchy") {
    delete root.dataset.appearance;
    root.style.removeProperty("--omarchy-background");
    root.style.removeProperty("--omarchy-foreground");
    root.style.removeProperty("--omarchy-accent");
    root.style.removeProperty("--omarchy-emphasis");
  }

  // Also notify canvas and kit observers when the palette changes under the same name.
  root.dataset.theme = choice.theme;
}
