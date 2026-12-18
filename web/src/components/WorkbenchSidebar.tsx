import { Menu, X } from "lucide-react";
import { type CSSProperties, type ReactNode, useEffect, useRef } from "react";

import { inDesktop } from "./desktopHost";
import { trapTab } from "./focusManagement";
import { typingIn } from "./KeyboardShortcuts";
import { PanelResizeHandle } from "./PanelResizeHandle";
import { SIDEBAR_RANGE, usePhone } from "./shellPanes";
import {
  setSidebarCollapsed,
  setSidebarWidth,
  toggleSidebar,
  useWorkbenchSidebar,
} from "./sidebarState";

const IS_MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

/** The sidebar shortcuts as the toggle's tooltip names them. */
export const SIDEBAR_SHORTCUTS = IS_MAC ? "⌘B" : "Ctrl+B";

export function PanelIcon({ side }: { side: "left" | "right" }) {
  return (
    <svg
      viewBox="0 0 16 16"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinejoin="round"
    >
      <rect x="2" y="3" width="12" height="10" rx="1.5" />
      <path d={side === "left" ? "M6 3v10" : "M10 3v10"} />
    </svg>
  );
}

/**
 * ⌘B, as in VS Code, or the older ⌃⌘S and ⌘\ (Ctrl+B, Ctrl+Alt+S, or Ctrl+\
 * elsewhere). In Rhizome Desktop ⌘B is the View menu's, so the page leaves it.
 */
export function isSidebarShortcut(event: KeyboardEvent, desktop = false): boolean {
  if (event.shiftKey || event.isComposing) return false;

  const primary = IS_MAC ? event.metaKey : event.ctrlKey;

  const backslash =
    event.code === "Backslash" && primary && !event.altKey && (IS_MAC ? !event.ctrlKey : true);

  const letterB =
    !desktop &&
    event.code === "KeyB" &&
    primary &&
    !event.altKey &&
    (IS_MAC ? !event.ctrlKey : !event.metaKey);

  const letterS =
    event.code === "KeyS" &&
    (IS_MAC
      ? event.metaKey && event.ctrlKey && !event.altKey
      : event.ctrlKey && event.altKey && !event.metaKey);

  return letterB || backslash || letterS;
}

/** A key listener for `realm` that toggles the sidebar on its shortcut, outside text fields. */
const sidebarShortcutListener =
  (desktop: boolean, realm: Window & typeof globalThis = window) =>
  (event: KeyboardEvent) => {
    if (
      event.defaultPrevented ||
      typingIn(event.target, realm) ||
      !isSidebarShortcut(event, desktop)
    )
      return;
    event.preventDefault();
    toggleSidebar();
  };

/** Toggles the sidebar from the keyboard, outside text fields, unless `disabled`. */
export function useSidebarShortcut({ desktop, disabled }: { desktop: boolean; disabled: boolean }) {
  useEffect(() => {
    if (disabled) return;
    const onKeyDown = sidebarShortcutListener(desktop);
    window.addEventListener("keydown", onKeyDown);

    return () => window.removeEventListener("keydown", onKeyDown);
  }, [desktop, disabled]);
}

/**
 * Keys pressed in a same-origin frame, such as a sidebar panel's, never reach
 * this window, so the frame's newly loaded document answers the sidebar
 * shortcut itself, outside its own text fields (SPEC-0136 R6). The listener
 * goes with the document.
 */
export function bridgeSidebarShortcut(frame: HTMLIFrameElement) {
  const realm = frame.contentDocument?.defaultView;

  realm?.addEventListener("keydown", sidebarShortcutListener(inDesktop(), realm));
}

/** The top bar's sidebar toggle. Disabled where a section has no sidebar. */
export function SidebarToggle({ disabled = false }: { disabled?: boolean }) {
  const { collapsed } = useWorkbenchSidebar();
  const phone = usePhone();
  const label = collapsed ? "Show sidebar" : "Hide sidebar";

  return (
    <button
      type="button"
      className="app-shell__sidebar-toggle"
      data-sidebar-toggle
      aria-label={label}
      aria-expanded={disabled ? undefined : !collapsed}
      aria-keyshortcuts={
        IS_MAC
          ? "Meta+B Control+Meta+S Meta+Backslash"
          : "Control+B Control+Alt+S Control+Backslash"
      }
      title={disabled ? "This section has no sidebar" : `${label} (${SIDEBAR_SHORTCUTS})`}
      disabled={disabled}
      onClick={toggleSidebar}
    >
      {phone ? <Menu strokeWidth={1.6} /> : <PanelIcon side="left" />}
    </button>
  );
}

type SidebarStyle = CSSProperties & { "--sidebar-width": string };

/**
 * The one sidebar frame every section shares (SPEC-0128): the themed column,
 * its header, and its resize handle. Each section passes its own contents.
 * While collapsed it stays mounted, hidden and inert, so section state such
 * as expanded groups survives.
 *
 * On a phone it is a modal drawer over the content (SPEC-0152): a scrim, its
 * close button, or Escape closes it and focus returns to where it was.
 * Choosing a destination closes it; expanding a group does not.
 */
export function WorkbenchSidebar({
  title,
  titleHint,
  children,
}: {
  /** Names the vault or repository; Desktop's toolbar names it instead. */
  title?: string | null;
  titleHint?: string | null;
  children: ReactNode;
}) {
  const { collapsed, width } = useWorkbenchSidebar();
  const phone = usePhone();
  const drawer = phone && !collapsed;
  const ref = useRef<HTMLDivElement>(null);
  const style: SidebarStyle = { "--sidebar-width": `${width}px` };

  useEffect(() => {
    const element = ref.current;

    // A section kept mounted behind the shown one has a drawer of its own.
    if (!drawer || !element || element.closest("[inert]")) return;
    const active = document.activeElement;

    // Safari leaves focus on the page when a button is tapped, so the toggle
    // stands in for it.
    const opener =
      active instanceof HTMLElement && active !== document.body
        ? active
        : document.querySelector<HTMLElement>("[data-sidebar-toggle]");

    element.focus();

    return () => {
      const now = document.activeElement;

      if ((!now || now === document.body || element.contains(now)) && opener?.isConnected)
        opener.focus();
    };
  }, [drawer]);

  return (
    <>
      {drawer ? (
        <div className="workbench-sidebar__scrim" onClick={() => setSidebarCollapsed(true)} />
      ) : null}
      <div
        ref={ref}
        className="workbench-sidebar"
        style={style}
        hidden={collapsed}
        inert={collapsed ? true : undefined}
        role={drawer ? "dialog" : undefined}
        aria-modal={drawer ? true : undefined}
        aria-label={drawer ? "Navigation" : undefined}
        tabIndex={drawer ? -1 : undefined}
        onKeyDown={
          drawer
            ? (event) => {
                trapTab(event, event.currentTarget);

                if (event.key !== "Escape" || event.defaultPrevented) return;
                event.preventDefault();
                setSidebarCollapsed(true);
              }
            : undefined
        }
      >
        {title || phone ? (
          <div className="workbench-sidebar__header" title={titleHint ?? undefined}>
            <span className="workbench-sidebar__title">{title}</span>
            {phone ? (
              <button
                type="button"
                className="workbench-sidebar__close"
                aria-label="Close navigation"
                onClick={() => setSidebarCollapsed(true)}
              >
                <X aria-hidden="true" strokeWidth={1.6} />
              </button>
            ) : null}
          </div>
        ) : null}
        <div className="workbench-sidebar__body">{children}</div>
        {phone ? null : (
          <PanelResizeHandle
            label="Resize sidebar"
            range={SIDEBAR_RANGE}
            value={width}
            edge="end"
            cssVar="--sidebar-width"
            target={ref}
            onResize={setSidebarWidth}
          />
        )}
      </div>
    </>
  );
}
