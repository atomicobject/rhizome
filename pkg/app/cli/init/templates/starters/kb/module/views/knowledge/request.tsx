// A request for an agent under its own label: what it asks for, then the kit's button that sends
// it to Rhizome chat or copies it, as the person last chose. Nothing here runs it.
import { SendToChatButton } from "@rhizome/kit";

export function Request({ label, text }: { label: string; text: string }) {
  return (
    <span className="ak-request">
      <span className="ak-request-label">{label}</span>
      <SendToChatButton text={text} size="sm" />
    </span>
  );
}
