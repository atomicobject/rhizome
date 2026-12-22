import { Search } from "lucide-react";
import { useEffect, useRef } from "react";
import { HeaderTool } from "./ConfiguredViewHeader";

export function ConfiguredViewFind({
  active,
  value,
  onChange,
  label = "Search view",
  placeholder = "Find in view",
  onSubmit,
}: {
  active: boolean;
  value: string;
  onChange: (value: string) => void;
  /** Names the field for assistive technology. */
  label?: string;
  placeholder?: string;
  /** Runs on Enter, for a field that searches once it is asked to. */
  onSubmit?: () => void;
}) {
  const searchRef = useRef<HTMLInputElement | null>(null);

  // ⌘F (Ctrl+F elsewhere) finds in the view while it shows.
  useEffect(() => {
    if (!active) return;

    const onKeyDown = (event: KeyboardEvent) => {
      const search = searchRef.current;

      if (
        event.key.toLowerCase() !== "f" ||
        !(event.metaKey || event.ctrlKey) ||
        event.shiftKey ||
        event.altKey ||
        !search?.isConnected
      )
        return;
      event.preventDefault();
      search.focus();
      search.select();
    };

    window.addEventListener("keydown", onKeyDown);

    return () => window.removeEventListener("keydown", onKeyDown);
  }, [active]);

  // At rest only the tool shows. The field takes its place while it is focused
  // or holds text (view-header.css), and is the one Tab stop of the two.
  return (
    <div className="configured-view__find-wrap">
      <HeaderTool
        className="configured-view__find-toggle"
        icon={<Search size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
        label="Find"
        hint="⌘F"
        aria-label={placeholder}
        tabIndex={-1}
        onClick={() => searchRef.current?.focus()}
      />
      <label className="configured-view__find">
        <Search size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />
        <input
          ref={searchRef}
          className="configured-view__search"
          type="search"
          aria-label={label}
          aria-keyshortcuts="Meta+F Control+F"
          placeholder={placeholder}
          value={value}
          onChange={(event) => onChange(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Escape") event.currentTarget.blur();

            if (event.key === "Enter") onSubmit?.();
          }}
        />
      </label>
    </div>
  );
}
