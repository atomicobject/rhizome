import {
  type ButtonHTMLAttributes,
  createContext,
  type ReactNode,
  type Ref,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { fittingChoices } from "../views/ViewSelector";

/**
 * Where a page's view header takes the view's own controls. A type
 * collection or saved-view page draws the header (title, presentations), and
 * the configured view below it portals Filter, Display, and Find into `tools`
 * and its row count into `count`, so every page has one header line. A
 * framed view's header chrome (SET_HEADER_MESSAGE) fills `subtitle` (in the
 * title's info tip), `tools`, `tabTools`, which sits before the tools, and
 * `tabs`, beside the title of a page with one view, for the view's own sections.
 */
export type ViewHeaderSlots = {
  tools: HTMLElement | null;
  count: HTMLElement | null;
  subtitle: HTMLElement | null;
  tabTools: HTMLElement | null;
  tabs: HTMLElement | null;
  /** Called with true while the framed view on screen links to its record's note itself. */
  setOwnParent: (own: boolean) => void;
};

const SlotsContext = createContext<ViewHeaderSlots | null>(null);

export const ViewHeaderSlotsProvider = SlotsContext.Provider;

/** The enclosing page header's slots, or null when the view draws its own controls. */
export function useViewHeaderSlots() {
  return useContext(SlotsContext);
}

/** Slot elements for a page that draws a `ViewHeader` above an embedded view. */
export function useViewHeaderSlotRefs() {
  const [tools, setTools] = useState<HTMLElement | null>(null);
  const [count, setCount] = useState<HTMLElement | null>(null);
  const [subtitle, setSubtitle] = useState<HTMLElement | null>(null);
  const [tabTools, setTabTools] = useState<HTMLElement | null>(null);
  const [tabs, setTabs] = useState<HTMLElement | null>(null);
  const [ownParent, setOwnParent] = useState(false);

  const slots = useMemo(
    () => ({ tools, count, subtitle, tabTools, tabs, setOwnParent }),
    [tools, count, subtitle, tabTools, tabs],
  );

  return {
    slots,
    ownParent,
    toolsRef: setTools,
    countRef: setCount,
    subtitleRef: setSubtitle,
    tabToolsRef: setTabTools,
    tabsRef: setTabs,
  };
}

type Props = {
  className?: string;
  title: ReactNode;
  titleId?: string;
  /** Hover text for the title, for one that may be cut short. */
  titleHint?: string;
  /** What comes before the title on its line, such as the way back to a list. */
  lead?: ReactNode;
  /** A count the page knows; without one the header offers a slot the view fills. */
  count?: ReactNode;
  countRef?: (element: HTMLElement | null) => void;
  /** Shown in the count slot until a view below fills it, such as a type's record count on its Briefing. */
  countFallback?: string;
  /** A count of problems reads in the risk ink. */
  countRisk?: boolean;
  /** What the page is, behind the title's info mark; the line itself carries no description. */
  about?: ReactNode;
  /** An exception that must show without opening anything, such as a validation badge. */
  facts?: ReactNode;
  tools?: ReactNode;
  toolsRef?: (element: HTMLElement | null) => void;
  /** The page's views or sections: a `ViewSelector`, or a `role="tablist"`. */
  tabs?: ReactNode;
  /** Takes a framed view's own sections as tabs. Leave it out where the page has views to switch. */
  tabsRef?: (element: HTMLElement | null) => void;
  /** Before the tools: what a framed view's header chrome adds. */
  tabToolsRef?: (element: HTMLElement | null) => void;
};

/**
 * The one header line every page has: title and count, tabs, and at most three
 * quiet tools. What does not fit gives way in `fitHeader`'s order.
 */
export function ViewHeader({
  className,
  title,
  titleId,
  titleHint,
  lead,
  count,
  countRef,
  countFallback,
  countRisk,
  about,
  facts,
  tools,
  toolsRef,
  tabs,
  tabsRef,
  tabToolsRef,
}: Props) {
  const rowRef = useRef<HTMLDivElement>(null);
  const hasTabs = Boolean(tabs);

  useLayoutEffect(() => {
    if (rowRef.current) fitHeader(rowRef.current);
  });

  // The view below fills the slots after the header paints, so refit when any part changes size.
  useEffect(() => {
    const row = rowRef.current;

    if (!row || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => fitHeader(row));
    observer.observe(row);

    for (const part of row.querySelectorAll(
      ":scope > *, .view-selector__ruler > *, .view-selector__trailing",
    ))
      observer.observe(part);

    return () => observer.disconnect();
  }, [hasTabs]);

  // A framed view's own tabs arrive inside a slot that keeps its width, so no part changes size.
  useEffect(() => {
    const row = rowRef.current;
    const slot = row?.querySelector(".view-header__page-tabs");

    if (!row || !slot) return;
    const arrivals = new MutationObserver(() => fitHeader(row));
    arrivals.observe(slot, { childList: true, subtree: true, characterData: true });

    return () => arrivals.disconnect();
  }, [hasTabs]);

  return (
    <header className={className ? `view-header ${className}` : "view-header"}>
      <div ref={rowRef} className="view-header__title-row">
        <div className="view-header__title">
          {lead}
          <h2 id={titleId} title={titleHint}>
            {title}
          </h2>
          {count !== undefined && count !== null ? (
            <span className={`view-header__count${countRisk ? " is-risk" : ""}`}>{count}</span>
          ) : (
            countRef && (
              <span className="view-header__count" ref={countRef} data-fallback={countFallback} />
            )
          )}
          {about && <HeaderInfo>{about}</HeaderInfo>}
          {facts}
        </div>
        {tabs && (
          <div className="view-header__tabs">
            {tabsRef && <div className="view-header__page-tabs" ref={tabsRef} />}
            {tabs}
          </div>
        )}
        <div className="view-header__end">
          <div className="view-header__tab-tools" ref={tabToolsRef} />
          <div className="view-header__tools" ref={toolsRef}>
            {tools}
          </div>
        </div>
      </div>
    </header>
  );
}

/** A title still names its page at this width, however long it is. */
const READABLE_TITLE = 160;

/**
 * Sets `data-fit` on a header line from the room it really has. In order: the
 * whole line ("full"); tools as icons, while the tabs move into More on their
 * own ("icons"); and tabs on a second line once fewer than two would stay
 * beside the title ("wrap"). A page without tabs gives its tools the second
 * line instead, once they would cut its title short ("stack"). Every pass
 * starts from "full", so the result depends only on the widths, never on the
 * step before.
 */
function fitHeader(row: HTMLElement) {
  const tabs = row.querySelector<HTMLElement>(":scope > .view-header__tabs");
  const heading = row.querySelector<HTMLElement>(":scope > .view-header__title > h2");
  const list = tabs?.querySelector<HTMLElement>('[role="tablist"]');
  const selector = tabs?.querySelector<HTMLElement>(":scope > .view-selector") ?? null;

  // At least `least` choices stay inline, or all of them; a tablist shows all or none.
  const tabsFit = (least: number) => {
    if (list) return list.scrollWidth <= list.clientWidth;

    if (!selector) return true;

    const { count, total } = fittingChoices(selector);

    return count >= Math.min(least, total);
  };

  // A page with one view has the selector and draws no tabs.
  const tabbed = Boolean(list || (selector && fittingChoices(selector).total > 0));

  const titleFits = (least: number) =>
    !heading || heading.clientWidth >= Math.min(heading.scrollWidth, least);

  row.dataset.fit = "full";

  if (tabbed ? tabsFit(Infinity) : titleFits(Infinity)) return;
  row.dataset.fit = "icons";

  if (!(tabbed ? tabsFit(2) : titleFits(READABLE_TITLE)))
    row.dataset.fit = tabbed ? "wrap" : "stack";
}

/** What the page is, one keyboard stop or hover away from its title. Escape puts it away. */
function HeaderInfo({ children }: { children: ReactNode }) {
  const id = useId();
  const [dismissed, setDismissed] = useState(false);

  return (
    <div
      className={`view-header__info${dismissed ? " is-dismissed" : ""}`}
      onKeyDown={(event) => event.key === "Escape" && setDismissed(true)}
      onMouseEnter={() => setDismissed(false)}
      onFocus={() => setDismissed(false)}
    >
      <button
        type="button"
        className="view-header__about-info"
        aria-label="About this page"
        aria-describedby={id}
      >
        <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
          <circle cx="8" cy="8" r="6.25" fill="none" stroke="currentColor" strokeWidth="1.25" />
          <path
            d="M8 7.2v3.8M8 5.1v.1"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
          />
        </svg>
      </button>
      <div id={id} className="view-header__about">
        {children}
      </div>
    </div>
  );
}

/** A quiet header tool. Its label leaves the screen, not the accessible name, when the line runs short. */
export function HeaderTool({
  icon,
  label,
  hint,
  children,
  buttonRef,
  className,
  ...button
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  icon: ReactNode;
  label: string;
  /** The keyboard shortcut, shown as a small key. */
  hint?: string;
  buttonRef?: Ref<HTMLButtonElement>;
}) {
  return (
    <button
      ref={buttonRef}
      type="button"
      title={label}
      className={className ? `view-header__tool ${className}` : "view-header__tool"}
      {...button}
    >
      {icon}
      <span className="view-header__tool-label">{label}</span>
      {hint && <kbd aria-hidden="true">{hint}</kbd>}
      {children}
    </button>
  );
}
