import { Square } from "lucide-react";

/** Stops the running turn. It sits beside Send, which still takes a message. */
export function StopButton({ onStop }: { onStop: () => void | Promise<void> }) {
  return (
    <button
      type="button"
      className="button stop-button"
      aria-label="Stop"
      title="Stop"
      onClick={() => void onStop()}
    >
      <Square aria-hidden="true" />
    </button>
  );
}
