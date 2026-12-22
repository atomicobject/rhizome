import { createContext } from "react";

/**
 * The end of the open notes' line, where the note on screen puts its page
 * switch and tools. Null where there is no such line, as on a phone, and the
 * note then draws its own.
 */
export const NoteHeaderSlot = createContext<HTMLElement | null>(null);
