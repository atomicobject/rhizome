// The Notes sidebar's one panel slot (SPEC-0136 R6): the navigation above,
// one panel below it, a light card in split, minimised, or cover state. The
// slot owns the
// shared panel rules (states, inert regions, focus, Escape, the grip, and
// persistence); a panel's content is the child it hosts, which may add to the
// title row (PanelBarItems).

import "../sidebar-panel.css";

import {
  createContext,
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";

import type { ViewTarget } from "../api/types";

type ViewPanel = ViewTarget["panel"];

import { type PreferenceDefinition, useScopedViewPreference } from "../viewPreferences/hooks";
import type { ViewPreferenceScope } from "../viewPreferences/types";
import { decodeJson } from "../api/parse";
import { DisclosureChevron } from "./DisclosureChevron";
import { PanelResizeHandle } from "./PanelResizeHandle";
import { clampWidth, type PanelRange } from "./shellPanes";

export const PANEL_HEIGHT_RANGE: PanelRange = { min: 120, max: 640, initial: 280 };

/** The share of the slot a panel sized to its content may take; above it the panel scrolls. */
export const CONTENT_SHARE = 0.4;

/** A split panel's chrome above its body: the 9px grip and the 30px title row. */
const PANEL_CHROME = 39;

/**
 * A split panel's height (SPEC-0136 R6). The height the person set by
 * dragging the divider wins. Otherwise the panel fits its content (the body's
 * height), within the drag range and at most CONTENT_SHARE of the slot, so
 * the navigation above keeps the rest and the panel scrolls instead.
 * Until the content or the slot is measured, the initial height stands in.
 */
export function splitPanelHeight({
  saved,
  content,
  slot,
}: {
  saved: number | null;
  content: number | null;
  slot: number | null;
}): number {
  if (saved !== null) return saved;

  const cap = slot
    ? clampWidth(Math.floor(slot * CONTENT_SHARE), PANEL_HEIGHT_RANGE)
    : PANEL_HEIGHT_RANGE.initial;

  const fit = content === null ? PANEL_HEIGHT_RANGE.initial : content + PANEL_CHROME;

  return Math.min(Math.max(fit, PANEL_HEIGHT_RANGE.min), cap);
}

/** An element's current height, or null before it is laid out, and the ref that measures it. */
function useHeight() {
  const [height, setHeight] = useState<number | null>(null);

  const ref = useCallback((element: HTMLElement | null) => {
    if (!element) return;

    const observer = new ResizeObserver(() =>
      setHeight(Math.round(element.getBoundingClientRect().height) || null),
    );

    observer.observe(element);

    return () => observer.disconnect();
  }, []);

  return [height, ref] as const;
}

/**
 * The identity a custom panel's split height and minimised state are kept
 * under: its experience, never its subject or view ID.
 */
export function panelIdentity(panel: ViewPanel): string | null {
  return panel.kind === "view" ? `experience:${panel.experienceKey}` : null;
}

/**
 * The slot's own preference scope. A panel page's preferences live in the
 * same view ID without a slot (web/kit/preferences.ts), so the host's chrome
 * keeps to its own slot and the two never overwrite each other.
 */
export function panelPreferenceScope(identity: string): ViewPreferenceScope {
  return { viewId: identity, context: { kind: "standalone" }, slot: "rhizome-panel" };
}

const isHeight = (value: unknown): value is number =>
  typeof value === "number" &&
  Number.isFinite(value) &&
  value === clampWidth(value, PANEL_HEIGHT_RANGE);

// Null, the default, sizes the panel to its content; a number is the height the person dragged to.
const HEIGHT = {
  defaultValue: null,
  validate: (value: unknown): value is number | null => value === null || isHeight(value),
};

const isBoolean = (value: unknown): value is boolean => typeof value === "boolean";

const MINIMISED = { defaultValue: false, validate: isBoolean };

export type SidebarPanel = {
  /** From `panelIdentity`. */
  identity: string;
  title: string;
  /** The ID of the panel's frame, which lives outside the region so it never reloads. */
  owns?: string;
  /** The content's height as the panel's page reports it, null before it does; without it the slot measures. */
  contentHeight?: number | null;
};

type PanelStyle = CSSProperties & { "--panel-height": string };

const PanelOpen = createContext(true);

/** False while the hosting panel is minimised, so its content can skip reads. */
export const usePanelOpen = () => useContext(PanelOpen);

const PanelBar = createContext<HTMLElement | null>(null);

export type PanelTool = { id: string; label: string; icon: ReactNode; onSelect: () => void };

/**
 * What a panel adds to its title row: icon tools while it is open and, while
 * it is collapsed, the one number that matters ("6 to decide").
 */
export function PanelBarItems({
  number,
  tools = [],
}: {
  number?: string | null;
  tools?: PanelTool[];
}) {
  const bar = useContext(PanelBar);
  const open = usePanelOpen();

  if (!bar) return null;

  return createPortal(
    open
      ? tools.map((tool) => (
          <button
            key={tool.id}
            type="button"
            className="sidebar-panel__control"
            aria-label={tool.label}
            title={tool.label}
            onClick={tool.onSelect}
          >
            {tool.icon}
          </button>
        ))
      : number,
    bar,
  );
}

export type PanelState = "split" | "minimised" | "cover";

/** Moves focus to `to` when `region` holds it, before the region hides. */
function rescueFocus(region: RefObject<HTMLElement | null>, to: RefObject<HTMLElement | null>) {
  if (region.current?.contains(document.activeElement)) to.current?.focus();
}

/**
 * Keys pressed in a panel's frame never reach the slot, which lives in this
 * window, so the frame's newly loaded document hands the slot that owns it an
 * Escape its page left unconsumed: a menu in the page still consumes it first.
 */
export function bridgePanelEscape(frame: HTMLIFrameElement) {
  frame.contentWindow?.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || event.defaultPrevented) return;

    const slot = [...frame.ownerDocument.querySelectorAll("[aria-owns]")].find((each) =>
      each.getAttribute("aria-owns")?.split(" ").includes(frame.id),
    );

    slot?.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
}

const errorIgnored = () => {
  // A failed save keeps the state on screen; the preference store reports it.
};

function readLocalPanelPref<T>(storageKey: string, definition: PreferenceDefinition<T>): T {
  try {
    const raw = window.localStorage.getItem(storageKey);

    if (raw === null) return definition.defaultValue;
    const parsed = decodeJson(raw, definition.validate);

    return parsed === null ? definition.defaultValue : parsed;
  } catch {
    return definition.defaultValue;
  }
}

function useLocalPanelPreference<T>(
  enabled: boolean,
  persist: boolean,
  storageKey: string,
  definition: PreferenceDefinition<T>,
) {
  const [state, setState] = useState<{ key: string; value: T }>(() => ({
    key: storageKey,
    value:
      enabled && persist ? readLocalPanelPref(storageKey, definition) : definition.defaultValue,
  }));

  const value = !enabled
    ? definition.defaultValue
    : state.key === storageKey
      ? state.value
      : persist
        ? readLocalPanelPref(storageKey, definition)
        : definition.defaultValue;

  if (enabled && state.key !== storageKey) setState({ key: storageKey, value });

  const set = async (next: T) => {
    setState({ key: storageKey, value: next });

    if (!persist) return;

    try {
      if (next === definition.defaultValue) window.localStorage.removeItem(storageKey);
      else window.localStorage.setItem(storageKey, JSON.stringify(next));
    } catch {
      // Browser storage is optional.
    }
  };

  const reset = () => set(definition.defaultValue);

  return { value, set, reset };
}

export function SidebarPanelSlot({
  vaultKey,
  panel,
  navigation,
  children,
  localPersistence = false,
  persistState = true,
}: {
  vaultKey: string | null;
  panel: SidebarPanel | null;
  /** The sidebar's normal navigation, hidden and inert while the panel covers it. */
  navigation: ReactNode;
  /** The panel's content. */
  children?: ReactNode;
  /** Keep split height and minimised state client-side instead of calling the local server API. */
  localPersistence?: boolean;
  /** Persist local height/minimised state in localStorage; false keeps it in memory only. */
  persistState?: boolean;
}) {
  const [cover, setCover] = useState(false);
  const scope = useMemo(() => panelPreferenceScope(panel?.identity ?? "none"), [panel?.identity]);
  const key = panel && !localPersistence ? vaultKey : null;
  const remoteHeight = useScopedViewPreference(scope, key, "height", HEIGHT);
  const remoteMinimised = useScopedViewPreference(scope, key, "minimised", MINIMISED);

  const localPrefix = `rhizome:sidebar-panel:${encodeURIComponent(vaultKey ?? "local")}:${encodeURIComponent(panel?.identity ?? "none")}`;

  const localHeight = useLocalPanelPreference(
    localPersistence,
    persistState,
    `${localPrefix}:height`,
    HEIGHT,
  );

  const localMinimised = useLocalPanelPreference(
    localPersistence,
    persistState,
    `${localPrefix}:minimised`,
    MINIMISED,
  );

  const height = localPersistence ? localHeight : remoteHeight;
  const minimised = localPersistence ? localMinimised : remoteMinimised;

  const [slotHeight, slotRef] = useHeight();
  const [measured, contentRef] = useHeight();
  const navRef = useRef<HTMLDivElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLElement>(null);
  const titleRef = useRef<HTMLButtonElement>(null);
  const coverRef = useRef<HTMLButtonElement>(null);
  const [bar, setBar] = useState<HTMLElement | null>(null);
  const barId = useId();

  // A different panel (or none) starts in split; cover is never remembered.
  useEffect(() => setCover(false), [panel?.identity]);

  // Replacing the panel removes whatever had focus in its body (opening a
  // spec from Files shows Delivery), so focus moves to the new panel's title.
  const focusInBody = useRef(false);

  useLayoutEffect(() => {
    if (focusInBody.current && document.activeElement === document.body) titleRef.current?.focus();
    focusInBody.current = false;
  }, [panel?.identity]);

  const state: PanelState | null = !panel
    ? null
    : minimised.value
      ? "minimised"
      : cover
        ? "cover"
        : "split";

  const covering = state === "cover";
  // A slot nested in another's navigation is shown only while that one is.
  const shown = usePanelOpen();

  const splitHeight = splitPanelHeight({
    saved: height.value,
    content: panel?.contentHeight === undefined ? measured : panel.contentHeight,
    slot: slotHeight,
  });

  const panelStyle: PanelStyle = { "--panel-height": `${splitHeight}px` };

  const setMinimised = (next: boolean) => {
    if (next) {
      rescueFocus(bodyRef, titleRef);
      setCover(false);
    }

    void minimised.set(next).catch(errorIgnored);
  };

  const toggleCover = () => {
    if (!covering) rescueFocus(navRef, coverRef);
    setCover(!covering);
  };

  // Escape returns from cover to split after a child menu has had the chance
  // to consume it (React delivers the bubbling key here after the child).
  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key !== "Escape" || event.defaultPrevented || !covering) return;
    event.preventDefault();
    setCover(false);
  };

  return (
    <div ref={slotRef} className={`sidebar-panel-slot${state ? ` is-${state}` : ""}`}>
      <div
        ref={navRef}
        className="sidebar-panel-slot__navigation"
        hidden={covering}
        inert={covering ? true : undefined}
      >
        <PanelOpen.Provider value={shown && !covering}>{navigation}</PanelOpen.Provider>
      </div>
      {panel && state ? (
        <section
          ref={panelRef}
          className="sidebar-panel"
          aria-label={`${panel.title} panel`}
          aria-owns={state === "minimised" ? undefined : panel.owns}
          style={panelStyle}
          onKeyDown={onKeyDown}
        >
          {state === "split" ? (
            <PanelResizeHandle
              axis="y"
              label={`Resize ${panel.title} panel`}
              range={PANEL_HEIGHT_RANGE}
              value={splitHeight}
              edge="start"
              cssVar="--panel-height"
              target={panelRef}
              onResize={(next) => void height.set(next).catch(errorIgnored)}
              onReset={
                height.value === null ? undefined : () => void height.reset().catch(errorIgnored)
              }
            />
          ) : null}
          <div className="sidebar-panel__bar">
            <button
              ref={titleRef}
              type="button"
              className="sidebar-panel__title"
              aria-expanded={state !== "minimised"}
              aria-describedby={state === "minimised" ? barId : undefined}
              onClick={() => setMinimised(state !== "minimised")}
            >
              {panel.title}
            </button>
            <span ref={setBar} id={barId} className="sidebar-panel__items" />
            {state === "minimised" ? null : (
              <button
                ref={coverRef}
                type="button"
                className="sidebar-panel__control"
                aria-label={`Fill the sidebar with ${panel.title}`}
                aria-pressed={covering}
                title={covering ? "Show navigation (Esc)" : "Fill the sidebar"}
                onClick={toggleCover}
              >
                <CoverIcon covering={covering} />
              </button>
            )}
            <span className="sidebar-panel__caret" aria-hidden="true">
              <DisclosureChevron open />
            </span>
          </div>
          <div
            ref={bodyRef}
            className="sidebar-panel__body"
            onFocus={() => (focusInBody.current = true)}
            onBlur={(event) => {
              const { target } = event;

              if (event.currentTarget.contains(event.relatedTarget)) return;
              // An element the swap removed blurs too; only one still on the page lost focus.
              queueMicrotask(() => {
                if (target.isConnected) focusInBody.current = false;
              });
            }}
            hidden={state === "minimised"}
            inert={state === "minimised" ? true : undefined}
          >
            <PanelOpen.Provider value={shown && state !== "minimised"}>
              <PanelBar.Provider value={bar}>
                {panel.contentHeight === undefined ? (
                  <div ref={contentRef} className="sidebar-panel__content">
                    {children}
                  </div>
                ) : (
                  children
                )}
              </PanelBar.Provider>
            </PanelOpen.Provider>
          </div>
        </section>
      ) : null}
    </div>
  );
}

// Arrows pointing out to fill the sidebar, or in to give it back.
function CoverIcon({ covering }: { covering: boolean }) {
  return (
    <svg
      viewBox="0 0 16 16"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={covering ? "M5 2.5 8 5.5l3-3M5 13.5l3-3 3 3" : "M5 5.5 8 2.5l3 3M5 10.5l3 3 3-3"} />
    </svg>
  );
}
