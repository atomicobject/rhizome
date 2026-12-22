import { Failure } from "./api";
import { Ellipsis, Search, X } from "lucide-react";
import { useState, useEffect, useRef, type ReactNode } from "react";
import { usePopoverDismiss } from "../src/components/focusManagement";

export const ICON = { size: 16, strokeWidth: 1.5, absoluteStrokeWidth: true, "aria-hidden": true };

/** An action that reads as text, such as Retry. */
export const TextButton = ({ onClick, children }: { onClick: () => void; children: ReactNode }) => (
  <button type="button" className="rz-text-button" onClick={onClick}>
    {children}
  </button>
);

export function Menu({
  label,
  trigger,
  children,
}: {
  label: string;
  trigger?: ReactNode;
  children: ReactNode;
}) {
  const [open, toggle] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  usePopoverDismiss(open, ref, () => toggle(false));

  return (
    <div className="popup" ref={ref}>
      <button
        type="button"
        className={trigger ? "account" : "button button--ghost menu-btn"}
        aria-label={label}
        aria-expanded={open}
        onClick={() => toggle(!open)}
      >
        {trigger || <Ellipsis {...ICON} />}
      </button>
      {open && (
        <div className="choices" onClick={() => toggle(false)}>
          {children}
        </div>
      )}
    </div>
  );
}

export function Filter({
  value,
  change,
  placeholder,
}: {
  value: string;
  change: (q: string) => void;
  placeholder: string;
}) {
  return (
    <label className="filter">
      <Search {...ICON} />
      <input
        aria-label={placeholder}
        type="search"
        placeholder={placeholder}
        value={value}
        onChange={(e) => change(e.target.value)}
      />
    </label>
  );
}

export function Sheet({
  title,
  close,
  children,
}: {
  title: string;
  close?: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    dialog?.querySelector("input")?.focus();

    return () => dialog?.close();
  }, []);

  return (
    <dialog
      className="sheet"
      ref={ref}
      aria-labelledby="dialog-title"
      onCancel={(e) => {
        e.preventDefault();
        close?.();
      }}
    >
      <div className="line">
        <h2 id="dialog-title">{title}</h2>
        <button
          disabled={!close}
          aria-label="Close"
          className="button button--ghost"
          onClick={close}
        >
          <X />
        </button>
      </div>
      {children}
    </dialog>
  );
}

export function useShortcut(key: string, action: () => void) {
  useEffect(() => {
    function shortcut(event: KeyboardEvent) {
      if (
        event.isComposing ||
        event.altKey ||
        event.shiftKey ||
        !(event.metaKey || event.ctrlKey) ||
        event.key.toLowerCase() !== key
      )
        return;
      event.preventDefault();

      if (!event.repeat && !document.querySelector("dialog[open]")) action();
    }

    window.addEventListener("keydown", shortcut);

    return () => window.removeEventListener("keydown", shortcut);
  }, [key, action]);
}

export function ErrorNotice({ error }: { error: Error | null }) {
  return (
    error && (
      <p role="alert">
        {error instanceof Failure ? error.message : "Request failed. Please try again."}
      </p>
    )
  );
}
