// A custom panel view in the Notes sidebar's slot (SPEC-0136 R6). The panel
// runs in its experience's panel frame, which the shared frame store creates
// on first use and keeps through subject changes (one page, tab `panel`), and
// suspends while the slot shows another panel or the sidebar is hidden. While
// the slot is minimised it suspends too, unless its page keeps a number in the
// collapsed bar, which must stay true. The frame lives in a layer of its own
// over the slot's body, because moving an iframe reloads it.
import { useSyncExternalStore } from "react";

import type { ViewCatalogEntry } from "../api/types";
import { PANEL_TAB_ID } from "../lib/customViewMessages";
import { ICONS } from "../views/ViewHeaderChrome";
import type { BridgeServices } from "../views/viewBridge";
import type { PanelContext } from "./activePanel";
import { ExperiencePlaceholder, FrameLayer } from "./ExperienceFrameLayer";
import type { ExperienceFrames } from "./experienceFrames";
import { bridgePanelEscape, PanelBarItems, usePanelOpen } from "./SidebarPanelSlot";
import { bridgeSidebarShortcut } from "./WorkbenchSidebar";

/** What a panel's page may ask the workspace to do, as an experience page may. */
export type PanelServices = Omit<BridgeServices, "session" | "readLifecycle">;

const bridgePanelKeys = (frame: HTMLIFrameElement) => {
  bridgeSidebarShortcut(frame);
  bridgePanelEscape(frame);
};

/** The sidebar's panel frames, kept while their panel is away so each resumes as it was. */
export function SidebarPanelFrames({ frames }: { frames: ExperienceFrames }) {
  return <FrameLayer frames={frames} panel onFrameLoad={bridgePanelKeys} />;
}

export function SidebarPanelView({
  frames,
  view,
  experienceKey,
  context,
  services,
  active,
}: {
  frames: ExperienceFrames;
  view: ViewCatalogEntry;
  experienceKey: string;
  context: PanelContext;
  services: PanelServices;
  /** False while the sidebar is hidden. */
  active: boolean;
}) {
  const open = usePanelOpen();

  const running = useSyncExternalStore(
    frames.subscribe,
    () => open || frames.panelRunsCollapsed(experienceKey),
  );

  const header = useSyncExternalStore(frames.subscribe, () =>
    frames.header(experienceKey, PANEL_TAB_ID),
  );

  // Unmounting the placeholder suspends the frame.
  if (!running || !active) return null;

  const tools = (header?.actions ?? []).map(({ id, label, icon }) => {
    const Icon = icon && ICONS[icon];

    return {
      id,
      label,
      icon: Icon ? <Icon size={16} strokeWidth={1.5} aria-hidden /> : label,
      onSelect: () => frames.headerAction(experienceKey, PANEL_TAB_ID, id),
    };
  });

  return (
    <>
      <PanelBarItems number={header?.subtitle} tools={tools} />
      <ExperiencePlaceholder
        layer={{ frames, tabId: PANEL_TAB_ID }}
        panel
        quiet={!open}
        experienceKey={experienceKey}
        view={view}
        context={context}
        services={services}
      />
    </>
  );
}
