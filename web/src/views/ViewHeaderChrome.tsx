// What a framed view adds to the header above it (SET_HEADER_MESSAGE): a
// subtitle, actions, and a switch, portaled into the enclosing header's slots.
// Every action is one of the line's quiet tools, wherever the view placed it.
// A switch placed in the tabs is the page's sections, beside its title.
// The frame host draws it for the page on screen and sends choices back.
import { selectedTabRef } from "../components/focusManagement";
import { ArrowUpLeft, CircleHelp, Link2, ListFilter, Network, Search } from "lucide-react";
import { useId, useLayoutEffect } from "react";
import { createPortal } from "react-dom";

import { HeaderTool, useViewHeaderSlots } from "../components/ConfiguredViewHeader";
import type { HeaderIcon, ViewHeaderAction, ViewHeaderChrome } from "../lib/customViewMessages";

export const ICONS: Record<HeaderIcon, typeof Search> = {
  search: Search,
  "arrow-up-left": ArrowUpLeft,
  "circle-help": CircleHelp,
  "link-2": Link2,
  "list-filter": ListFilter,
  network: Network,
};

type Props = {
  header: ViewHeaderChrome | null | undefined;
  /** A person chose action `id`, or option `value` of the switch `id`. */
  onAction: (id: string, value?: string) => void;
};

function Action({ action, onAction }: { action: ViewHeaderAction; onAction: Props["onAction"] }) {
  const Icon = action.icon && ICONS[action.icon];

  return (
    <HeaderTool
      icon={Icon && <Icon size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
      label={action.label}
      onClick={() => onAction(action.id)}
    />
  );
}

function Switch({
  control,
  onAction,
}: {
  control: NonNullable<ViewHeaderChrome["switch"]>;
  onAction: Props["onAction"];
}) {
  const name = useId();

  return (
    <span className="view-header-chrome__switch" role="radiogroup" aria-label={control.label}>
      {control.options.map((option) => (
        <label key={option.value} className="view-header-chrome__segment">
          <input
            type="radio"
            className="sr-only"
            name={name}
            value={option.value}
            checked={option.value === control.value}
            onChange={() => onAction(control.id, option.value)}
          />
          {option.label}
        </label>
      ))}
    </span>
  );
}

/** The page's own sections as text tabs: one Tab stop, and the arrow keys move and choose. */
function PageTabs({
  control,
  onAction,
}: {
  control: NonNullable<ViewHeaderChrome["switch"]>;
  onAction: Props["onAction"];
}) {
  const { options, value } = control;
  const current = options.findIndex((option) => option.value === value);

  return (
    <div
      role="tablist"
      aria-label={control.label}
      className="view-tabs"
      onKeyDown={(event) => {
        const tabs = [...event.currentTarget.querySelectorAll<HTMLElement>("[role=tab]")];
        const from = tabs.findIndex((tab) => tab === event.target);
        const next = nextInRow(event.key, from, tabs.length);

        if (next === null) return;
        event.preventDefault();
        tabs[next].focus();
        onAction(control.id, options[next].value);
      }}
    >
      {options.map((option, index) => (
        <button
          key={option.value}
          ref={index === current ? selectedTabRef : undefined}
          type="button"
          role="tab"
          aria-selected={index === current}
          tabIndex={index === Math.max(0, current) ? 0 : -1}
          onClick={() => onAction(control.id, option.value)}
        >
          {option.label}
          {option.count !== undefined && (
            <>
              {" "}
              <span className="view-header__tab-count">{option.count.toLocaleString()}</span>
            </>
          )}
        </button>
      ))}
    </div>
  );
}

/** Where a key moves in a row of `count`, from `from`; null for a key that does not move. */
function nextInRow(key: string, from: number, count: number) {
  if (key === "Home") return 0;

  if (key === "End") return count - 1;

  if (key === "ArrowLeft") return (from - 1 + count) % count;

  if (key === "ArrowRight") return (from + 1) % count;

  return null;
}

/** Draws `header` into the enclosing view header; nothing where there is none. */
export function ViewHeaderChromePortals({ header, onAction }: Props) {
  const slots = useViewHeaderSlots();
  const setOwnParent = slots?.setOwnParent;
  const ownParent = header?.parent === true;

  useLayoutEffect(() => {
    if (!ownParent) return;
    setOwnParent?.(true);

    return () => setOwnParent?.(false);
  }, [ownParent, setOwnParent]);

  if (!header || !slots) return null;
  const actions = header.actions ?? [];
  const title = actions.filter((action) => action.place !== "tabs");
  const tabs = actions.filter((action) => action.place === "tabs");
  const sections = header.switch?.place === "tabs" && slots.tabs ? header.switch : null;
  const control = sections ? null : header.switch;

  return (
    <>
      {header.subtitle && slots.subtitle && createPortal(header.subtitle, slots.subtitle)}
      {title.length > 0 &&
        slots.tools &&
        createPortal(
          title.map((action) => <Action key={action.id} action={action} onAction={onAction} />),
          slots.tools,
        )}
      {sections &&
        slots.tabs &&
        createPortal(<PageTabs control={sections} onAction={onAction} />, slots.tabs)}
      {(tabs.length > 0 || control) &&
        slots.tabTools &&
        createPortal(
          <>
            {control && <Switch control={control} onAction={onAction} />}
            {tabs.map((action) => (
              <Action key={action.id} action={action} onAction={onAction} />
            ))}
          </>,
          slots.tabTools,
        )}
    </>
  );
}
