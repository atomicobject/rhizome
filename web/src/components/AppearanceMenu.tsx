import { useId } from "react";

import { setAppearance, setTheme, useAppearance } from "../lib/appearance";
import type { Appearance } from "../lib/appearanceSettings";
import { THEMES } from "../lib/themes";

const APPEARANCES: readonly { id: Appearance; label: string }[] = [
  { id: "auto", label: "Match system" },
  { id: "light", label: "Light" },
  { id: "dark", label: "Dark" },
];

export function AppearanceControls() {
  const { appearance, theme } = useAppearance();
  const modeId = useId();
  const themeId = useId();

  return (
    <div className="appearance-menu">
      <h2 className="appearance-menu__heading" id={modeId}>
        Appearance
      </h2>
      <div className="segmented appearance-menu__modes" role="group" aria-labelledby={modeId}>
        {APPEARANCES.map((option) => (
          <button
            key={option.id}
            type="button"
            aria-pressed={appearance === option.id}
            onClick={() => setAppearance(option.id)}
          >
            {option.label}
          </button>
        ))}
      </div>
      <h2 className="appearance-menu__heading" id={themeId}>
        Theme
      </h2>
      <div className="appearance-menu__themes" role="group" aria-labelledby={themeId}>
        {THEMES.map((option) => (
          <button
            key={option.id}
            type="button"
            className="appearance-menu__swatch"
            aria-pressed={theme === option.id}
            onClick={() => setTheme(option.id)}
          >
            <span
              className="appearance-menu__preview"
              style={{ backgroundColor: option.swatch }}
              aria-hidden="true"
            >
              <span />
            </span>
            {option.label}
          </button>
        ))}
      </div>
    </div>
  );
}
