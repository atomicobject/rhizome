import { createRoot } from "react-dom/client";
import { App } from "./App";
import { FinderApp } from "./Finder";
import "./style.css";

// Linux windows can be any width. Elsewhere only display zoom makes the page
// narrower than the smallest window, 760px.
const narrow = window.matchMedia("(max-width: 759px)");

const markCompact = () =>
  document.documentElement.toggleAttribute(
    "data-compact",
    window.__RHIZOME_PLATFORM__ === "linux" || narrow.matches,
  );

markCompact();
narrow.addEventListener("change", markCompact);

createRoot(document.getElementById("root")!).render(
  window.__RHIZOME_FINDER__ ? <FinderApp /> : <App />,
);
