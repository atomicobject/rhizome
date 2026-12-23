import { QueryClientProvider } from "@tanstack/react-query";
import { createRoot } from "react-dom/client";

import { appQueryClient } from "./api/queryClient";
import { AppShell } from "./components/AppShell";
import { ErrorBoundary } from "./components/ErrorBoundary";
import { DiagnosticRegion } from "./diagnostics/DiagnosticRegion";
import { startClientDiagnostics } from "./diagnostics/startClientDiagnostics";
import { VaultInvalidationBridge } from "./query/VaultInvalidationBridge";

import "./base.css";
import "./agent.css";
import "./tasks.css";
import "./explorer.css";
import "./note-page.css";
import "./changes.css";
import "./atlas.css";
import "./type-detail.css";
import "./configured-view.css";
import "./markdown-editor.css";
import "./workbench.css";
import "./panel-resize.css";
import "./notes-shell.css";
import "./notes-rail.css";
import "./workspace-home.css";
import "./chat-drawer.css";
import "./ledger.css";
import "./ledger-host.css";
import "./request-button.css";
import "./indexing.css";
import "./note-reader.css";
import "./html-note.css";
import "./search.css";
import "./validation.css";
import "./finder.css";
import "./components/notePreview/notePreview.css";
import "./compact-content.css";

const rootElement = document.getElementById("root");

if (!rootElement) {
  throw new Error("missing #root mount element");
}

startClientDiagnostics(appQueryClient);

const root = createRoot(rootElement);

root.render(
  <ErrorBoundary>
    <QueryClientProvider client={appQueryClient}>
      <VaultInvalidationBridge />
      <DiagnosticRegion name="app-shell">
        <AppShell />
      </DiagnosticRegion>
    </QueryClientProvider>
  </ErrorBoundary>,
);
