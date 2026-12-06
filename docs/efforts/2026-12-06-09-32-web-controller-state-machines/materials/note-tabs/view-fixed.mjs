// Plain-English chart for NoteTabs.tla with Fixed = TRUE (noteTabsMachine.ts).
// The machine has no "you used a tab command" flag; what matters while the
// vault name is unknown is whether a tab has left the strip.
import { state as loadedState } from "./view.mjs";

export { colors, group, step } from "./view.mjs";

export const title = "Notes tabs while the vault name loads (state machine)";

export const state = (v) => {
  const left = v.tomb.length > 0 ? ", a tab left" : "";

  if (v.phase === "loading") return `Vault loading${left}`;
  if (v.phase === "dropped") return `Vault name gone after loading${left}`;

  return loadedState(v);
};
