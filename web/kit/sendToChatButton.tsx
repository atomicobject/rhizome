// The workspace's request button for views: it sends through `sendToChat`
// and takes the kit's button styles.
import { RequestButton, type RequestButtonProps } from "../src/components/chat/RequestButton";
import { usePageNavigation } from "./navigation";
import { buttonVariants } from "./ui/button";

export type SendToChatButtonProps = Omit<RequestButtonProps, "buttonClassName" | "send"> & {
  variant?: "default" | "primary";
  size?: "default" | "sm";
};

/**
 * A request for an agent as a split button: its main part sends the request
 * to Rhizome chat or copies it, whichever the person last chose from any
 * request button's menu.
 */
export function SendToChatButton({
  variant = "default",
  size = "default",
  ...props
}: SendToChatButtonProps) {
  const { sendToChat } = usePageNavigation();

  return (
    <RequestButton
      {...props}
      buttonClassName={buttonVariants({ variant, size })}
      send={(text, mode) => sendToChat(text, { mode })}
    />
  );
}
